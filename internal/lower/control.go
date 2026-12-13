package lower

import (
	"fmt"
	"strings"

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
	b.cleanups(block)
}

func (b *builder) stmt(s syntax.Stmt) {
	switch s := s.(type) {
	case nil:
	case *syntax.Block:
		b.stmts(s)
	case *syntax.LetStmt:
		if slot := b.largeRepeat(s.Value, nil); slot != nil {
			// T9, T135: a large array is filled in its binding's storage.
			if b.live() && s.Name.Name != "_" {
				b.bindings[b.info.Defs[s.Name]] = binding{slot: slot}
			}
			b.cleanups(check.FullExpression{Node: s}) // O37
			return
		}
		v := b.expr(s.Value)
		if b.live() {
			b.bind(s.Name, v, s.Sp)
		}
		b.cleanups(check.FullExpression{Node: s}) // O37
	case *syntax.ReturnStmt:
		b.returnValue(s, s.Value)
	case *syntax.ExprStmt:
		b.expr(s.X)
		b.cleanups(check.FullExpression{Node: s}) // O37
	case *syntax.DiscardStmt:
		b.expr(s.Value)
		b.cleanups(s)
		b.cleanups(check.FullExpression{Node: s}) // O37
	case *syntax.AssignStmt:
		b.assign(s)
		b.cleanups(check.FullExpression{Node: s}) // O37
	case *syntax.IfStmt:
		cond := b.expr(s.Cond)
		b.cleanups(check.FullExpression{Node: s.Cond}) // O37
		if !b.live() {
			return
		}
		switch {
		case b.excluded(s.Then):
			b.stmt(s.Else)
		case b.program.TargetElseExcluded(b.target.ID, s):
			b.stmts(s.Then)
		default:
			b.ifArms(cond, s.Cond, nil, func() *ir.Value {
				b.stmts(s.Then)
				return nil
			}, func() *ir.Value {
				b.stmt(s.Else)
				return nil
			})
		}
	case *syntax.MatchStmt:
		b.matchStmt(s)
	case *syntax.ForStmt:
		b.forStmt(s)
	case *syntax.BreakStmt:
		b.cleanups(s)
		b.breakLoop(s.Sp)
	case *syntax.ContinueStmt:
		b.cleanups(s)
		b.continueLoop(s.Sp)
	case *syntax.WhileStmt:
		b.whileStmt(s)
	case *syntax.SplitStmt:
		b.split(s)
	case *syntax.SpawnStmt:
		b.spawn(s)
	}
}

func (b *builder) returnValue(node any, e syntax.Expr) {
	var v *ir.Value
	if e != nil {
		v = b.expr(e)
	}
	if b.live() {
		b.cleanups(node)
		if v != nil && v.Type == unit {
			v = nil
		}
		b.end(&ir.Return{Value: v})
	}
}

// E2, E7, I1, I2, O22: evaluate the Result once and transfer only the
// selected payload before releasing the owners on the failure edge.
func (b *builder) tryExpr(e *syntax.TryExpr) *ir.Value {
	x := b.expr(e.X)
	if !b.live() {
		return nil
	}
	operand, okType := x.Type.(*types.Result)
	if !okType {
		b.err = fmt.Errorf("%s: lowering: propagation operand has type %s, want Result", e.Sp.At(), x.Type)
		return nil
	}
	const ok, failed = 0, 1 // T22: Ok, Err
	tag := b.emit(ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{x}}, size, e.Sp)
	success, failure := b.block(), b.block()
	dispatch := &ir.Switch{Value: tag, Values: []uint64{ok, failed}, Cases: []*ir.Block{success, failure}}
	switch b.info.KnownResultConstructor(e.X) {
	case "Ok":
		dispatch.Selected = success
	case "Err":
		dispatch.Selected = failure
	}
	b.end(dispatch)
	b.current = failure
	err := b.emit(ir.Op{Kind: ir.VariantPayload, Variant: failed, Args: []*ir.Value{x}}, operand.Err, e.Sp)
	result := b.emit(ir.Op{Kind: ir.MakeVariant, Variant: failed, Args: []*ir.Value{err}}, b.fn.Result, e.Sp)
	b.cleanups(e)
	b.end(&ir.Return{Value: result})
	b.current = success
	return b.emit(ir.Op{Kind: ir.VariantPayload, Variant: ok, Args: []*ir.Value{x}}, operand.Ok, e.Sp)
}

