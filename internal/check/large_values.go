package check

import (
	"fmt"

	"pert/internal/syntax"
	"pert/internal/types"
)

// largeValues reports, in one function body, each use of a large array
// (LargeArray) as a whole value: stage 0 keeps such an array only in
// memory (T9, V4, T135). Supported are a repeat literal that initializes
// a binding or replaces a whole var, and the place uses that lowering
// reaches through storage: an element or `[..]`, a field, iteration over
// a place, len, and a read or write argument that is a place.
func (c *bodyChecker) largeValues(body *syntax.Block) {
	large := func(e syntax.Expr) bool {
		t := c.info.Types[e]
		return t != nil && t != invalid && LargeArray(t)
	}
	report := func(e syntax.Expr) {
		c.report(UnsupportedCode, bodySpan(e), fmt.Sprintf("a whole value of an array with more than %d elements not supported in stage 0", LargeElements))
	}
	var value, place func(e syntax.Expr)
	// repeatInit accepts a repeat literal that fills storage in place.
	repeatInit := func(e syntax.Expr) bool {
		if a, ok := ungroupOwnership(e).(*syntax.ArrayExpr); ok && a.Repeat != nil && large(e) {
			value(a.Elems[0])
			value(a.Repeat)
			return true
		}
		return false
	}
	// place walks a place expression: its root and projections are not
	// values; indices and other operands are.
	place = func(e syntax.Expr) {
		switch x := ungroupOwnership(e).(type) {
		case *syntax.PathExpr:
		case *syntax.SelectExpr:
			place(x.X)
		case *syntax.IndexExpr:
			place(x.X)
			value(x.Index)
		default:
			value(e)
		}
	}
	value = func(e syntax.Expr) {
		if e == nil {
			return
		}
		if large(e) {
			report(e) // place contexts call place, never value
			return
		}
		switch x := e.(type) {
		case *syntax.ParenExpr:
			value(x.X)
		case *syntax.IndexExpr:
			place(x.X)
			value(x.Index)
		case *syntax.SelectExpr:
			place(x.X)
		case *syntax.CallExpr:
			c.largeCall(x, value, place, large)
		case *syntax.TypedCallExpr:
			for _, a := range x.Args {
				value(a.X)
			}
		case *syntax.BinaryExpr:
			if (x.Op == "==" || x.Op == "!=") && large(x.X) {
				// E26, E27, K8 (T162): structural equality borrows its
				// operands; places compare in storage.
				place(x.X)
				place(x.Y)
				return
			}
			value(x.X)
			value(x.Y)
		default:
			walkConstExpr(e, func(sub syntax.Expr) bool {
				if sub == e {
					return true
				}
				value(sub)
				return false
			})
		}
	}
	var stmt func(s syntax.Stmt)
	block := func(b *syntax.Block) {
		if b != nil {
			for _, s := range b.Stmts {
				stmt(s)
			}
		}
	}
	stmt = func(s syntax.Stmt) {
		switch s := s.(type) {
		case *syntax.Block:
			block(s)
		case *syntax.LetStmt:
			if !repeatInit(s.Value) {
				value(s.Value)
			}
		case *syntax.AssignStmt:
			place(s.Target)
			if _, whole := ungroupOwnership(s.Target).(*syntax.PathExpr); !(whole && s.Op == "=" && repeatInit(s.Value)) {
				value(s.Value)
			}
		case *syntax.DiscardStmt:
			value(s.Value)
		case *syntax.ExprStmt:
			value(s.X)
		case *syntax.ReturnStmt:
			value(s.Value)
		case *syntax.IfStmt:
			value(s.Cond)
			block(s.Then)
			stmt(s.Else)
		case *syntax.WhileStmt:
			value(s.Cond)
			block(s.Body)
		case *syntax.ForStmt:
			if s.End == nil && IterBorrows(c.info, s.Iter) {
				place(s.Iter)
			} else {
				value(s.Iter)
				value(s.End)
			}
			block(s.Body)
		case *syntax.MatchStmt:
			value(s.Subject)
			for _, arm := range s.Arms {
				block(arm.Body)
			}
		case *syntax.SplitStmt:
			place(s.Place)
			value(s.Index)
			block(s.Body)
			block(s.Else)
		case *syntax.SpawnStmt:
			value(s.Scope)
			for _, a := range s.Args {
				value(a.X)
			}
			block(s.Body)
			block(s.Else)
		}
	}
	block(body)
}

// largeCall walks a call's operands: a write argument and a read argument
// that is a place lend storage (O8, O10; lowering passes a large read
// argument by address), len measures a place, and every other operand is
// a value.
func (c *bodyChecker) largeCall(e *syntax.CallExpr, value, place func(syntax.Expr), large func(syntax.Expr) bool) {
	f, _ := c.info.Types[e.Fun].(*types.Func)
	if b, ok := c.info.Uses[lengthCallee(e)].(*Builtin); ok && b.Ident == "len" && len(e.Args) == 1 && isPlaceForm(e.Args[0].X) {
		place(e.Args[0].X)
		return
	}
	if _, builtin := c.info.Uses[lengthCallee(e)].(*Builtin); !builtin {
		value(e.Fun)
	}
	for i, a := range e.Args {
		switch {
		case a.Write:
			place(a.X)
		case f != nil && i < len(f.Params) && f.Params[i].Mode == syntax.Read && large(a.X) && isPlaceForm(a.X):
			place(a.X)
		default:
			value(a.X)
		}
	}
	for _, init := range e.Fields {
		value(init.Value)
	}
}

// isPlaceForm reports a binding, a constant, or a field or checked element
// of one: an expression lowering reaches through its storage.
func isPlaceForm(e syntax.Expr) bool {
	switch x := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		return true
	case *syntax.SelectExpr:
		return isPlaceForm(x.X)
	case *syntax.IndexExpr:
		return x.Index != nil && isPlaceForm(x.X)
	}
	return false
}
