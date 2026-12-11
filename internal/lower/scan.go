package lower

import (
	"pert/internal/check"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (b *builder) address(e syntax.Expr) {
	if !addressable(b.info.Types[e]) {
		return
	}
	switch obj := b.object(e).(type) {
	case *check.Local, *check.Param:
		b.addressed[obj] = true
	}
	for _, arm := range conditionalArms(e) {
		b.address(arm) // O36 (T145): the selected arm's place is lent
	}
}

// conditionalArms are the value arms of a conditional expression e, nil
// for any other expression.
func conditionalArms(e syntax.Expr) []syntax.Expr {
	switch x := ungroup(e).(type) {
	case *syntax.IfExpr:
		return []syntax.Expr{x.Then, x.Else}
	case *syntax.MatchExpr:
		arms := make([]syntax.Expr, len(x.Arms))
		for i, arm := range x.Arms {
			arms[i] = arm.Value
		}
		return arms
	}
	return nil
}

// O18, Y23: a borrowed field or element place needs the storage of the
// binding it projects.
func (b *builder) addressRoot(e syntax.Expr) {
	if !addressable(b.info.Types[e]) {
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
		case *syntax.IfExpr, *syntax.MatchExpr:
			// O36 (T145): each arm that is a place lends its storage.
			for _, arm := range conditionalArms(x) {
				if arm != nil {
					b.addressRoot(arm)
				}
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
		b.payloadSubject(n.Subject, func(yield func([]syntax.Pattern) bool) {
			for _, arm := range n.Arms {
				if !yield(arm.Pats) {
					return
				}
			}
		})
	case *syntax.ForStmt:
		if n.End == nil && (check.IterBorrows(b.info, n.Iter) || conditionalArms(n.Iter) != nil) && b.object(n.Iter) == nil {
			// S14, O18, Y23: the loop lends the storage of a projected
			// array place.
			b.addressRoot(n.Iter)
		}
		if n.End == nil && check.IterBorrows(b.info, n.Iter) && b.object(n.Iter) != nil {
			// S14 (T153): a traversed binding lends its own storage, never
			// a copy spilled for each evaluation of the loop.
			b.address(n.Iter)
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
		if worker, ok := b.use(n.Fn).(*check.Func); ok && worker.Type != nil {
			for i, arg := range n.Args {
				if i < len(worker.Type.Params) && lentRead(worker.Type, i) {
					b.address(arg.X) // H9, K17: the worker reads the caller's storage
					b.addressRoot(arg.X)
				}
			}
		}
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
		b.payloadSubject(n.Subject, func(yield func([]syntax.Pattern) bool) {
			for _, arm := range n.Arms {
				if !yield(arm.Pats) {
					return
				}
			}
		})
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
		if (n.Op == "==" || n.Op == "!=") && check.LargeArray(b.info.Types[n.X]) {
			// E26, E27: a large array field is compared in its parent slot.
			b.addressRoot(n.X)
			b.addressRoot(n.Y)
		}
		b.scan(n.X)
		b.scan(n.Y)
	case *syntax.ArrayExpr:
		for _, elem := range n.Elems {
			b.scan(elem)
		}
	case *syntax.IndexExpr:
		b.address(n.X)
		if n.Index == nil || check.LargeArray(b.info.Types[n.X]) {
			// O8, T13, O18: even a by-value parent must have storage
			// when indexing a large projected array or borrowing it whole.
			b.addressRoot(n.X)
		}
		b.scan(n.X)
		b.scan(n.Index)
	case *syntax.CallExpr:
		switch fn := b.object(n.Fun).(type) {
		case *check.Builtin:
			if (fn.Name() == "checked_slice" || atomicOperation(fn.Name())) && len(n.Args) > 0 {
				// H16, K17: an atomic operation reaches the cell's one
				// representation through the storage of its binding.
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

// addressable reports storage a borrow or an atomic operation reaches by
// address: an array (O18, Y23) or storage holding an AtomicU32 (K17).
func addressable(t types.Type) bool {
	_, array := t.(*types.Array)
	return array || check.HoldsAtomic(t)
}

// payloadSubject gives a match subject storage when an arm binds a payload
// that lowering keeps in memory: the binding is that payload's place in
// the subject (F1, T152). It runs after the arms are scanned.
func (b *builder) payloadSubject(subject syntax.Expr, arms func(func([]syntax.Pattern) bool)) {
	found := false
	arms(func(pats []syntax.Pattern) bool {
		for _, p := range pats {
			if v, ok := p.(*syntax.VariantPat); ok {
				for _, id := range v.Bindings {
					if b.payloadPlace(b.info.Defs[id]) {
						found = true
					}
				}
			}
		}
		return !found
	})
	if found {
		b.storageRoot(subject)
	}
}

// storageRoot marks the binding that a place projects as addressed,
// whatever the place's type, through the arms of a conditional.
func (b *builder) storageRoot(e syntax.Expr) {
	for {
		switch x := e.(type) {
		case *syntax.ParenExpr:
			e = x.X
		case *syntax.SelectExpr:
			e = x.X
		case *syntax.IndexExpr:
			if _, array := b.info.Types[x.X].(*types.Array); !array || x.Index == nil {
				return // an element of a view is caller storage
			}
			e = x.X
		case *syntax.PathExpr:
			switch obj := b.use(x.Path).(type) {
			case *check.Local, *check.Param:
				b.addressed[obj] = true
			}
			return
		case *syntax.IfExpr, *syntax.MatchExpr:
			for _, arm := range conditionalArms(x) {
				if arm != nil {
					b.storageRoot(arm)
				}
			}
			return
		default:
			return
		}
	}
}