// I3, I6: resolve the destination slot and its field path before
// evaluating the replacement. I4: a compound assignment reads the old
// value once before the right-hand side and applies the checked operator.
func (b *builder) assign(s *syntax.AssignStmt) {
	op, compound := binaryOps[strings.TrimSuffix(s.Op, "=")]
	if s.Op != "=" && (!compound || op >= ir.Eq) {
		b.unsupported(s.Sp, "assignment %s", s.Op)
		return
	}
	root, fields := b.fieldPath(s.Target)
	slot := b.bindings[b.object(root)].slot
	if slot != nil && len(fields) == 0 && s.Op == "=" && b.largeRepeat(s.Value, slot) != nil {
		return // T9, T135: a large array is refilled in place
	}
	if slot == nil || check.LargeArray(slot.Type) {
		// T135: a large value is reached by address, never loaded whole.
		b.assignAddr(s, op)
		return
	}
	var old *ir.Value
	if s.Op != "=" {
		old = b.emit(ir.Op{Kind: ir.Load, Slot: slot}, slot.Type, s.Sp)
		if len(fields) > 0 {
			old = b.emit(ir.Op{Kind: ir.Field, Args: []*ir.Value{old}, Fields: fields}, b.info.Types[s.Target], s.Sp)
		}
	}
	v := b.expr(s.Value)
	if !b.live() {
		return
	}
	if old != nil {
		v = b.emit(ir.Op{Kind: op, Args: []*ir.Value{old, v}}, old.Type, s.Sp)
	}
	for _, site := range b.cleanup.Edges[s] {
		prior := b.emit(ir.Op{Kind: ir.Load, Slot: slot}, slot.Type, site.Span)
		if len(fields) > 0 {
			prior = b.emit(ir.Op{Kind: ir.Field, Args: []*ir.Value{prior}, Fields: fields}, site.Type, site.Span)
		}
		b.release(prior, site.Span)
	}

	if len(fields) == 0 {
		b.emit(ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{v}}, nil, s.Sp)
	} else {
		b.emit(ir.Op{Kind: ir.StoreField, Slot: slot, Fields: fields, Args: []*ir.Value{v}}, nil, s.Sp)
	}
}

// I3, I4, I6: a destination selected by an element index is addressed,
// its subexpressions evaluated left to right and its index bounds-checked,
// once and before the right-hand side; the store goes through that address.
func (b *builder) assignAddr(s *syntax.AssignStmt, op ir.OpKind) {
	ptr := b.placeAddr(s.Target, s.Sp)
	if !b.live() {
		return
	}
	var old *ir.Value
	if s.Op != "=" {
		old = b.emit(ir.Op{Kind: ir.LoadAddr, Args: []*ir.Value{ptr}}, b.info.Types[s.Target], s.Sp)
	}
	v := b.expr(s.Value)
	if !b.live() {
		return
	}
	if old != nil {
		v = b.emit(ir.Op{Kind: op, Args: []*ir.Value{old, v}}, old.Type, s.Sp)
	}
	for _, site := range b.cleanup.Edges[s] {
		prior := b.emit(ir.Op{Kind: ir.LoadAddr, Args: []*ir.Value{ptr}}, site.Type, site.Span)
		b.release(prior, site.Span)
	}
	b.emit(ir.Op{Kind: ir.StoreAddr, Args: []*ir.Value{ptr, v}}, nil, s.Sp)
}

// fieldPath splits a place into its root and the T15 field indices that
// select from it, outermost first.
func (b *builder) fieldPath(e syntax.Expr) (syntax.Expr, []int) {
	var fields []int
	for {
		switch x := e.(type) {
		case *syntax.ParenExpr:
			e = x.X
			continue
		case *syntax.SelectExpr:
			fields = append([]int{fieldIndex(b.info.Types[x.X], x.Name.Name)}, fields...)
			e = x.X
			continue
		}
		return e, fields
	}
}

