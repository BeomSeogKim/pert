package check

import (
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// deferredCompletion is a function whose normal completion (S11) the
// target-neutral Bodies could not decide, because a control expression in
// it depends on target data (G31).
type deferredCompletion struct {
	fn  *syntax.FnDecl
	mod *Module
	at  source.Span
}

// completionFindings decides S11 for each deferred function on target,
// with its pinned constants and layout and the arms G10 excludes from it
// (G31). A form the walk does not model is taken to complete normally, so
// the walk only removes FLOW.0001 where an ending is established.
func (prog *Program) completionFindings(target string) []diag.Occurrence {
	if len(prog.Info.deferredCompletion) == 0 {
		return nil
	}
	d := prog.TargetDescriptor(target)
	w := &completionWalk{
		prog:   prog,
		target: target,
		c:      &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d},
	}
	var findings []diag.Occurrence
	for _, rec := range prog.Info.deferredCompletion {
		w.c.mod = rec.mod
		if !w.block(rec.fn.Body) {
			occ := diag.At("FLOW.0001", diag.Error, rec.at, "non-unit function has a path without a return")
			occ.Target = target
			findings = append(findings, occ)
		}
	}
	return findings
}

type completionWalk struct {
	prog   *Program
	target string
	c      *bodyChecker
}

func (w *completionWalk) excluded(arm any) bool { return w.prog.TargetArmExcluded(w.target, arm) }

// known is the value of a Boolean established for this target (I2, I19).
func (w *completionWalk) known(e syntax.Expr) (value, known bool) {
	return w.c.constantBool(e)
}

func (w *completionWalk) block(b *syntax.Block) bool {
	for _, s := range b.Stmts {
		if w.stmt(s) {
			return true
		}
	}
	return false
}

// S11, S12, S13: a statement ends when every path through it that this
// target can select ends.
func (w *completionWalk) stmt(s syntax.Stmt) bool {
	switch s := s.(type) {
	case *syntax.Block:
		return w.block(s)
	case *syntax.ReturnStmt, *syntax.BreakStmt, *syntax.ContinueStmt:
		return true
	case *syntax.LetStmt:
		return w.expr(s.Value)
	case *syntax.DiscardStmt:
		return w.expr(s.Value)
	case *syntax.ExprStmt:
		return w.expr(s.X)
	case *syntax.IfStmt:
		if w.expr(s.Cond) {
			return true
		}
		then := !w.excluded(s.Then) && w.block(s.Then)
		otherwise := s.Else != nil && !w.excluded(s.Else) && w.stmt(s.Else)
		if value, known := w.known(s.Cond); known {
			if value {
				return then
			}
			return otherwise
		}
		// G10: an excluded branch is not a path on this target.
		thenEnds := then || w.excluded(s.Then)
		elseEnds := otherwise || s.Else != nil && w.excluded(s.Else) || s.Else == nil && w.prog.TargetElseExcluded(w.target, s)
		return thenEnds && elseEnds
	case *syntax.MatchStmt:
		if w.expr(s.Subject) {
			return true
		}
		pats := func(j int) []syntax.Pattern { return s.Arms[j].Pats }
		any := false
		for i, arm := range s.Arms {
			if w.excluded(arm) || ArmUnselected(w.c.info, s.Subject, i, pats) {
				continue
			}
			if !w.block(arm.Body) {
				return false
			}
			any = true
		}
		return any
	case *syntax.WhileStmt:
		if value, known := w.known(s.Cond); known && value && !loopBreaks(s.Body) {
			return true // S11, S15, G31
		}
		return w.expr(s.Cond)
	}
	return false
}

// expr reports an expression that cannot complete on this target: typed
// never, or a short-circuit or conditional whose selected part cannot.
func (w *completionWalk) expr(e syntax.Expr) bool {
	if e == nil {
		return false
	}
	if w.c.info.Types[e] == bodyNever {
		return true
	}
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return w.expr(e.X)
	case *syntax.BinaryExpr:
		if w.expr(e.X) {
			return true
		}
		if e.Op == "&&" || e.Op == "||" {
			value, known := w.known(e.X)
			return known && value == (e.Op == "&&") && w.expr(e.Y)
		}
	case *syntax.IfExpr:
		if w.expr(e.Cond) {
			return true
		}
		if value, known := w.known(e.Cond); known {
			if value {
				return w.expr(e.Then)
			}
			return w.expr(e.Else)
		}
		return (w.excluded(e.Then) || w.expr(e.Then)) && (w.excluded(e.Else) || w.expr(e.Else))
	}
	return false
}

