package check

import (
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
)

// TargetDescriptor gives standalone passes the same v0 facts that driver
// checks obtain from the pinned toolchain (G12, G27).
func (prog *Program) TargetDescriptor(id string) targetfile.Descriptor {
	if d, ok := prog.Targets[id]; ok {
		return d
	}
	return targetfile.Default(id)
}

// targetArms is what G10 excludes from one target's checking: the arm
// nodes, keyed as the walkers meet them (the then *syntax.Block and the
// else syntax.Stmt of an IfStmt, the Then and Else syntax.Expr of an
// IfExpr, a *syntax.StmtArm or *syntax.ValueArm), and the spans of their
// bodies: the patterns of a match arm are checked on every target that
// checks the match, since coverage (S16, S17) uses all of them.
type targetArms struct {
	nodes map[any]bool
	spans []source.Span
}

// implicitElse keys the absent else of an IfStmt whose target-dependent
// condition selects its then arm: no path of that target leaves the if
// without the then arm (G10, I2). It is no parsed arm, so F13 omits it.
type implicitElse struct{ s *syntax.IfStmt }

// TargetArmExcluded reports whether G10 excluded a parsed arm on target.
func (prog *Program) TargetArmExcluded(target string, arm any) bool {
	return prog.excludedArms[target].nodes[arm]
}

// TargetElseExcluded also accounts for the implicit else edge of a statement.
func (prog *Program) TargetElseExcluded(target string, stmt *syntax.IfStmt) bool {
	if stmt.Else == nil {
		return prog.TargetArmExcluded(target, implicitElse{stmt})
	}
	return prog.TargetArmExcluded(target, stmt.Else)
}

// SelectTargetArms evaluates, after Bodies, the target-dependent
// conditions and subjects of every body and const initializer for each
// target (G9, G10), records the arms each target excludes, and returns a
// TARGET.0002 report without a target for every parsed arm that none of
// targets checked (F13).
func (prog *Program) SelectTargetArms(targets []string) []diag.Occurrence {
	return prog.SelectTargetPrograms(nil, targets)
}

// SelectTargetPrograms records G10 exclusions on the program elaborated
// for each target and combines their coverage for F13. The programs share
// parsed nodes. A missing entry uses the receiver's target-neutral types.
func (prog *Program) SelectTargetPrograms(programs map[string]*Program, targets []string) []diag.Occurrence {
	prog.excludedArms = make(map[string]targetArms)
	all := prog.walkArms("")
	checked := make(map[any]bool)
	for _, target := range targets {
		p := programs[target]
		if p == nil {
			p = prog
		}
		w := p.walkArms(target)
		if p.excludedArms == nil {
			p.excludedArms = make(map[string]targetArms)
		}
		p.excludedArms[target] = w.excluded
		for _, arm := range w.arms {
			if !w.excluded.nodes[arm.node] {
				checked[arm.node] = true
			}
		}
	}
	var reports []diag.Occurrence
	for _, arm := range all.arms {
		if !checked[arm.node] {
			reports = append(reports, diag.At("TARGET.0002", diag.Report, arm.span, "arm is checked on no declared target"))
		}
	}
	return reports
}

// TargetFindings returns the findings of target: each finding without a
// target or with this one whose primary span lies outside the arms G10
// excludes from the target's checking, with the target set (G9).
func (prog *Program) TargetFindings(findings []diag.Occurrence, target string) []diag.Occurrence {
	excluded := prog.excludedArms[target].spans
	var scoped []diag.Occurrence
	for _, d := range findings {
		if d.Target != "" && d.Target != target || insideArm(d.Span, excluded) {
			continue
		}
		d.Target = target
		scoped = append(scoped, d)
	}
	return scoped
}

func insideArm(span any, arms []source.Span) bool {
	s, ok := span.(diag.Span)
	if !ok {
		return false
	}
	for _, arm := range arms {
		if arm.File != nil && arm.File.Path == s.Path && arm.Start <= s.Start && s.End <= arm.End {
			return true
		}
	}
	return false
}

// OwnershipTarget is Ownership for target: the arms G10 excludes from it
// are not checked, and each finding carries the target (G9).
func OwnershipTarget(prog *Program, target string) []diag.Occurrence {
	// G31: normal completion deferred by Bodies is decided per target too.
	findings := append(withTarget(ownershipFor(prog, target), target), prog.completionFindings(target)...)
	return append(findings, prog.targetConstFindings(target)...)
}

// LoansTarget is Loans for target: the arms G10 excludes from it are not
// walked, and only findings outside them carry the target (G9).
func LoansTarget(prog *Program, target string) []diag.Occurrence {
	return prog.TargetFindings(loansFor(prog, target), target)
}