func fieldIndex(t types.Type, name string) int {
	if named, ok := t.(*types.Named); ok {
		for i, f := range named.Obj.Fields {
			if f.Name == name {
				return i
			}
		}
	}
	return -1
}

func (b *builder) ifExpr(e *syntax.IfExpr, t types.Type) *ir.Value {
	cond := b.expr(e.Cond)
	if !b.live() {
		return nil
	}
	if b.excluded(e.Then) {
		return b.arm(e, e.Else)
	}
	if b.excluded(e.Else) {
		return b.arm(e, e.Then)
	}
	return b.ifArms(cond, e.Cond, t, func() *ir.Value { return b.arm(e, e.Then) },
		func() *ir.Value { return b.arm(e, e.Else) })
}

// arm evaluates a value arm of the conditional e: its value, or, where e
// is lent as a place, its address (addrOf, T145).
func (b *builder) arm(e, value syntax.Expr) *ir.Value {
	if b.addrArms[e] {
		return b.addrOf(value, check.ExprSpan(value))
	}
	return b.expr(value)
}

// I2, I7, S12: only continuing arms connect to the join; a statement join
// needs no parameter, and a value join carries the checked common type.
func (b *builder) ifArms(cond *ir.Value, expr syntax.Expr, t types.Type, then, otherwise func() *ir.Value) *ir.Value {
	yes, no := b.block(), b.block()
	b.endBranch(&ir.Branch{Cond: cond, Then: yes, Else: no}, expr)
	b.current = yes
	join := b.join(nil, t, then())
	b.current = no
	join = b.join(join, t, otherwise())
	return b.enterJoin(join)
}

// I7, C33: carry checked source selection alongside the emitted edges.
func (b *builder) endBranch(branch *ir.Branch, cond syntax.Expr) {
	if value, known := b.info.KnownBool(cond); known {
		branch.Selected = branch.Else
		if value {
			branch.Selected = branch.Then
		}
	}
	b.end(branch)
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
		if b.excluded(e.Arms[i]) || check.ArmUnselected(b.info, e.Subject, i, func(j int) []syntax.Pattern { return e.Arms[j].Pats }) {
			return nil
		}
		return e.Arms[i].Pats
	}, func(i int) *ir.Value {
		return b.arm(e, e.Arms[i].Value)
	})
}

func (b *builder) matchStmt(s *syntax.MatchStmt) {
	b.match(s.Subject, nil, s.Sp, len(s.Arms), func(i int) []syntax.Pattern {
		if b.excluded(s.Arms[i]) || check.ArmUnselected(b.info, s.Subject, i, func(j int) []syntax.Pattern { return s.Arms[j].Pats }) {
			return nil
		}
		return s.Arms[i].Pats
	}, func(i int) *ir.Value {
		b.stmts(s.Arms[i].Body)
		return nil
	})
}

// I1, I2, S16, G10: evaluate the subject once and lower the reachable arms.
// Switch edges are parameterless; each selected alternative extracts its payload.
func (b *builder) match(expr syntax.Expr, t types.Type, site source.Span, n int,
	pats func(int) []syntax.Pattern, arm func(int) *ir.Value) *ir.Value {
	var subject *ir.Value
	outer := b.subjectAddr
	defer func() { b.subjectAddr = outer }()
	b.subjectAddr = nil
	if b.payloadPlaces(expr, n, pats) {
		// F1, O19, O20 (T152): a payload bound from a named place is that
		// place; it is lent at its address in the subject's storage.
		b.subjectAddr = b.placeAddr(expr, site)
		if b.live() {
			subject = b.emit(ir.Op{Kind: ir.LoadAddr, Args: []*ir.Value{b.subjectAddr}}, b.info.Types[expr], site)
		}
	} else {
		subject = b.expr(expr)
	}
	b.cleanups(check.FullExpression{Node: expr}) // O37: a statement subject
	if !b.live() {
		return nil
	}
	dispatch := &ir.Switch{Value: subject}
	switch {
	case isVariant(subject.Type):
		dispatch.Value = b.emit(ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{subject}}, size, site)
	case types.IsInteger(subject.Type), subject.Type == boolean, subject.Type == types.Typ[types.Char]:
	default:
		// For other checked subject types the only supported pattern is _.
		dispatch.Value = b.constant(size, "0", site)
	}
	b.end(dispatch)
	var join *ir.Block
	// S16, Y24: once the default edge is set, later arms cannot match.
	for i := 0; i < n && dispatch.Default == nil; i++ {
		p := pats(i)
		if len(p) == 0 {
			continue
		}
		b.current = b.block()
		if len(p) > 1 {
			b.sharedArm(subject, dispatch, p)
		} else {
			b.singleArm(subject, dispatch, p[0], site)
		}
		if b.err != nil {
			return nil
		}
		value := arm(i)
		b.cleanups(p[0])
		if b.err != nil {
			return nil
		}
		// G10: an excluded arm's type error may have invalidated the
		// target-neutral match type. Only the selected value reaches here.
		if t == types.Typ[types.Invalid] && value != nil {
			t = value.Type
		}
		join = b.join(join, t, value)
	}
	v := b.enterJoin(join)
	b.cleanups(check.FullExpression{Node: check.MatchEnd{Subject: expr}}) // O37 (T153)
	return v
}

