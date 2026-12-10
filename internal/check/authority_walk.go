package check

import "pert/internal/syntax"

func (c *authorityChecker) block(b *syntax.Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		c.stmt(s)
	}
}

func (c *authorityChecker) stmt(stmt syntax.Stmt) {
	switch s := stmt.(type) {
	case *syntax.Block:
		c.block(s)
	case *syntax.LetStmt:
		c.typ(s.Type, false)
		c.expr(s.Value)
	case *syntax.ReturnStmt:
		c.expr(s.Value)
	case *syntax.IfStmt:
		c.expr(s.Cond)
		c.block(s.Then)
		c.stmt(s.Else)
	case *syntax.WhileStmt:
		c.expr(s.Cond)
		c.block(s.Body)
	case *syntax.ForStmt:
		c.expr(s.Iter)
		c.expr(s.End)
		c.block(s.Body)
	case *syntax.MatchStmt:
		c.expr(s.Subject)
		for _, arm := range s.Arms {
			c.block(arm.Body)
		}
	case *syntax.SplitStmt:
		c.expr(s.Place)
		c.expr(s.Index)
		c.block(s.Body)
		c.block(s.Else)
	case *syntax.SpawnStmt:
		c.expr(s.Scope)
		c.call(c.use(s.Fn), s.Fn.Sp)
		c.args(s.Args)
		c.block(s.Body)
		c.block(s.Else)
	case *syntax.DiscardStmt:
		c.expr(s.Value)
	case *syntax.ExprStmt:
		c.expr(s.X)
	case *syntax.AssignStmt:
		c.expr(s.Target)
		c.expr(s.Value)
	}
}

func (c *authorityChecker) args(args []*syntax.Arg) {
	for _, a := range args {
		c.expr(a.X)
	}
}

func (c *authorityChecker) expr(expr syntax.Expr) {
	switch e := expr.(type) {
	case *syntax.BinaryExpr:
		c.expr(e.X)
		c.expr(e.Y)
	case *syntax.UnaryExpr:
		c.expr(e.X)
	case *syntax.CallExpr:
		if path := bodyPath(e.Fun); path != nil && e.Fields == nil {
			c.call(c.use(path), e.Sp)
		}
		c.expr(e.Fun)
		c.args(e.Args)
		for _, f := range e.Fields {
			c.expr(f.Value)
		}
	case *syntax.IndexExpr:
		c.expr(e.X)
		c.expr(e.Index)
	case *syntax.SelectExpr:
		c.expr(e.X)
	case *syntax.TryExpr:
		c.expr(e.X)
	case *syntax.ParenExpr:
		c.expr(e.X)
	case *syntax.ArrayExpr:
		for _, x := range e.Elems {
			c.expr(x)
		}
		c.expr(e.Repeat)
	case *syntax.TypedCallExpr:
		c.call(c.info.Uses[e.Head], e.Sp)
		for _, t := range e.TArgs {
			c.typ(t, false)
		}
		c.args(e.Args)
	case *syntax.LayoutExpr:
		c.typ(e.Type, false)
	case *syntax.MoveExpr:
		c.expr(e.Place)
	case *syntax.IfExpr:
		c.expr(e.Cond)
		c.expr(e.Then)
		c.expr(e.Else)
	case *syntax.MatchExpr:
		c.expr(e.Subject)
		for _, arm := range e.Arms {
			c.expr(arm.Value)
		}
	case *syntax.ArmReturn:
		c.expr(e.Value)
	}
}
