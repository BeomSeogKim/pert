package lower

import (
	"pert/internal/ir"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// The chapter 09 rows that stage 0 lowers.
var loweredIntrinsics = map[string]bool{
	"convert": true, "checked_int": true, "low_bits": true, "checked_enum": true,
	"to_float": true, "trunc_int": true,
	"wrapping_add": true, "wrapping_sub": true, "wrapping_mul": true,
	"saturating_add": true, "saturating_sub": true, "saturating_mul": true,
	"checked_add": true, "checked_sub": true, "checked_mul": true,
	"wrapping_neg": true, "saturating_neg": true, "checked_neg": true,
	"checked_div": true, "checked_rem": true, "rotate_left": true, "rotate_right": true,
	"swap_bytes": true, "count_ones": true, "leading_zeros": true, "trailing_zeros": true,
	"len": true, "checked_slice": true, "equal_elements": true, "fill": true, "copy": true,
	"validate_utf8": true, "equal_text": true,
	"assert": true, "assert_eq": true, "unreachable": true,
	"load_le": true, "load_be": true, "store_le": true, "store_be": true,
	"raw_read_bytes": true, "raw_data": true, "raw_store": true,
	"alloc_bytes": true, "copy_bytes": true, "drop": true,
	"atomic_u32": true, "atomic_load": true, "atomic_store": true, "atomic_fetch_add": true,
}

// atomicOperation reports the H14 operations that take a cell by address.
func atomicOperation(name string) bool {
	return name == "atomic_load" || name == "atomic_store" || name == "atomic_fetch_add"
}

// H14, H16, K17: an atomic operation's cell is the address of its place,
// or of a frame slot holding a temporary cell; the ordering is the H15
// constant check established for this target.
func (b *builder) atomic(name string, args []*syntax.Arg, t types.Type, site source.Span) *ir.Value {
	var cell *ir.Value
	if b.cellPlace(args[0].X) || conditionalArms(args[0].X) != nil {
		cell = b.addrOf(args[0].X, args[0].Sp) // K17, O36 (T145)
	} else if v := b.expr(args[0].X); b.live() {
		slot := b.slot("", v, args[0].Sp)
		cell = b.emit(ir.Op{Kind: ir.SlotAddr, Slot: slot}, &types.RawPtr{Elem: v.Type}, args[0].Sp)
	}
	if !b.live() {
		return nil
	}
	vals := append([]*ir.Value{cell}, b.arguments(args[1:len(args)-1], false, nil)...)
	if !b.live() {
		return nil
	}
	order := b.program.AtomicOrder(args[len(args)-1].X, b.target)
	if order == "" {
		b.unsupported(site, "atomic ordering without a checked value") // guard: check reports THREAD.0007
		return nil
	}
	return b.emit(ir.Op{Kind: ir.Intrinsic, Callee: name, Lit: order, Args: vals}, t, site)
}

// cellPlace reports a cell argument that names storage: a binding with a
// slot, or a field or element of one, also an element of a view.
func (b *builder) cellPlace(e syntax.Expr) bool {
	switch x := e.(type) {
	case *syntax.ParenExpr:
		return b.cellPlace(x.X)
	case *syntax.SelectExpr:
		return b.cellPlace(x.X)
	case *syntax.IndexExpr:
		switch b.info.Types[x.X].(type) {
		case *types.Slice, *types.View:
			return x.Index != nil
		case *types.Array:
			return x.Index != nil && b.cellPlace(x.X)
		}
	}
	return b.storagePlace(e)
}

// O10, O18: the whole-array place a[..] lends the array's storage as a
// view.
func wholeArrayPlace(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return wholeArrayPlace(e.X)
	case *syntax.IndexExpr:
		return e.Index == nil
	}
	return false
}

func viewElem(t types.Type) types.Type {
	if v, ok := t.(*types.View); ok {
		t = v.Seq
	}
	switch t := t.(type) {
	case *types.Slice:
		return t.Elem
	case *types.Array:
		return t.Elem
	}
	return nil
}