// NoallocTarget is Noalloc for target: the arms G10 excludes from it
// contribute no site, and each finding carries the target (G9, C3).
func NoallocTarget(prog *Program, target string) ([]NoallocResult, []diag.Occurrence) {
	results, ds := noallocFor(prog, target)
	return results, withTarget(ds, target)
}

func withTarget(ds []diag.Occurrence, target string) []diag.Occurrence {
	for i := range ds {
		ds[i].Target = target
	}
	return ds
}

type armSite struct {
	node any
	span source.Span
}

// armWalk visits every arm outside the arms already excluded. With an
// empty target it evaluates nothing and so visits every parsed arm.
type armWalk struct {
	c        *bodyChecker
	excluded targetArms
	arms     []armSite
}

func (prog *Program) walkArms(target string) *armWalk {
	d := prog.TargetDescriptor(target)
	if target == "" {
		d.PointerBits = 64 // The target-neutral walk inventories every arm.
	}
	c := &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d}
	w := &armWalk{c: c, excluded: targetArms{nodes: make(map[any]bool)}}
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			c.mod = mod
			for _, decl := range mod.File.Decls {
				switch d := decl.(type) {
				case *syntax.FnDecl:
					w.signature(d.Params, d.Result)
					w.block(d.Body)
				case *syntax.ExternDecl:
					w.signature(d.Params, d.Result)
				case *syntax.ConstDecl:
					w.typ(d.Type)
					w.expr(d.Value)
				case *syntax.StructDecl:
					for _, f := range d.Fields {
						w.typ(f.Type)
					}
				case *syntax.EnumDecl:
					for _, v := range d.Variants {
						for _, p := range v.Payload {
							w.typ(p)
						}
						w.expr(v.Discr)
					}
				}
			}
		}
	}
	return w
}

func (w *armWalk) signature(params []*syntax.Param, result syntax.Type) {
	for _, p := range params {
		w.typ(p.Type)
	}
	w.typ(result)
}

func (w *armWalk) typ(t syntax.Type) {
	switch t := t.(type) {
	case *syntax.ArrayType:
		w.typ(t.Elem)
		w.expr(t.Len)
	case *syntax.NamedType:
		for _, arg := range t.Args {
			w.typ(arg)
		}
	case *syntax.FnType:
		for _, p := range t.Params {
			w.typ(p.Type)
		}
		w.typ(t.Result)
	}
}

// arm records the arm node with span, its whole parsed extent for F13,
// and excludes it when excluded; body is the extent whose findings the
// exclusion drops (G9).
func (w *armWalk) arm(node any, span, body source.Span, excluded bool, visit func()) {
	w.arms = append(w.arms, armSite{node, span})
	if excluded {
		w.excluded.nodes[node] = true
		w.excluded.spans = append(w.excluded.spans, body)
		return
	}
	visit()
}

// condition reports the value of a target-dependent condition whose
// evaluation succeeds (G10); evaluation that would trap selects nothing.
func (w *armWalk) condition(cond syntax.Expr) (value, ok bool) {
	if w.c.target.ID == "" || !w.constant(cond, make(map[*Const]bool)) || !w.dependent(cond, make(map[*Const]bool)) {
		return false, false
	}
	v, fail := w.c.evalLength(cond, bodyBool, make(map[*Const]bool))
	if fail != nil || v.typ != bodyBool {
		return false, false
	}
	return v.boolean, true
}

// G10: the selected value arm of an if, or nil if the target excludes neither.
func (w *armWalk) ifValueArm(e *syntax.IfExpr) syntax.Expr {
	value, known := w.condition(e.Cond)
	if !known {
		return nil
	}
	if value {
		return e.Then
	}
	return e.Else
}

// subject returns the index of the arm that a target-dependent subject
// selects, or -1 when it selects none (G10).
func (w *armWalk) subject(subject syntax.Expr, arms [][]syntax.Pattern) int {
	if w.c.target.ID == "" || !w.constant(subject, make(map[*Const]bool)) || !w.dependent(subject, make(map[*Const]bool)) {
		return -1
	}
	v, fail := w.c.evalLength(subject, w.c.lengthHint(subject), make(map[*Const]bool))
	if fail != nil {
		return -1
	}
	for i, pats := range arms {
		for _, p := range pats {
			if w.c.lengthMatch(p, v) {
				return i
			}
		}
	}
	return -1
}

func (w *armWalk) valueArm(e *syntax.MatchExpr) int {
	if w.c.target.ID == "" {
		return -1
	}
	pats := make([][]syntax.Pattern, len(e.Arms))
	for i, arm := range e.Arms {
		pats[i] = arm.Pats
	}
	return w.subject(e.Subject, pats)
}

