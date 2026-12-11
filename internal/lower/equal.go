package lower

import (
	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/types"
)

// equal lowers the == of E25 and E26 on two values of one type. E27: a
// structural comparison compares discriminants before active payloads and
// short-circuits in declaration and index order.
func (b *builder) equal(x, y *ir.Value, site source.Span) *ir.Value {
	if scalarComparison(x.Type) {
		return b.emit(ir.Op{Kind: ir.Eq, Args: []*ir.Value{x, y}}, boolean, site)
	}
	switch t := x.Type.(type) {
	case *types.Array:
		if scalarComparison(t.Elem) && t.Len > 0 {
			// K8: the elements of two arrays of scalars compare as views.
			view := &types.View{Seq: &types.Slice{Elem: t.Elem}}
			vx := b.emit(ir.Op{Kind: ir.SlotView, Slot: b.slot("", x, site)}, view, site)
			vy := b.emit(ir.Op{Kind: ir.SlotView, Slot: b.slot("", y, site)}, view, site)
			return b.emit(ir.Op{Kind: ir.Intrinsic, Callee: "equal_elements", Args: []*ir.Value{vx, vy}}, boolean, site)
		}
		return b.allEqual(x, y, int(t.Len), func(int) types.Type { return t.Elem }, site)
	case *types.Named:
		if t.Obj.Kind == types.StructType {
			return b.allEqual(x, y, len(t.Obj.Fields), func(i int) types.Type { return t.Obj.Fields[i].Type }, site)
		}
		payloads := make([]types.Type, len(t.Obj.Variants))
		for i, v := range t.Obj.Variants {
			payloads[i] = v.Payload
		}
		return b.variantsEqual(x, y, payloads, site)
	case *types.Option:
		return b.variantsEqual(x, y, []types.Type{nil, t.Elem}, site) // None, Some (T22)
	case *types.Result:
		return b.variantsEqual(x, y, []types.Type{t.Ok, t.Err}, site)
	}
	return b.constant(boolean, "true", site) // E25: () == ()
}

// allEqual compares the n fields or elements of x and y in order and stops
// at the first unequal pair.
func (b *builder) allEqual(x, y *ir.Value, n int, part func(int) types.Type, site source.Span) *ir.Value {
	if n == 0 {
		return b.constant(boolean, "true", site)
	}
	join := b.block(boolean)
	for i := 0; i < n; i++ {
		px := b.emit(ir.Op{Kind: ir.Field, Args: []*ir.Value{x}, Fields: []int{i}}, part(i), site)
		py := b.emit(ir.Op{Kind: ir.Field, Args: []*ir.Value{y}, Fields: []int{i}}, part(i), site)
		eq := b.equal(px, py, site)
		if i == n-1 {
			b.end(&ir.Jump{To: join, Args: []*ir.Value{eq}})
			break
		}
		next := b.block()
		b.end(&ir.Branch{Cond: eq, Then: next, Else: join, ElseArgs: []*ir.Value{eq}})
		b.current = next
	}
	b.current = join
	return join.Params[0]
}

// variantsEqual compares the tags of x and y, then the payload of the
// active variant; payloads[i] is nil for a variant without one.
func (b *builder) variantsEqual(x, y *ir.Value, payloads []types.Type, site source.Span) *ir.Value {
	tx := b.emit(ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{x}}, size, site)
	ty := b.emit(ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{y}}, size, site)
	same := b.emit(ir.Op{Kind: ir.Eq, Args: []*ir.Value{tx, ty}}, boolean, site)
	join, active := b.block(boolean), b.block()
	b.end(&ir.Branch{Cond: same, Then: active, Else: join, ElseArgs: []*ir.Value{same}})
	b.current = active
	sw := &ir.Switch{Value: tx}
	var cases []*ir.Block
	for i, p := range payloads {
		if p == nil {
			continue
		}
		sw.Values = append(sw.Values, uint64(i))
		c := b.block()
		sw.Cases = append(sw.Cases, c)
		cases = append(cases, c)
	}
	if len(cases) < len(payloads) {
		sw.Default = b.block()
	}
	b.end(sw)
	if sw.Default != nil {
		b.current = sw.Default
		b.end(&ir.Jump{To: join, Args: []*ir.Value{b.constant(boolean, "true", site)}})
	}
	for i, c := range cases {
		b.current = c
		variant := int(sw.Values[i])
		px := b.emit(ir.Op{Kind: ir.VariantPayload, Args: []*ir.Value{x}, Variant: variant}, payloads[variant], site)
		py := b.emit(ir.Op{Kind: ir.VariantPayload, Args: []*ir.Value{y}, Variant: variant}, payloads[variant], site)
		b.end(&ir.Jump{To: join, Args: []*ir.Value{b.equal(px, py, site)}})
	}
	b.current = join
	return join.Params[0]
}
