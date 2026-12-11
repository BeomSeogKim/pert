package check

import (
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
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
