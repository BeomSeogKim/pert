package lower

import (
	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (b *builder) stmts(block *syntax.Block) {
	for _, s := range block.Stmts {
		if !b.live() {
			break
		}
		b.stmt(s)
	}
}

func (b *builder) stmt(s syntax.Stmt) {
	switch s := s.(type) {
	case nil:
	case *syntax.Block:
		b.stmts(s)
	case *syntax.LetStmt:
		v := b.expr(s.Value)
		if b.live() {
			b.bind(s.Name, v, s.Sp)
		}
	case *syntax.ReturnStmt:
		b.returnValue(s.Value)
	case *syntax.ExprStmt:
		b.expr(s.X)
	case *syntax.DiscardStmt:
		b.expr(s.Value)
	case *syntax.AssignStmt:
		b.assign(s)
	case *syntax.IfStmt:
		cond := b.expr(s.Cond)
		if !b.live() {
			return
		}
		b.ifArms(cond, nil, func() *ir.Value {
			b.stmts(s.Then)
			return nil
		}, func() *ir.Value {
			b.stmt(s.Else)
			return nil
		})
	case *syntax.MatchStmt:
		b.matchStmt(s)
	case *syntax.ForStmt:
		b.forStmt(s)
	case *syntax.BreakStmt:
		b.breakLoop(s.Sp)
	case *syntax.ContinueStmt:
		b.continueLoop(s.Sp)
	case *syntax.WhileStmt:
		b.unsupported(s.Sp, "while statement")
	case *syntax.SplitStmt:
		b.unsupported(s.Sp, "split_write statement")
	case *syntax.SpawnStmt:
		b.unsupported(s.Sp, "thread::spawn statement")
	}
}

func (b *builder) returnValue(e syntax.Expr) {
	var v *ir.Value
	if e != nil {
		v = b.expr(e)
	}
	if b.live() {
		if v != nil && v.Type == unit {
			v = nil
		}
		b.end(&ir.Return{Value: v})
	}
}

// I3, I6: resolve the destination slot before evaluating the replacement.
func (b *builder) assign(s *syntax.AssignStmt) {
	slot := b.bindings[b.object(s.Target)].slot
	if s.Op != "=" || slot == nil {
		b.unsupported(s.Sp, "assignment %s to a non-local or projected place", s.Op)
		return
	}
	v := b.expr(s.Value)
	if b.live() {
		b.emit(ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{v}}, nil, s.Sp)
	}
}

func (b *builder) ifExpr(e *syntax.IfExpr, t types.Type) *ir.Value {
	cond := b.expr(e.Cond)
	if !b.live() {
		return nil
	}
	return b.ifArms(cond, t, func() *ir.Value { return b.expr(e.Then) },
		func() *ir.Value { return b.expr(e.Else) })
}

// I2, I7, S12: only continuing arms connect to the join; a statement join
// needs no parameter, and a value join carries the checked common type.
func (b *builder) ifArms(cond *ir.Value, t types.Type, then, otherwise func() *ir.Value) *ir.Value {
	yes, no := b.block(), b.block()
	b.end(&ir.Branch{Cond: cond, Then: yes, Else: no})
	b.current = yes
	join := b.join(nil, t, then())
	b.current = no
	join = b.join(join, t, otherwise())
	return b.enterJoin(join)
}

func (b *builder) join(join *ir.Block, t types.Type, value *ir.Value) *ir.Block {
	if !b.live() {
		return join
	}
	if join == nil {
		if t == nil {
			join = b.block()
		} else {
			join = b.block(t)
		}
	}
	jump := &ir.Jump{To: join}
	if value != nil {
		jump.Args = []*ir.Value{value}
	}
	b.end(jump)
	return join
}

func (b *builder) enterJoin(join *ir.Block) *ir.Value {
	b.current = join
	if join != nil && len(join.Params) != 0 {
		return join.Params[0]
	}
	return nil
}

func (b *builder) matchExpr(e *syntax.MatchExpr, t types.Type) *ir.Value {
	return b.match(e.Subject, t, e.Sp, len(e.Arms), func(i int) []syntax.Pattern {
		return e.Arms[i].Pats
	}, func(i int) *ir.Value {
		return b.expr(e.Arms[i].Value)
	})
}

func (b *builder) matchStmt(s *syntax.MatchStmt) {
	b.match(s.Subject, nil, s.Sp, len(s.Arms), func(i int) []syntax.Pattern {
		return s.Arms[i].Pats
	}, func(i int) *ir.Value {
		b.stmts(s.Arms[i].Body)
		return nil
	})
}