func (b *builder) singleArm(subject *ir.Value, dispatch *ir.Switch, pat syntax.Pattern, site source.Span) {
	switch p := pat.(type) {
	case *syntax.WildPat, *syntax.UnitPat:
		// Y24: `()` is the one unit value, so it takes every subject.
		dispatch.Default = b.current
		b.releaseIgnored(subject, p)
	case *syntax.LitPat:
		var key uint64
		if p.Lit.Kind == "int" {
			n, _ := lit.Int(p.Lit.Text)
			key = n.Uint64()
			if p.Neg {
				key = -key
			}
		} else if p.Lit.Kind == "char" {
			key = uint64(lit.Char(p.Lit.Text)) // Y24: a char pattern keys on its scalar value
		} else if p.Lit.Text == "true" {
			key = 1
		}
		dispatch.Values = append(dispatch.Values, key)
		dispatch.Cases = append(dispatch.Cases, b.current)
	case *syntax.VariantPat:
		values := b.variantArm(subject, dispatch, p)
		for _, id := range p.Bindings {
			if value := values[b.info.Defs[id]]; value != nil {
				b.bindPayload(id, value)
			}
		}
	default:
		b.unsupported(site, "match pattern %T", p)
	}
}

func (b *builder) variantArm(subject *ir.Value, dispatch *ir.Switch, p *syntax.VariantPat) map[check.Object]*ir.Value {
	v, ok := b.use(p.Head).(*check.VariantObj)
	if !ok {
		// S16, D22: this head should have been rejected during checking.
		b.err = fmt.Errorf("%s: lowering: pattern head names no variant", p.Sp.At())
		return nil
	}
	dispatch.Values = append(dispatch.Values, uint64(v.Variant.Index))
	dispatch.Cases = append(dispatch.Cases, b.current)
	b.releaseIgnored(subject, p)
	values := make(map[check.Object]*ir.Value)
	for j, id := range p.Bindings {
		if id.Name != "_" && b.subjectAddr != nil && b.payloadPlace(b.info.Defs[id]) {
			// F1, T152: the payload's place in the subject's storage.
			obj := b.info.Defs[id].(*check.Local)
			values[obj] = b.emit(ir.Op{Kind: ir.FieldAddr, Args: []*ir.Value{b.subjectAddr},
				Fields: []int{payloadIndex(subject.Type, v.Variant.Index, j)}}, &types.RawPtr{Elem: obj.Type}, p.Sp)
			continue
		}
		if id.Name != "_" {
			obj := b.info.Defs[id].(*check.Local)
			values[obj] = b.emit(ir.Op{Kind: ir.VariantPayload, Variant: v.Variant.Index, Fields: []int{j},
				Args: []*ir.Value{subject}}, obj.Type, p.Sp)
		}
	}
	return values
}

