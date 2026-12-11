package check

import (
	"fmt"
	"strings"

	"pert/internal/syntax"
	"pert/internal/types"
)

// intrinsicArity gives the explicit type-argument count (B4) and the
// argument count of each chapter 09 row supported in stage 0.
func intrinsicArity(name string) (typeArgs, count int, ok bool) {
	switch name {
	case "convert", "checked_int", "low_bits", "checked_enum", "to_float", "trunc_int":
		return 1, 1, true
	case "load_be", "load_le":
		return 1, 2, true
	case "store_be", "store_le":
		return 1, 3, true
	case "checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem",
		"wrapping_add", "wrapping_sub", "wrapping_mul",
		"saturating_add", "saturating_sub", "saturating_mul",
		"rotate_left", "rotate_right", "equal_elements", "fill",
		"assert_eq", "raw_read_bytes", "raw_store", "equal_text", "copy_bytes":
		return 0, 2, true
	case "checked_slice", "alloc_bytes":
		return 0, 3, true
	case "wrapping_neg", "saturating_neg", "checked_neg", "swap_bytes",
		"count_ones", "leading_zeros", "trailing_zeros", "copy",
		"len", "assert", "raw_data", "validate_utf8", "drop":
		return 0, 1, true
	case "unreachable":
		return 0, 0, true
	case "atomic_u32": // H14
		return 0, 1, true
	case "atomic_load":
		return 0, 2, true
	case "atomic_store", "atomic_fetch_add":
		return 0, 3, true
	}
	return 0, 0, false
}

// optionResult reports the E17 and E19 rows that return Option<I>.
func optionResult(name string) bool { return strings.HasPrefix(name, "checked_") }

// integerContext is the operand type that the result context fixes for an
// arithmetic row (K3): I for a result I, and I for a result Option<I>.
func integerContext(name string, want types.Type) types.Type {
	if optionResult(name) {
		if o, ok := want.(*types.Option); ok && types.IsInteger(o.Elem) {
			return o.Elem
		}
		return nil
	}
	if types.IsInteger(want) {
		return want
	}
	return nil
}

// T21, K5: checked_enum targets a fieldless enum with an unsigned @repr.
func reprEnum(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok || n.Obj.Kind != types.EnumType {
		return false
	}
	d, ok := n.Obj.Decl.(*syntax.EnumDecl)
	if !ok {
		return false
	}
	repr := attr(d.Attrs, "repr")
	if repr == nil || unsignedRepr(repr) == "" {
		return false
	}
	for _, v := range d.Variants {
		if len(v.Payload) != 0 {
			return false
		}
	}
	return true
}

// intWidth is the width in bits of an integer type on the checked target (T1).
func (c *bodyChecker) intWidth(t types.Type) int {
	switch t {
	case types.Typ[types.I8], types.Typ[types.U8]:
		return 8
	case types.Typ[types.I16], types.Typ[types.U16]:
		return 16
	case types.Typ[types.I32], types.Typ[types.U32]:
		return 32
	case types.Typ[types.I64], types.Typ[types.U64]:
		return 64
	}
	return c.ptrBits
}

// O10, O18, O35: a write argument names a place. The whole-array place
// a[..] lends the array as a slice; a view value lends no writable storage,
// so only that place form turns a view type into its sequence. Mutability
// itself is checked by the ownership pass.
func (c *bodyChecker) writeArg(a *syntax.Arg, want types.Type) types.Type {
	got := c.expr(a.X, want)
	if got == invalid || got == bodyNever {
		return got
	}
	if v, ok := got.(*types.View); ok && wholeArrayPlace(a.X) {
		got = v.Seq
	}
	c.atomicBypass(got, a.Sp, "a writable loan") // K17
	if want == nil || bodyCompatible(want, got) {
		return got
	}
	code := "TYPE.0001"
	if _, slice := want.(*types.Slice); slice {
		if _, array := got.(*types.Array); array {
			code = "TYPE.0009"
		}
	}
	c.report(code, a.Sp, fmt.Sprintf("expected %s, found %s", want, got))
	return invalid
}

func wholeArrayPlace(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return wholeArrayPlace(e.X)
	case *syntax.IndexExpr:
		return e.Index == nil
	}
	return false
}

// O2: copy duplicates every component of every variant. Owners (Buffer),
// capabilities and other built-in nominal structs, exclusive loans and
// Result values, which carry a pending obligation (E4), are excluded.
func duplicable(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Basic:
		return t.Kind >= types.I8 && t.Kind <= types.Unit
	case *types.View, *types.RawPtr, *types.Func:
		return true
	case *types.Array:
		return duplicable(t.Elem, active)
	case *types.Option:
		return duplicable(t.Elem, active)
	case *types.Named:
		if t.Obj.Decl == nil && t.Obj.Kind == types.StructType {
			return false
		}
		if active[t.Obj] {
			return true // a recursive occurrence adds no new component
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if !duplicable(f.Type, active) {
				return false
			}
		}
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				if !duplicable(p, active) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// typedIntrinsicMode is the chapter 09 mode of argument i of a call with
// explicit type arguments; Bodies records no callee type for these (K3).
func typedIntrinsicMode(name string, i int) syntax.Mode {
	if i == 0 {
		switch name {
		case "load_be", "load_le":
			return syntax.Read
		case "store_be", "store_le":
			return syntax.Write
		}
	}
	return syntax.NoMode
}
