package check

import (
	"fmt"
	"strconv"

	"pert/internal/syntax"
	"pert/internal/types"
)

// H3: this type has no source spelling and is only usable by join or drop.
type scopedTask struct{ result types.Type }

func (*scopedTask) String() string { return "scoped task" }

// O15, S35
func (c *bodyChecker) split(s *syntax.SplitStmt) bool {
	seq := c.writeArg(&syntax.Arg{X: s.Place, Sp: bodySpan(s.Place), Write: true}, nil)
	index := c.expect(s.Index, bodySize, "TYPE.0001")
	if _, ok := seq.(*types.Slice); !ok && seq != invalid && seq != bodyNever {
		c.report("TYPE.0001", bodySpan(s.Place), "split_write requires a writable slice")
		seq = invalid
	}
	if writeHoldsView(seq) {
		// The loan walker follows views stored through a split half into
		// a whole local array, used element-wise, whole as a read
		// argument or traversal, filled, or split again (O15, O20, T142).
		// A split of such a half was checked with the outer split.
		if place, ok := ungroupOwnership(s.Place).(*syntax.PathExpr); ok && c.trackedHalves[c.use(place.Path)] {
			c.trackHalves(s)
		} else if splitViewsTracked(c.info, s) {
			c.trackHalves(s)
		} else {
			seq = c.unsupported(bodySpan(s.Place), "split_write of elements containing views outside element access of a local array")
		}
	}
	c.setLocal(s.A, seq)
	c.setLocal(s.B, seq)
	yes, no := c.block(s.Body), c.block(s.Else)
	return seq == bodyNever || index == bodyNever || yes && no
}

// H1, H2, H7-H12, A1, S35
func (c *bodyChecker) spawn(s *syntax.SpawnStmt) bool {
	grant := c.expr(s.Scope, nil)
	if grant != invalid && grant != bodyNever && !types.Identical(grant, nominalType("Threads")) {
		c.report("AUTH.0003", bodySpan(s.Scope), "thread::spawn requires a Threads grant")
	}
	var result types.Type = invalid
	argsDiverge := false
	worker, _ := c.use(s.Fn).(*Func)
	if worker == nil || worker.Fn == nil || worker.Fn.Body == nil || worker.Type == nil {
		c.report("THREAD.0001", s.Fn.Sp, "thread::spawn requires a named free worker function")
		for _, arg := range s.Args {
			c.expr(arg.X, invalid)
		}
	} else if len(s.Args) != len(worker.Type.Params) {
		c.report("THREAD.0001", s.Fn.Sp, fmt.Sprintf("worker takes %d arguments, found %d", len(worker.Type.Params), len(s.Args)))
		for _, arg := range s.Args {
			c.expr(arg.X, invalid)
		}
	} else {
		result = worker.Type.Result
		c.testReference(worker, s.Fn.Sp) // X30
		for i, arg := range s.Args {
			p := worker.Type.Params[i]
			var actual types.Type
			results := noThreadResults
			switch p.Mode {
			case syntax.Read:
				actual = c.readArg(arg, p.Type)
			case syntax.Write:
				actual = c.writeArg(arg, p.Type)
			default:
				actual = c.expect(arg.X, p.Type, "TYPE.0001")
				results = ownedThreadResults // H2, E4, E31
			}
			argsDiverge = argsDiverge || actual == bodyNever
			if actual == invalid || actual == bodyNever {
				continue
			}
			bad := firstThreadComponent(p.Type, p.Mode == syntax.Read, make(map[*types.TypeName]bool))
			if bad != "" {
				code := "THREAD.0004"
				if p.Mode == syntax.Read {
					code = "THREAD.0005"
				}
				c.report(code, arg.Sp, "worker argument cannot cross threads at "+bad)
			} else if part := unsupportedThreadComponent(p.Type, results, make(map[*types.TypeName]bool)); part != "" {
				c.unsupported(arg.Sp, "worker argument containing "+part)
			}
		}
		if result == bodyNever {
			result = c.unsupported(s.Fn.Sp, "worker result of type "+result.String())
		} else if bad := firstThreadComponent(result, false, make(map[*types.TypeName]bool)); bad != "" {
			c.report("THREAD.0004", s.Fn.Sp, "worker result cannot cross threads at "+bad)
		} else if part := unsupportedThreadComponent(result, outerThreadResult, make(map[*types.TypeName]bool)); part != "" {
			c.unsupported(s.Fn.Sp, "worker result containing "+part)
		} else {
			result = c.callResult(worker.Type, s.Args)
		}
	}
	if result != invalid {
		c.setLocal(s.Handle, &scopedTask{result})
		if s.Handle.Name == "_" && result != bodyUnit {
			c.report("THREAD.0002", s.Handle.Sp, "a non-unit task handle must be joined explicitly")
		}
	} else {
		c.setLocal(s.Handle, invalid)
	}
	c.setLocal(s.ErrBind, c.mod.Scope.Parent.Lookup("ThreadError").(*TypeObj).Named)
	yes, no := c.block(s.Body), c.block(s.Else)
	return grant == bodyNever || (argsDiverge || yes) && no
}

