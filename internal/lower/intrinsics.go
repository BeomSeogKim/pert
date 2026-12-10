package lower

import (
	"pert/internal/ir"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// The chapter 09 rows that stage 0 lowers. The float rows (to_float,
// trunc_int) and the allocating rows stay outside the subset.
var loweredIntrinsics = map[string]bool{
	"convert": true, "checked_int": true, "low_bits": true, "checked_enum": true,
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
}

// O10, O18: the whole-array place a[..] is the write argument form that
// stage 0 lowers; it lends the array's slot as a view.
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
		b.unsupported(site, "checked_enum to %s", enum)
		return nil
	}
	join, none := b.block(t), b.block()
	sw := &ir.Switch{Value: x, Default: none}
	b.end(sw)
	for i, v := range decl.Variants {
		l, ok := v.Discr.(*syntax.Lit)
		if !ok {
			b.unsupported(site, "checked_enum to %s without literal discriminants", enum)
			return nil
		}
		n, _ := lit.Int(l.Text)
		if n == nil || !lit.IntFits(n, false, x.Type.String(), 64) {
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
