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

// O18, Y23: a borrowed field or element place needs the storage of the
// binding it projects.
func (b *builder) addressRoot(e syntax.Expr) {
	if _, array := b.info.Types[e].(*types.Array); !array {
		return
	}
	for {
		switch x := e.(type) {
		case *syntax.ParenExpr:
			e = x.X
		case *syntax.SelectExpr:
			e = x.X
		case *syntax.IndexExpr:
			if x.Index == nil {
				return
			}
			if _, array := b.info.Types[x.X].(*types.Array); !array {
				return // an element of a view is caller storage
			}
			e = x.X
		case *syntax.PathExpr:
			switch obj := b.use(x.Path).(type) {
			case *check.Local, *check.Param:
				b.addressed[obj] = true
			}
			return
		default:
			return
		}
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
		b.scan(n.Target)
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
		if n.End == nil && check.IterBorrows(b.info, n.Iter) && b.object(n.Iter) == nil {
			// S14, O18, Y23: the loop lends the storage of a projected
			// array place.
			b.addressRoot(n.Iter)
		}
		b.scan(n.Iter)
		b.scan(n.End)
		b.scan(n.Body)
	case *syntax.SplitStmt:
		b.scan(n.Place)
		b.scan(n.Index)
		b.scan(n.Body)
		b.scan(n.Else)
	case *syntax.SpawnStmt:
		b.scan(n.Scope)
		for _, arg := range n.Args {
			b.scan(arg.X)
		}
		b.scan(n.Body)
		b.scan(n.Else)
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
		if n.Kind != "int" && n.Kind != "float" && n.Kind != "bool" && n.Kind != "text" && n.Kind != "char" {
			b.unsupported(n.Sp, "%s literal", n.Kind)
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
		if n.Index == nil {
			b.addressRoot(n.X)
		}
		b.scan(n.X)
		b.scan(n.Index)
	case *syntax.CallExpr:
		switch fn := b.object(n.Fun).(type) {
		case *check.Builtin:
			if fn.Name() == "checked_slice" && len(n.Args) > 0 {
				b.address(n.Args[0].X)
				b.addressRoot(n.Args[0].X)
			}
		case *check.Func, *check.VariantObj, *check.TypeObj:
		default:
			b.scan(n.Fun) // I1: the callee is evaluated before arguments.
		}
		if ft, ok := b.info.Types[n.Fun].(*types.Func); ok {
			for i, arg := range n.Args {
				if i < len(ft.Params) && lentRead(ft, i) {
					// I7: a lent read argument needs the storage of the
					// binding it names or projects.
					b.address(arg.X)
					b.addressRoot(arg.X)
				}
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
