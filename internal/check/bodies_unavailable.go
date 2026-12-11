package check

import (
	"pert/internal/syntax"
	"pert/internal/types"
)

// finishBodyTypes fills entries below a rejected construct. Its enclosing
// diagnostic explains why these expressions could not be typed.
func (c *bodyChecker) finishBodyTypes(node any) {
	if e, ok := node.(syntax.Expr); ok {
		if _, seen := c.info.Types[e]; !seen {
			c.info.Types[e] = invalid
		}
	}
	switch n := node.(type) {
	case *syntax.Block:
		if n != nil {
			for _, stmt := range n.Stmts {
				c.finishBodyTypes(stmt)
			}
		}
	case *syntax.LetStmt:
		c.finishBodyTypes(n.Type)
		c.finishBodyTypes(n.Value)
	case *syntax.ExprStmt:
		c.finishBodyTypes(n.X)
	case *syntax.DiscardStmt:
		c.finishBodyTypes(n.Value)
	case *syntax.AssignStmt:
		c.finishBodyTypes(n.Target)
		c.finishBodyTypes(n.Value)
	case *syntax.ReturnStmt:
		c.finishBodyTypes(n.Value)
	case *syntax.IfStmt:
		c.finishBodyTypes(n.Cond)
		c.finishBodyTypes(n.Then)
		c.finishBodyTypes(n.Else)
	case *syntax.MatchStmt:
		c.finishBodyTypes(n.Subject)
		for _, arm := range n.Arms {
			c.finishBodyPatterns(arm.Pats)
			c.finishBodyTypes(arm.Body)
		}
	case *syntax.ForStmt:
		c.finishBodyTypes(n.Iter)
		c.finishBodyTypes(n.End)
		c.finishBodyTypes(n.Body)
	case *syntax.WhileStmt:
		c.finishBodyTypes(n.Cond)
		c.finishBodyTypes(n.Body)
	case *syntax.SplitStmt:
		c.finishBodyTypes(n.Place)
		c.finishBodyTypes(n.Index)
		c.finishBodyTypes(n.Body)
		c.finishBodyTypes(n.Else)
	case *syntax.SpawnStmt:
		c.finishBodyTypes(n.Scope)
		c.finishBodyArgs(n.Args)
		c.finishBodyTypes(n.Body)
		c.finishBodyTypes(n.Else)
	case *syntax.ParenExpr:
		c.finishBodyTypes(n.X)
	case *syntax.UnaryExpr:
		c.finishBodyTypes(n.X)
	case *syntax.BinaryExpr:
		c.finishBodyTypes(n.X)
		c.finishBodyTypes(n.Y)
	case *syntax.CallExpr:
		c.finishBodyTypes(n.Fun)
		c.finishBodyArgs(n.Args)
		for _, field := range n.Fields {
			c.finishBodyTypes(field.Value)
		}
	case *syntax.TypedCallExpr:
		for _, t := range n.TArgs {
			c.finishBodyTypes(t)
		}
		c.finishBodyArgs(n.Args)
	case *syntax.IndexExpr:
		c.finishBodyTypes(n.X)
		c.finishBodyTypes(n.Index)
	case *syntax.ArrayExpr:
		for _, elem := range n.Elems {
			c.finishBodyTypes(elem)
		}
		c.finishBodyTypes(n.Repeat)
	case *syntax.IfExpr:
		c.finishBodyTypes(n.Cond)
		c.finishBodyTypes(n.Then)
		c.finishBodyTypes(n.Else)
	case *syntax.MatchExpr:
		c.finishBodyTypes(n.Subject)
		for _, arm := range n.Arms {
			c.finishBodyPatterns(arm.Pats)
			c.finishBodyTypes(arm.Value)
		}
	case *syntax.ArmReturn:
		c.finishBodyTypes(n.Value)
	case *syntax.TryExpr:
		c.finishBodyTypes(n.X)
	case *syntax.SelectExpr:
		c.finishBodyTypes(n.X)
	case *syntax.MoveExpr:
		c.finishBodyTypes(n.Place)
	case *syntax.LayoutExpr:
		c.finishBodyTypes(n.Type)
	case *syntax.ArrayType:
		c.finishBodyTypes(n.Len)
		c.finishBodyTypes(n.Elem)
	case *syntax.NamedType:
		for _, t := range n.Args {
			c.finishBodyTypes(t)
		}
	case *syntax.FnType:
		for _, p := range n.Params {
			c.finishBodyTypes(p.Type)
		}
		c.finishBodyTypes(n.Result)
	}
}

func (c *bodyChecker) finishBodyPatterns(pats []syntax.Pattern) {
	for _, p := range pats {
		if p, ok := p.(*syntax.LitPat); ok {
			c.finishBodyTypes(p.Lit)
		}
	}
}

func (c *bodyChecker) finishBodyArgs(args []*syntax.Arg) {
	for _, arg := range args {
		c.finishBodyTypes(arg.X)
	}
}

// T9: declaration resolution computes array lengths but does not record a
// type for the length expression. Do so for annotations in bodies.
func (c *bodyChecker) annotation(t syntax.Type) types.Type {
	typ := c.typeOf(t)
	c.annotationLengths(t)
	return typ
}

func (c *bodyChecker) annotationLengths(t syntax.Type) {
	switch t := t.(type) {
	case *syntax.ArrayType:
		c.expect(t.Len, bodySize, "TYPE.0001")
		c.annotationLengths(t.Elem)
	case *syntax.NamedType:
		for _, arg := range t.Args {
			c.annotationLengths(arg)
		}
	case *syntax.FnType:
		checkCallbackABI(c.info, t, c.report)
		for _, p := range t.Params {
			c.annotationLengths(p.Type)
		}
		c.annotationLengths(t.Result)
	}
}