// K8, E25–E27: compare lengths, then compare the elements structurally in
// index order. Unit elements are always equal, so only the lengths decide.
func (b *builder) equalElements(vals []*ir.Value, site source.Span) *ir.Value {
	elem := viewElem(vals[0].Type)
	if elem == nil {
		// Guard: check requires two sequences (K8,
		// TestLoweringIntrinsicGuardsUnreachable).
		b.unsupported(site, "equal_elements on %s", vals[0].Type)
		return nil
	}
	if scalarComparison(elem) {
		return b.emit(ir.Op{Kind: ir.Intrinsic, Callee: "equal_elements", Args: vals}, boolean, site)
	}
	length := b.emit(ir.Op{Kind: ir.ViewLen, Args: vals[:1]}, size, site)
	other := b.emit(ir.Op{Kind: ir.ViewLen, Args: vals[1:]}, size, site)
	same := b.emit(ir.Op{Kind: ir.Eq, Args: []*ir.Value{length, other}}, boolean, site)
	if elem == unit {
		return same
	}

	head, compare, next, done := b.block(size), b.block(), b.block(), b.block(boolean)
	zero := b.constant(size, "0", site)
	b.end(&ir.Branch{Cond: same, Then: head, ThenArgs: []*ir.Value{zero}, Else: done, ElseArgs: []*ir.Value{same}})

	b.current = head
	index := head.Params[0]
	inBounds := b.emit(ir.Op{Kind: ir.Lt, Args: []*ir.Value{index, length}}, boolean, site)
	exhausted := b.constant(boolean, "true", site)
	b.end(&ir.Branch{Cond: inBounds, Then: compare, Else: done, ElseArgs: []*ir.Value{exhausted}})

	b.current = compare
	x := b.emit(ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{vals[0], index}}, elem, site)
	y := b.emit(ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{vals[1], index}}, elem, site)
	equal := b.equal(x, y, site)
	b.end(&ir.Branch{Cond: equal, Then: next, Else: done, ElseArgs: []*ir.Value{equal}})

	b.current = next
	one := b.constant(size, "1", site)
	advanced := b.emit(ir.Op{Kind: ir.Add, Args: []*ir.Value{index, one}}, size, site)
	b.end(&ir.Jump{To: head, Args: []*ir.Value{advanced}})

	b.current = done
	return done.Params[0]
}

// T21, K5: compare the mathematical value of x with each discriminant. A
// discriminant outside the range of x's type matches no value of x, so x
// is never truncated before the comparison.
func (b *builder) checkedEnum(x *ir.Value, enum, t types.Type, site source.Span) *ir.Value {
	named, _ := enum.(*types.Named)
	var decl *syntax.EnumDecl
	if named != nil {
		decl, _ = named.Obj.Decl.(*syntax.EnumDecl)
	}
	if decl == nil {
		// Guard: check requires a user @repr enum (K5,
		// TestLoweringIntrinsicGuardsUnreachable).
		b.unsupported(site, "checked_enum to %s", enum)
		return nil
	}
	join, none := b.block(t), b.block()
	sw := &ir.Switch{Value: x, Default: none}
	b.end(sw)
	for i, v := range decl.Variants {
		// T21, I19: DeclTypes evaluated every discriminant.
		n := b.info.Discriminants[v]
		if n == nil {
			// Guard: a discriminant that failed evaluation is a check error.
			b.unsupported(site, "checked_enum to %s without evaluated discriminants", enum)
			return nil
		}
		if !lit.IntFits(n, false, x.Type.String(), 64) {
			continue
		}
		some := b.block()
		sw.Values = append(sw.Values, n.Uint64())
		sw.Cases = append(sw.Cases, some)
		b.current = some
		variant := b.emit(ir.Op{Kind: ir.MakeVariant, Variant: i}, enum, site)
		option := b.emit(ir.Op{Kind: ir.MakeVariant, Variant: 1, Args: []*ir.Value{variant}}, t, site)
		b.end(&ir.Jump{To: join, Args: []*ir.Value{option}})
	}
	b.current = none
	empty := b.emit(ir.Op{Kind: ir.MakeVariant, Variant: 0}, t, site)
	b.end(&ir.Jump{To: join, Args: []*ir.Value{empty}})
	b.current = join
	return join.Params[0]
}