// loopBreaks reports whether a break in body may leave the loop whose
// body it is (S15): a break statement or a break arm outside any nested
// loop. A break arm in a nested loop's header is counted too, and an
// unrecognized statement is taken to break, so the answer errs toward
// normal completion (S11 then keeps FLOW.0001).
func loopBreaks(body *syntax.Block) bool {
	exprBreaks := func(es ...syntax.Expr) bool {
		found := false
		for _, e := range es {
			walkConstExpr(e, func(x syntax.Expr) bool {
				if _, ok := x.(*syntax.ArmBreak); ok {
					found = true
				}
				return !found
			})
		}
		return found
	}
	var stmt func(s syntax.Stmt) bool
	block := func(b *syntax.Block) bool {
		if b == nil {
			return false
		}
		for _, s := range b.Stmts {
			if stmt(s) {
				return true
			}
		}
		return false
	}
	stmt = func(s syntax.Stmt) bool {
		switch s := s.(type) {
		case nil:
			return false
		case *syntax.BreakStmt:
			return true
		case *syntax.ContinueStmt:
			return false
		case *syntax.Block:
			return block(s)
		case *syntax.LetStmt:
			return exprBreaks(s.Value)
		case *syntax.DiscardStmt:
			return exprBreaks(s.Value)
		case *syntax.ExprStmt:
			return exprBreaks(s.X)
		case *syntax.ReturnStmt:
			return exprBreaks(s.Value)
		case *syntax.AssignStmt:
			return exprBreaks(s.Target, s.Value)
		case *syntax.IfStmt:
			return exprBreaks(s.Cond) || block(s.Then) || stmt(s.Else)
		case *syntax.MatchStmt:
			if exprBreaks(s.Subject) {
				return true
			}
			for _, arm := range s.Arms {
				if block(arm.Body) {
					return true
				}
			}
			return false
		case *syntax.WhileStmt:
			return exprBreaks(s.Cond) // S15: a break in its body is its own
		case *syntax.ForStmt:
			return exprBreaks(s.Iter, s.End)
		case *syntax.SplitStmt:
			return exprBreaks(s.Place, s.Index) || block(s.Body) || block(s.Else)
		case *syntax.SpawnStmt:
			args := []syntax.Expr{s.Scope}
			for _, a := range s.Args {
				args = append(args, a.X)
			}
			return exprBreaks(args...) || block(s.Body) || block(s.Else)
		}
		return true
	}
	return block(body)
}

// targetConstFindings evaluates, for one declared target, every constant
// whose initializer depends on target data and so has no target-neutral
// value (G8, I19): an invalid operation reached on this target is
// CONST.0003 at the operation (Q5), and a value that lowering cannot keep
// is TOOL.0015 (V4), so that a program check accepts also builds.
func (prog *Program) targetConstFindings(target string) []diag.Occurrence {
	d := prog.TargetDescriptor(target)
	if d.ID == "" {
		return nil
	}
	c := &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d}
	var findings []diag.Occurrence
	report := func(code string, at source.Span, message string) {
		occ := diag.At(code, diag.Error, at, message)
		occ.Target = target
		findings = append(findings, occ)
	}
	prog.atomicTargetFindings(c, report)
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			c.mod = mod
			for _, decl := range mod.File.Decls {
				cd, ok := decl.(*syntax.ConstDecl)
				if !ok {
					continue
				}
				k, ok := prog.Info.Defs[cd.Name].(*Const)
				if !ok || k.Type == nil || k.Type == invalid || k.Value != nil ||
					prog.declFailed(target, cd) || !c.targetDependent(cd.Value, make(map[*Const]bool)) {
					continue
				}
				v, fail := c.evalLength(cd.Value, k.Type, map[*Const]bool{k: true})
				switch {
				case fail == nil && types.Identical(v.typ, k.Type) && !isFloat(v.typ) && c.toConstValue(v, k.Type) != nil:
				case fail != nil && fail.code == "CONST.0003" && within(fail.expr, cd.Value):
					report("CONST.0003", bodySpan(fail.expr), "evaluation of constant "+k.Name()+" is invalid on this target")
				case fail != nil && (fail.elsewhere() || fail.code == "CONST.0001" || !within(fail.expr, cd.Value)):
					// Reported target-neutrally, or by the constant it names.
				default:
					report(UnsupportedCode, bodySpan(cd.Value), "constant "+k.Name()+" of this form for a target not supported in stage 0")
				}
			}
		}
	}
	return findings
}