// S17, Y14, I2, I7: each alternative extracts its active payload before
// transferring the agreed bindings to the one shared body.
func (b *builder) sharedArm(subject *ir.Value, dispatch *ir.Switch, pats []syntax.Pattern) {
	var ids []*syntax.Ident
	body := b.current
	for _, id := range pats[0].(*syntax.VariantPat).Bindings {
		if id.Name != "_" {
			ids = append(ids, id)
			t := b.info.Defs[id].(*check.Local).Type
			if b.payloadPlace(b.info.Defs[id]) {
				t = &types.RawPtr{Elem: t} // T152: the payload's address
			}
			body.Params = append(body.Params, b.value(t))
		}
	}
	for _, pat := range pats {
		b.current = b.block()
		values := b.variantArm(subject, dispatch, pat.(*syntax.VariantPat))
		if b.err != nil {
			return
		}
		jump := &ir.Jump{To: body}
		for _, id := range ids {
			jump.Args = append(jump.Args, values[b.info.Defs[id]])
		}
		b.end(jump)
	}
	b.current = body
	for i, id := range ids {
		b.bindPayload(id, body.Params[i])
	}
}

// payloadPlaces reports a subject that names storage and an arm binding a
// payload that lowering keeps in memory (an addressed binding that does
// not copy): such payloads are bound at their place (F1, T152).
func (b *builder) payloadPlaces(expr syntax.Expr, n int, pats func(int) []syntax.Pattern) bool {
	if !b.cellPlace(expr) {
		return false
	}
	for i := range n {
		for _, p := range pats(i) {
			if v, ok := p.(*syntax.VariantPat); ok {
				for _, id := range v.Bindings {
					if b.payloadPlace(b.info.Defs[id]) {
						return true
					}
				}
			}
		}
	}
	return false
}

// payloadPlace reports a payload binding lent at its place: an addressed
// binding of a type that does not copy implicitly.
func (b *builder) payloadPlace(obj check.Object) bool {
	local, ok := obj.(*check.Local)
	return ok && b.addressed[obj] && local.Type != nil && !check.CopiesImplicitly(local.Type)
}

// bindPayload binds a payload: at its address in the subject's storage
// when variantArm gave one (T152), else as a value.
func (b *builder) bindPayload(id *syntax.Ident, value *ir.Value) {
	obj := b.info.Defs[id]
	if p, ok := value.Type.(*types.RawPtr); ok && b.subjectAddr != nil && b.payloadPlace(obj) {
		b.bindings[obj] = binding{slot: &ir.Slot{Name: id.Name, Type: p.Elem, Ref: value}}
		return
	}
	b.bind(id, value, id.Sp)
}

type loop struct {
	step *ir.Block
	done *ir.Block
}

// I1, S14, S15: hold the evaluated view and its length through the loop;
// continue increments the current index and break bypasses the increment.
func (b *builder) forStmt(s *syntax.ForStmt) {
	if s.End != nil {
		b.rangeFor(s)
		return
	}
	// S14, O18, Y23: a bare array is traversed through a view of its
	// storage: a binding's slot, the place a projection of a binding
	// selects, or a spilled temporary; a bare slice is already a view.
	projected := (check.IterBorrows(b.info, s.Iter) || conditionalArms(s.Iter) != nil) && b.object(s.Iter) == nil
	view := b.sequence(s.Iter, s.Sp, projected, nil)
	if !b.live() {
		return
	}
	seqType := view.Type
	if v, ok := seqType.(*types.View); ok {
		seqType = v.Seq
	}
	var elem types.Type
	switch seq := seqType.(type) {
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
	if !check.CopiesImplicitly(elem) {
		// S14, O19: an element that does not copy is a shared loan of the
		// element in the traversed storage, so the loop variable names
		// that place and never a copy of it.
		b.countedPlaces(s, zero, length, func(index *ir.Value) *ir.Value {
			return b.emit(ir.Op{Kind: ir.ElemAddr, Args: []*ir.Value{view, index}}, &types.RawPtr{Elem: elem}, s.Binding.Sp)
		})
	} else {
		b.counted(s, zero, length, func(index *ir.Value) *ir.Value {
			return b.emit(ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{view, index}}, elem, s.Binding.Sp)
		})
	}
	// S14, O22, O23: the traversed temporary ends with the statement, after
	// the loop's fall-through and break edges join.
	b.cleanups(s)
}