// constant reports whether e has only the forms of a constant expression
// (T29), in every operand and arm, evaluated or not. seen holds the
// constants already visited; a cycle fails evaluation instead (I19).
func (w *armWalk) constant(e syntax.Expr, seen map[*Const]bool) bool {
	all := func(es ...syntax.Expr) bool {
		for _, e := range es {
			if e != nil && !w.constant(e, seen) {
				return false
			}
		}
		return true
	}
	args := func(as []*syntax.Arg) bool {
		for _, a := range as {
			if a.Write || !w.constant(a.X, seen) {
				return false
			}
		}
		return true
	}
	switch e := e.(type) {
	case *syntax.Lit, *syntax.LayoutExpr, *syntax.UnitExpr:
		return true
	case *syntax.PathExpr:
		switch o := w.c.use(e.Path).(type) {
		case *TargetConst:
			return true
		case *VariantObj:
			return variantArity(o) == 0
		case *Const:
			if seen[o] {
				return true
			}
			seen[o] = true
			return o.Decl != nil && w.constant(o.Decl.Value, seen)
		}
	case *syntax.ParenExpr:
		return all(e.X)
	case *syntax.UnaryExpr:
		return all(e.X)
	case *syntax.BinaryExpr:
		return all(e.X, e.Y)
	case *syntax.ArrayExpr:
		return all(e.Elems...) && all(e.Repeat) // T35
	case *syntax.IndexExpr:
		return e.Index != nil && all(e.X, e.Index) // T35
	case *syntax.SelectExpr:
		return all(e.X) // T35
	case *syntax.TypedCallExpr:
		b, builtin := w.c.info.Uses[e.Head].(*Builtin)
		return builtin && constantBuiltin(b.Ident) && args(e.Args)
	case *syntax.CallExpr:
		// T29: a named aggregate constructor.
		path := bodyPath(e.Fun)
		if path == nil {
			return false
		}
		switch o := w.c.use(path).(type) {
		case *TypeObj, *VariantObj:
		case *Builtin:
			return constantBuiltin(o.Ident) && args(e.Args)
		default:
			return false
		}
		if !args(e.Args) {
			return false
		}
		for _, f := range e.Fields {
			if !all(f.Value) {
				return false
			}
		}
		return true
	case *syntax.IfExpr:
		return all(e.Cond, e.Then, e.Else)
	case *syntax.MatchExpr:
		if !all(e.Subject) {
			return false
		}
		for _, arm := range e.Arms {
			if !all(arm.Value) {
				return false
			}
		}
		return true
	}
	return false
}

// dependent reports whether e contains a pinned target constant or a
// layout query, directly or through a constant it names, at any depth
// (G10). seen holds the constants already visited.
func (w *armWalk) dependent(e syntax.Expr, seen map[*Const]bool) bool {
	some := func(es ...syntax.Expr) bool {
		for _, e := range es {
			if e != nil && w.dependent(e, seen) {
				return true
			}
		}
		return false
	}
	args := func(as []*syntax.Arg) bool {
		for _, a := range as {
			if w.dependent(a.X, seen) {
				return true
			}
		}
		return false
	}
	switch e := e.(type) {
	case *syntax.PathExpr:
		switch o := w.c.use(e.Path).(type) {
		case *TargetConst:
			return true
		case *Const:
			if !seen[o] {
				seen[o] = true
				return o.Decl != nil && w.dependent(o.Decl.Value, seen)
			}
		}
	case *syntax.LayoutExpr:
		return true
	case *syntax.TypedCallExpr:
		switch e.Head.Name {
		case "sizeof", "alignof", "offsetof":
			return true
		}
		return args(e.Args)
	case *syntax.ParenExpr:
		return some(e.X)
	case *syntax.UnaryExpr:
		return some(e.X)
	case *syntax.BinaryExpr:
		return some(e.X, e.Y)
	case *syntax.CallExpr:
		if some(e.Fun) || args(e.Args) {
			return true
		}
		for _, f := range e.Fields {
			if some(f.Value) {
				return true
			}
		}
	case *syntax.IndexExpr:
		return some(e.X, e.Index)
	case *syntax.SelectExpr:
		return some(e.X)
	case *syntax.TryExpr:
		return some(e.X)
	case *syntax.ArrayExpr:
		return some(e.Elems...) || some(e.Repeat)
	case *syntax.MoveExpr:
		return some(e.Place)
	case *syntax.IfExpr:
		return some(e.Cond, e.Then, e.Else)
	case *syntax.MatchExpr:
		if some(e.Subject) {
			return true
		}
		for _, arm := range e.Arms {
			if some(arm.Value) {
				return true
			}
		}
	case *syntax.ArmReturn:
		return some(e.Value)
	}
	return false
}

