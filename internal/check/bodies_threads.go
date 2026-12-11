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
		seq = c.unsupported(bodySpan(s.Place), "split_write of elements containing views")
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
		if hasAttr(worker.Fn.Attrs, "test") {
			c.unsupported(s.Fn.Sp, "spawning an @test function")
		}
		for i, arg := range s.Args {
			p := worker.Type.Params[i]
			var actual types.Type
			switch p.Mode {
			case syntax.Read:
				actual = c.readArg(arg, p.Type)
			case syntax.Write:
				actual = c.writeArg(arg, p.Type)
			default:
				actual = c.expect(arg.X, p.Type, "TYPE.0001")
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
			} else if part := unsupportedThreadComponent(p.Type, false, make(map[*types.TypeName]bool)); part != "" {
				c.unsupported(arg.Sp, "worker argument containing "+part)
			}
		}
		if result == bodyNever {
			result = c.unsupported(s.Fn.Sp, "worker result of type "+result.String())
		} else if bad := firstThreadComponent(result, false, make(map[*types.TypeName]bool)); bad != "" {
			c.report("THREAD.0004", s.Fn.Sp, "worker result cannot cross threads at "+bad)
		} else if part := unsupportedThreadComponent(result, true, make(map[*types.TypeName]bool)); part != "" {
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
	if _, pending := result.(*types.Result); pending {
		if c.pendingJoins == nil {
			c.pendingJoins = make(map[*syntax.CallExpr]bool)
		}
		c.pendingJoins[e] = true
	}
	return result
}

// H5, E2, E4-E5: direct return, exhaustive match and propagation
// transfer or discharge the obligation. Indirect obligation flow needs
// the full Result analysis.
func (c *bodyChecker) acceptJoinedResult(e syntax.Expr) {
	if join, ok := ungroupOwnership(e).(*syntax.CallExpr); ok {
		delete(c.pendingJoins, join)
	}
}

// H7-H12 classify these types, but their obligation analysis, native
// storage or cleanup is outside the stage-0 implementation.
func unsupportedThreadComponent(t types.Type, allowResult bool, active map[*types.TypeName]bool) string {
	switch t := t.(type) {
	case *types.Array:
		return unsupportedThreadComponent(t.Elem, false, active)
	case *types.Slice:
		return unsupportedThreadComponent(t.Elem, false, active)
	case *types.View:
		return unsupportedThreadComponent(t.Seq, false, active)
	case *types.Option:
		return unsupportedThreadComponent(t.Elem, false, active)
	case *types.Result:
		if !allowResult {
			return "a nested or transferred Result obligation"
		}
		if bad := unsupportedThreadComponent(t.Ok, false, active); bad != "" {
			return bad
		}
		return unsupportedThreadComponent(t.Err, false, active)
	case *types.Named:
		if t.Obj.Decl == nil && t.Obj.Name == "AtomicU32" {
			return t.Obj.Name
		}
		if active[t.Obj] {
			return ""
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, field := range t.Obj.Fields {
			if bad := unsupportedThreadComponent(field.Type, false, active); bad != "" {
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