// I1, S14: evaluate both bounds once, left to right; the loop variable
// takes each value of the ascending half-open range, none when lo >= hi.
func (b *builder) rangeFor(s *syntax.ForStmt) {
	lo := b.expr(s.Iter)
	if !b.live() {
		return
	}
	hi := b.expr(s.End)
	b.cleanups(check.FullExpression{Node: s.End}) // O37 (R12-2): the bounds' temporaries
	if !b.live() {
		return
	}
	b.counted(s, lo, hi, func(index *ir.Value) *ir.Value { return index })
}

// counted runs the body of s for each index from start while index < limit,
// binding the value that element gives for the index. The increment cannot
// overflow because index < limit holds before it.
func (b *builder) counted(s *syntax.ForStmt, start, limit *ir.Value, element func(index *ir.Value) *ir.Value) {
	b.countedLoop(s, start, limit, func(index *ir.Value) {
		b.bind(s.Binding, element(index), s.Binding.Sp)
	})
}

// countedPlaces binds the loop variable, for each index, to the storage
// that the address element returns.
func (b *builder) countedPlaces(s *syntax.ForStmt, start, limit *ir.Value, element func(index *ir.Value) *ir.Value) {
	b.countedLoop(s, start, limit, func(index *ir.Value) {
		addr := element(index)
		if s.Binding.Name == "_" || !b.live() {
			return
		}
		elem := addr.Type.(*types.RawPtr).Elem
		slot := &ir.Slot{ID: len(b.fn.Slots), Name: s.Binding.Name, Type: elem, Ref: addr}
		b.fn.Slots = append(b.fn.Slots, slot)
		b.bindings[b.info.Defs[s.Binding]] = binding{slot: slot}
	})
}

func (b *builder) countedLoop(s *syntax.ForStmt, start, limit *ir.Value, bindElement func(index *ir.Value)) {
	t := start.Type
	head, body, done := b.block(t), b.block(), b.block()
	b.end(&ir.Jump{To: head, Args: []*ir.Value{start}})

	b.current = head
	index := head.Params[0]
	test := b.emit(ir.Op{Kind: ir.Lt, Args: []*ir.Value{index, limit}}, boolean, s.Sp)
	b.end(&ir.Branch{Cond: test, Then: body, Else: done})

	parent := b.loop
	current := &loop{done: done}
	b.loop = current
	b.current = body
	bindElement(index)
	b.stmts(s.Body)
	if b.live() {
		b.continueLoop(s.Sp)
	}
	if current.step != nil && b.err == nil {
		b.current = current.step
		one := b.constant(t, "1", s.Sp)
		next := b.emit(ir.Op{Kind: ir.Add, Args: []*ir.Value{index, one}}, t, s.Sp)
		b.end(&ir.Jump{To: head, Args: []*ir.Value{next}})
	}
	b.loop = parent
	b.current = done
}

// S13, S15: the condition is evaluated at the head of every iteration;
// continue returns to the head and break leaves the loop.
func (b *builder) whileStmt(s *syntax.WhileStmt) {
	head := b.block()
	b.end(&ir.Jump{To: head})
	b.current = head
	cond := b.expr(s.Cond)
	b.cleanups(check.FullExpression{Node: s.Cond}) // O37: each evaluation
	if !b.live() {
		return
	}
	body, done := b.block(), b.block()
	b.endBranch(&ir.Branch{Cond: cond, Then: body, Else: done}, s.Cond)

	parent := b.loop
	b.loop = &loop{step: head, done: done}
	b.current = body
	b.stmts(s.Body)
	if b.live() {
		b.end(&ir.Jump{To: head})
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

// payloadIndex is the storage field of payload position of variant in a
// value of type t (T20): after the tag, Option has its one payload, Result
// one field per variant, and an enum one field per payload of each
// variant in declared order, as the LLVM backend lays them out.
func payloadIndex(t types.Type, variant, position int) int {
	switch t := t.(type) {
	case *types.Result:
		return 1 + variant
	case *types.Named:
		field := 1
		for _, v := range t.Obj.Variants[:variant] {
			field += len(v.Payloads)
		}
		return field + position
	}
	return 1
}