func firstThreadComponent(t types.Type, shared bool, active map[*types.TypeName]bool) string {
	switch t := t.(type) {
	case *types.Basic, *types.Func:
		return ""
	case *types.Array:
		return firstThreadComponent(t.Elem, shared, active)
	case *types.Slice:
		return firstThreadComponent(t.Elem, shared, active)
	case *types.View:
		return firstThreadComponent(t.Seq, true, active)
	case *types.Option:
		if bad := firstThreadComponent(t.Elem, shared, active); bad != "" {
			return "Some." + bad
		}
	case *types.Result:
		if bad := firstThreadComponent(t.Ok, shared, active); bad != "" {
			return "Ok." + bad
		}
		if bad := firstThreadComponent(t.Err, shared, active); bad != "" {
			return "Err." + bad
		}
	case *types.Named:
		if t.Obj.Decl == nil && t.Obj.Kind == types.StructType {
			switch t.Obj.Name {
			case "Buffer", "AtomicU32":
				return ""
			case "Args", "EnvRead", "Clock", "Threads", "Allocator":
				if shared {
					return ""
				}
			}
			return t.String()
		}
		if active[t.Obj] {
			return ""
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if bad := firstThreadComponent(f.Type, shared, active); bad != "" {
				return f.Name + "." + bad
			}
		}
		for _, variant := range t.Obj.Variants {
			for j, payload := range variant.Payloads { // H7, F4: every payload
				if bad := firstThreadComponent(payload, shared, active); bad != "" {
					if len(variant.Payloads) > 1 {
						return variant.Name + "." + strconv.Itoa(j) + "." + bad
					}
					return variant.Name + "." + bad
				}
			}
		}
	case nil:
		return ""
	default:
		return t.String()
	}
	return ""
}

func taskPlace(info *Info, args []*syntax.Arg) (*syntax.MoveExpr, *Local) {
	if len(args) != 1 || args[0].Write {
		return nil, nil
	}
	move, _ := ungroupOwnership(args[0].X).(*syntax.MoveExpr)
	if move == nil {
		return nil, nil
	}
	return move, taskLocal(info, move.Place)
}

func taskLocal(info *Info, e syntax.Expr) *Local {
	if p := bodyPath(e); p != nil {
		if local, ok := info.Uses[p.Segs[len(p.Segs)-1]].(*Local); ok {
			if _, ok := local.Type.(*scopedTask); ok {
				return local
			}
		}
	}
	return nil
}

func (c *bodyChecker) taskOperand(args []*syntax.Arg) *Local {
	_, local := taskPlace(c.info, args)
	return local
}

// H3, H22, K19
func (c *bodyChecker) joinTask(e *syntax.CallExpr, drop bool) types.Type {
	move, local := taskPlace(c.info, e.Args)
	if local == nil {
		c.report("THREAD.0003", e.Sp, "thread::join requires move of a scoped task handle")
		return invalid
	}
	task := local.Type.(*scopedTask)
	result := task.result
	if drop && result != bodyUnit {
		c.report("THREAD.0002", e.Sp, "a non-unit task handle must be joined explicitly")
		return invalid
	}
	c.calleeType(e.Fun, &types.Func{Params: []types.Param{{Type: task}}, Result: result})
	c.calleeType(e.Args[0].X, task)
	c.calleeType(move.Place, task)
	// H5, E4, E5: the joined Result is a fresh pending Result, whose
	// obligation the ownership walker follows like any call's.
	return result
}

type threadResultSupport uint8

const (
	noThreadResults threadResultSupport = iota
	outerThreadResult
	ownedThreadResults
)