func (w *armWalk) block(b *syntax.Block) {
	if b != nil {
		for _, s := range b.Stmts {
			w.stmt(s)
		}
	}
}

func (w *armWalk) stmt(stmt syntax.Stmt) {
	switch s := stmt.(type) {
	case *syntax.Block:
		w.block(s)
	case *syntax.LetStmt:
		w.typ(s.Type)
		w.expr(s.Value)
	case *syntax.ReturnStmt:
		w.expr(s.Value)
	case *syntax.IfStmt:
		w.expr(s.Cond)
		value, ok := w.condition(s.Cond)
		w.arm(s.Then, s.Then.Sp, s.Then.Sp, ok && !value, func() { w.block(s.Then) })
		if s.Else != nil {
			w.arm(s.Else, stmtSpan(s.Else), stmtSpan(s.Else), ok && value, func() { w.stmt(s.Else) })
		} else if ok && value {
			w.excluded.nodes[implicitElse{s}] = true
		}
	case *syntax.WhileStmt:
		w.expr(s.Cond)
		w.block(s.Body)
	case *syntax.ForStmt:
		w.expr(s.Iter)
		w.expr(s.End)
		w.block(s.Body)
	case *syntax.MatchStmt:
		w.expr(s.Subject)
		pats := make([][]syntax.Pattern, len(s.Arms))
		for i, arm := range s.Arms {
			pats[i] = arm.Pats
		}
		selected := w.subject(s.Subject, pats)
		for i, arm := range s.Arms {
			w.arm(arm, arm.Sp, arm.Body.Sp, selected >= 0 && i != selected, func() { w.block(arm.Body) })
		}
	case *syntax.SplitStmt:
		w.expr(s.Place)
		w.expr(s.Index)
		w.block(s.Body)
		w.block(s.Else)
	case *syntax.SpawnStmt:
		w.expr(s.Scope)
		w.args(s.Args)
		w.block(s.Body)
		w.block(s.Else)
	case *syntax.DiscardStmt:
		w.expr(s.Value)
	case *syntax.ExprStmt:
		w.expr(s.X)
	case *syntax.AssignStmt:
		w.expr(s.Target)
		w.expr(s.Value)
	}
}

func stmtSpan(s syntax.Stmt) source.Span {
	switch s := s.(type) {
	case *syntax.Block:
		return s.Sp
	case *syntax.IfStmt:
		return s.Sp
	}
	return source.Span{}
}

func (w *armWalk) args(args []*syntax.Arg) {
	for _, a := range args {
		w.expr(a.X)
	}
}

func (w *armWalk) expr(expr syntax.Expr) {
	switch e := expr.(type) {
	case *syntax.BinaryExpr:
		w.expr(e.X)
		w.expr(e.Y)
	case *syntax.UnaryExpr:
		w.expr(e.X)
	case *syntax.CallExpr:
		w.expr(e.Fun)
		w.args(e.Args)
		for _, f := range e.Fields {
			w.expr(f.Value)
		}
	case *syntax.IndexExpr:
		w.expr(e.X)
		w.expr(e.Index)
	case *syntax.SelectExpr:
		w.expr(e.X)
	case *syntax.TryExpr:
		w.expr(e.X)
	case *syntax.ParenExpr:
		w.expr(e.X)
	case *syntax.ArrayExpr:
		for _, elem := range e.Elems {
			w.expr(elem)
		}
		w.expr(e.Repeat)
	case *syntax.TypedCallExpr:
		for _, t := range e.TArgs {
			w.typ(t)
		}
		w.args(e.Args)
	case *syntax.LayoutExpr:
		w.typ(e.Type)
	case *syntax.MoveExpr:
		w.expr(e.Place)
	case *syntax.IfExpr:
		w.expr(e.Cond)
		value, ok := w.condition(e.Cond)
		w.arm(e.Then, bodySpan(e.Then), bodySpan(e.Then), ok && !value, func() { w.expr(e.Then) })
		if e.Else != nil {
			w.arm(e.Else, bodySpan(e.Else), bodySpan(e.Else), ok && value, func() { w.expr(e.Else) })
		}
	case *syntax.MatchExpr:
		w.expr(e.Subject)
		selected := w.valueArm(e)
		for i, arm := range e.Arms {
			w.arm(arm, arm.Sp, bodySpan(arm.Value), selected >= 0 && i != selected, func() { w.expr(arm.Value) })
		}
	case *syntax.ArmReturn:
		w.expr(e.Value)
	}
}