// I1, I2, S16: evaluate the subject once. Switch edges are parameterless;
// any payload is extracted inside the selected arm before its body.
func (b *builder) match(expr syntax.Expr, t types.Type, site source.Span, n int,
	pats func(int) []syntax.Pattern, arm func(int) *ir.Value) *ir.Value {
	subject := b.expr(expr)
	if !b.live() {
		return nil
	}
	dispatch := &ir.Switch{Value: subject}
	switch {
	case isVariant(subject.Type):
		dispatch.Value = b.emit(ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{subject}}, size, site)
	case types.IsInteger(subject.Type), subject.Type == boolean:
	default:
		// For other checked subject types the only supported pattern is _.
		dispatch.Value = b.constant(size, "0", site)
	}
	b.end(dispatch)
	var join *ir.Block
	for i := 0; i < n; i++ {
		p := pats(i)
		if len(p) != 1 {
			b.unsupported(site, "shared match arm")
			return nil
		}
		b.current = b.block()
		switch p := p[0].(type) {
		case *syntax.WildPat:
			dispatch.Default = b.current
		case *syntax.LitPat:
			var key uint64
			if p.Lit.Kind == "int" {
				n, _ := lit.Int(p.Lit.Text)
				key = n.Uint64()
				if p.Neg {
					key = -key
				}
			} else if p.Lit.Text == "true" {
				key = 1
			}
			dispatch.Values = append(dispatch.Values, key)
			dispatch.Cases = append(dispatch.Cases, b.current)
		case *syntax.VariantPat:
			v := b.use(p.Head).(*check.VariantObj)
			dispatch.Values = append(dispatch.Values, uint64(v.Variant.Index))
			dispatch.Cases = append(dispatch.Cases, b.current)
			for _, id := range p.Bindings {
				if id.Name == "_" {
					continue
				}
				payload := b.emit(ir.Op{Kind: ir.VariantPayload, Variant: v.Variant.Index,
					Args: []*ir.Value{subject}}, b.info.Defs[id].(*check.Local).Type, p.Sp)
				b.bind(id, payload, id.Sp)
			}
		default:
			b.unsupported(site, "match pattern %T", p)
			return nil
		}
		join = b.join(join, t, arm(i))
		if b.err != nil {
			return nil
		}
	}
	return b.enterJoin(join)
}

type loop struct {
	step *ir.Block
	done *ir.Block
}

// I1, S14, S15: hold the evaluated view and its length through the loop;
// continue increments the current index and break bypasses the increment.
func (b *builder) forStmt(s *syntax.ForStmt) {
	if s.End != nil {
		b.unsupported(s.Sp, "range iteration")
		return
	}
	view := b.expr(s.Iter)
	if !b.live() {
		return
	}
	viewType, ok := view.Type.(*types.View)
	if !ok {
		b.unsupported(s.Sp, "iteration over %s", view.Type)
		return
	}
	var elem types.Type
	switch seq := viewType.Seq.(type) {
	case *types.Slice:
		elem = seq.Elem
	case *types.Array:
		elem = seq.Elem
	default:
		b.unsupported(s.Sp, "iteration over %s", view.Type)
		return
	}
	length := b.emit(ir.Op{Kind: ir.ViewLen, Args: []*ir.Value{view}}, size, s.Sp)
	zero := b.constant(size, "0", s.Sp)
	head, body, done := b.block(size), b.block(), b.block()
	b.end(&ir.Jump{To: head, Args: []*ir.Value{zero}})

	b.current = head
	index := head.Params[0]
	test := b.emit(ir.Op{Kind: ir.Lt, Args: []*ir.Value{index, length}}, boolean, s.Sp)
	b.end(&ir.Branch{Cond: test, Then: body, Else: done})

	parent := b.loop
	current := &loop{done: done}
	b.loop = current
	b.current = body
	v := b.emit(ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{view, index}}, elem, s.Binding.Sp)
	b.bind(s.Binding, v, s.Binding.Sp)
	b.stmts(s.Body)
	if b.live() {
		b.continueLoop(s.Sp)
	}
	if current.step != nil && b.err == nil {
		b.current = current.step
		one := b.constant(size, "1", s.Sp)
		next := b.emit(ir.Op{Kind: ir.Add, Args: []*ir.Value{index, one}}, size, s.Sp)
		b.end(&ir.Jump{To: head, Args: []*ir.Value{next}})
	}
	b.loop = parent
	b.current = done
}

func (b *builder) breakLoop(site source.Span) {
	if b.loop == nil {
		b.unsupported(site, "break outside a loop")
		return
	}
	b.end(&ir.Jump{To: b.loop.done})
}

func (b *builder) continueLoop(site source.Span) {
	if b.loop == nil {
		b.unsupported(site, "continue outside a loop")
		return
	}
	if b.loop.step == nil {
		b.loop.step = b.block()
	}
	b.end(&ir.Jump{To: b.loop.step})
}
