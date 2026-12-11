package lower

import (
	"pert/internal/check"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (b *builder) address(e syntax.Expr) {
	if _, ok := b.info.Types[e].(*types.Array); !ok {
		return
	}
	switch obj := b.object(e).(type) {
	case *check.Local, *check.Param:
		b.addressed[obj] = true
	}
}

// I7: determine which array bindings need stable storage before emitting
// any of their initializers or uses. Resolution distinguishes shadowed names.
func (b *builder) scan(node any) {
	if b.err != nil {
		return
	}
	switch n := node.(type) {
	case *syntax.Block:
		for _, s := range n.Stmts {
			b.scan(s)
		}
	case *syntax.LetStmt:
		b.scan(n.Value)
	case *syntax.ReturnStmt:
		b.scan(n.Value)
	case *syntax.DiscardStmt:
		b.scan(n.Value)
	case *syntax.ExprStmt:
		b.scan(n.X)
	case *syntax.AssignStmt:
		b.scan(n.Value)
	case *syntax.IfStmt:
		b.scan(n.Cond)
		if !b.excluded(n.Then) {
			b.scan(n.Then)
		}
		if n.Else != nil && !b.excluded(n.Else) {
			b.scan(n.Else)
		}
	case *syntax.MatchStmt:
		b.scan(n.Subject)
		for _, arm := range n.Arms {
			if !b.excluded(arm) {
				b.scan(arm.Body)
			}
		}
	case *syntax.ForStmt:
		b.scan(n.Iter)
		b.scan(n.End)
		b.scan(n.Body)
	case *syntax.WhileStmt:
		b.scan(n.Cond)
		b.scan(n.Body)
	case *syntax.SelectExpr:
		b.scan(n.X)
	case *syntax.MoveExpr:
		b.scan(n.Place)
	case *syntax.ArmReturn:
		b.scan(n.Value)
	case *syntax.IfExpr:
		b.scan(n.Cond)
		if !b.excluded(n.Then) {
			b.scan(n.Then)
		}
		if !b.excluded(n.Else) {
			b.scan(n.Else)
		}
	case *syntax.MatchExpr:
		b.scan(n.Subject)
		for _, arm := range n.Arms {
			if !b.excluded(arm) {
				b.scan(arm.Value)
			}
		}
	case *syntax.ParenExpr:
		b.scan(n.X)
	case *syntax.TryExpr:
		b.scan(n.X)
	case *syntax.Lit:
		if n.Kind != "int" && n.Kind != "float" && n.Kind != "bool" && n.Kind != "text" {
			b.unsupported(n.Sp, "%s literal", n.Kind)
		}
	case *syntax.PathExpr:
		if f, ok := b.info.Types[n].(*types.Func); ok && !f.C {
			b.unsupported(n.Sp, "first-class function value")
		}
	case *syntax.UnaryExpr:
		b.scan(n.X)
	case *syntax.BinaryExpr:
		b.scan(n.X)
		b.scan(n.Y)
	case *syntax.ArrayExpr:
		for _, elem := range n.Elems {
			b.scan(elem)
		}
	case *syntax.IndexExpr:
		b.address(n.X)
		b.scan(n.X)
		b.scan(n.Index)
	case *syntax.CallExpr:
		switch fn := b.object(n.Fun).(type) {
		case *check.Builtin:
			if fn.Name() == "checked_slice" && len(n.Args) > 0 {
				b.address(n.Args[0].X)
			}
		case *check.Func, *check.VariantObj, *check.TypeObj:
		default:
			if f, ok := b.info.Types[n.Fun].(*types.Func); ok && f.C {
				b.scan(n.Fun) // A23: a call through a C callback pointer
			} else {
				b.unsupported(n.Sp, "indirect call")
			}
		}
		for _, arg := range n.Args {
			b.scan(arg.X)
		}
		for _, init := range n.Fields {
			b.scan(init.Value)
		}
	case *syntax.TypedCallExpr:
		for _, arg := range n.Args {
			b.scan(arg.X)
		}
	}
}