// H2, E4, E31: by-value arguments carry obligations through owned components.
// H5: stage 0 supports the outer Result of a joined return value.
// H7-H12: borrowed Results and nominal enum payloads remain fenced.
func unsupportedThreadComponent(t types.Type, results threadResultSupport, active map[*types.TypeName]bool) string {
	nested := results
	if results == outerThreadResult {
		nested = noThreadResults
	}
	switch t := t.(type) {
	case *types.Array:
		return unsupportedThreadComponent(t.Elem, nested, active)
	case *types.Slice:
		return unsupportedThreadComponent(t.Elem, noThreadResults, active)
	case *types.View:
		return unsupportedThreadComponent(t.Seq, noThreadResults, active)
	case *types.Option:
		return unsupportedThreadComponent(t.Elem, nested, active)
	case *types.Result:
		if results == noThreadResults {
			return "a nested or transferred Result obligation"
		}
		if bad := unsupportedThreadComponent(t.Ok, nested, active); bad != "" {
			return bad
		}
		return unsupportedThreadComponent(t.Err, nested, active)
	case *types.Named:
		if active[t.Obj] {
			return ""
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, field := range t.Obj.Fields {
			if bad := unsupportedThreadComponent(field.Type, nested, active); bad != "" {
				return bad
			}
		}
		for _, variant := range t.Obj.Variants {
			if variant.Payload != nil {
				return "a nominal enum payload"
			}
		}
	}
	return ""
}

// splitViewsTracked reports a split_write of a whole local var array whose
// names are used in the body only as `name[i]` or `len(name)`: the loan
// walker keeps the views stored through them as the array's elements and
// reads them back from it (O15, O20, O21).
func splitViewsTracked(info *Info, s *syntax.SplitStmt) bool {
	place := s.Place
	if wholeArrayPlace(place) {
		place = ungroupOwnership(place).(*syntax.IndexExpr).X
	}
	path, ok := ungroupOwnership(place).(*syntax.PathExpr)
	if !ok {
		return false
	}
	if local, ok := info.Uses[path.Path.Segs[len(path.Path.Segs)-1]].(*Local); !ok || !local.Var {
		return false
	}
	names := map[Object]bool{}
	for _, id := range []*syntax.Ident{s.A, s.B} {
		if obj := info.Defs[id]; obj != nil {
			names[obj] = true
		}
	}
	isName := func(e syntax.Expr) bool {
		p, ok := ungroupOwnership(e).(*syntax.PathExpr)
		return ok && names[info.Uses[p.Path.Segs[len(p.Path.Segs)-1]]]
	}
	tracked := true
	var expr func(e syntax.Expr)
	expr = func(e syntax.Expr) {
		walkConstExpr(e, func(x syntax.Expr) bool {
			switch x := x.(type) {
			case *syntax.IndexExpr:
				if x.Index != nil && isName(x.X) {
					expr(x.Index)
					return false
				}
			case *syntax.CallExpr:
				b, _ := info.Uses[lengthCallee(x)].(*Builtin)
				if b != nil && b.Ident == "len" && len(x.Args) == 1 && isName(x.Args[0].X) {
					return false
				}
				// T142, O15, O19, O20: a half lent whole to a read
				// parameter carries the array's views (loanWalk.path); a
				// half filled stores into the array (fillViews).
				fn, _ := info.Types[x.Fun].(*types.Func)
				if f, ok := info.Uses[lengthCallee(x)].(*Func); ok && fn == nil {
					fn = f.Type
				}
				lent := false
				for i, a := range x.Args {
					read := fn != nil && i < len(fn.Params) && fn.Params[i].Mode == syntax.Read && !a.Write
					filled := b != nil && b.Ident == "fill" && i == 0 && a.Write
					if isName(a.X) && (read || filled) {
						lent = true
						continue
					}
					expr(a.X)
				}
				if lent {
					expr(x.Fun)
					for _, f := range x.Fields {
						expr(f.Value)
					}
					return false
				}
			case *syntax.PathExpr:
				if isName(x) {
					tracked = false
				}
			}
			return tracked
		})
	}
	var block func(b *syntax.Block)
	var stmt func(st syntax.Stmt)
	block = func(b *syntax.Block) {
		if b != nil {
			for _, st := range b.Stmts {
				stmt(st)
			}
		}
	}
	stmt = func(st syntax.Stmt) {
		switch st := st.(type) {
		case *syntax.Block:
			block(st)
		case *syntax.LetStmt:
			if !isName(st.Value) {
				expr(st.Value)
			}
			// T153: rebinding a half takes ownership from a borrowed
			// binding, which Ownership rejects (OWN.0008, O5, O8).
		case *syntax.DiscardStmt:
			expr(st.Value)
		case *syntax.ExprStmt:
			expr(st.X)
		case *syntax.ReturnStmt:
			expr(st.Value)
		case *syntax.AssignStmt:
			expr(st.Target)
			expr(st.Value)
		case *syntax.IfStmt:
			expr(st.Cond)
			block(st.Then)
			stmt(st.Else)
		case *syntax.WhileStmt:
			expr(st.Cond)
			block(st.Body)
		case *syntax.ForStmt:
			if st.End != nil || !isName(st.Iter) {
				expr(st.Iter) // T142, S14: a half traversed whole is tracked
			}
			expr(st.End)
			block(st.Body)
		case *syntax.MatchStmt:
			expr(st.Subject)
			for _, arm := range st.Arms {
				block(arm.Body)
			}
		case *syntax.SplitStmt:
			if isName(st.Place) {
				// T142, O15: a split of a half splits the same array; its
				// halves are halves of that array too.
				for _, id := range []*syntax.Ident{st.A, st.B} {
					if obj := info.Defs[id]; obj != nil {
						names[obj] = true
					}
				}
			} else {
				expr(st.Place)
			}
			expr(st.Index)
			block(st.Body)
			block(st.Else)
		case nil, *syntax.BreakStmt, *syntax.ContinueStmt:
		default:
			tracked = false // a statement this walk does not read
		}
	}
	block(s.Body)
	return tracked
}

// trackHalves records the halves of a split whose uses splitViewsTracked
// has checked, so a split of one of them is tracked too (T142).
func (c *bodyChecker) trackHalves(s *syntax.SplitStmt) {
	if c.trackedHalves == nil {
		c.trackedHalves = make(map[Object]bool)
	}
	for _, id := range []*syntax.Ident{s.A, s.B} {
		if obj := c.info.Defs[id]; obj != nil {
			c.trackedHalves[obj] = true
		}
	}
}
