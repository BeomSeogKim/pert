package check

import (
	"maps"
	"math"
	"math/big"
	"slices"

	"pert/internal/syntax"
	"pert/internal/types"
)

// builtinVariant is the prelude's bare variant name (T22, K26).
func (c *bodyChecker) builtinVariant(name string) *VariantObj {
	if c.mod == nil || c.mod.Scope == nil {
		return nil
	}
	v, _ := c.mod.Scope.Parent.Lookup(name).(*VariantObj)
	return v
}

// option is the constant Some(x) of Option<t>, or None when x is nil
// (T22, E17, E19, T6, T7, K5).
func (c *bodyChecker) option(t types.Type, x *lengthValue) (lengthValue, bool) {
	name := "None"
	if x != nil {
		name = "Some"
	}
	v := c.builtinVariant(name)
	if v == nil {
		return lengthValue{}, false
	}
	value := lengthValue{typ: &types.Option{Elem: t}, variant: v}
	if x != nil {
		value.payload = []lengthValue{*x}
	}
	return value, true
}

// variantValue evaluates a variant constructor with payloads, a named
// aggregate constructor of T29: Some, Ok and Err of the built-in generic
// types, whose type is the required one, and a declared enum's variant.
func (c *bodyChecker) variantValue(e *syntax.CallExpr, o *VariantObj, want types.Type, active map[*Const]bool) (lengthValue, *lengthFailure) {
	t := want
	if t == nil || !c.variantOf(o, t) {
		t = c.lengthHint(e)
	}
	if t == nil || !c.variantOf(o, t) || len(e.Fields) != 0 || len(e.Args) != variantArity(o) {
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
	}
	payloads := make([]types.Type, len(e.Args))
	switch t := t.(type) {
	case *types.Option:
		payloads[0] = t.Elem
	case *types.Result:
		payloads[0] = t.Ok
		if o.Name() == "Err" {
			payloads[0] = t.Err
		}
	default:
		copy(payloads, o.Variant.Payloads)
	}
	v := lengthValue{typ: t, variant: o}
	for i, a := range e.Args {
		p, fail := c.evalLength(a.X, payloads[i], active)
		if fail != nil {
			return p, fail
		}
		if !bodyCompatible(payloads[i], p.typ) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: a.X}
		}
		v.payload = append(v.payload, p)
	}
	return v, nil
}

// variantOf reports a variant of the enum type t.
func (c *bodyChecker) variantOf(o *VariantObj, t types.Type) bool {
	switch t := t.(type) {
	case *types.Option:
		return genericVariant(o) && o.Enum.Name == "Option"
	case *types.Result:
		return genericVariant(o) && o.Enum.Name == "Result"
	case *types.Named:
		return t.Obj == o.Enum
	}
	return false
}

// T3, E23: IEEE arithmetic in the operand type with round to nearest
// even; every operation is rounded on its own and never traps. An f32
// value is held exactly in a float64.
func floatArithmetic(op string, t types.Type, x, y float64) float64 {
	if t == types.Typ[types.F32] {
		a, b := float32(x), float32(y)
		var r float32
		switch op {
		case "+":
			r = float32(a + b)
		case "-":
			r = float32(a - b)
		case "*":
			r = float32(a * b)
		default:
			r = float32(a / b)
		}
		return float64(r)
	}
	var r float64
	switch op {
	case "+":
		r = float64(x + y)
	case "-":
		r = float64(x - y)
	case "*":
		r = float64(x * y)
	default:
		r = float64(x / y)
	}
	return r
}

// roundFloat rounds an exact value to the float type t (T3, T7).
func roundFloat(f *big.Float, t types.Type) float64 {
	if t == types.Typ[types.F32] {
		v, _ := f.Float32() // nearest, ties to even
		return float64(v)
	}
	v, _ := f.Float64()
	return v
}

// typedScalar evaluates the conversions of T6, T7 and K5 that return an
// Option or a float (chapter 09, Const yes). done is false for any other
// name or operand.
func (c *bodyChecker) typedScalar(e *syntax.TypedCallExpr, active map[*Const]bool) (lengthValue, bool, *lengthFailure) {
	if len(e.TArgs) != 1 || len(e.Args) != 1 {
		return lengthValue{}, false, nil
	}
	name := e.Head.Name
	switch name {
	case "checked_int", "to_float", "trunc_int", "checked_enum":
	default:
		return lengthValue{}, false, nil
	}
	target := c.typeOf(e.TArgs[0])
	x, fail := c.evalLength(e.Args[0].X, c.lengthHint(e.Args[0].X), active)
	if fail != nil {
		return x, true, fail
	}
	switch name {
	case "checked_int": // T6: Some exactly when the value is representable
		if x.number == nil || !types.IsInteger(x.typ) || !types.IsInteger(target) {
			return lengthValue{}, false, nil
		}
		lo, hi := c.intRange(target)
		if x.number.Cmp(lo) < 0 || x.number.Cmp(hi) > 0 {
			v, ok := c.option(target, nil)
			return v, ok, nil
		}
		v, ok := c.option(target, &lengthValue{typ: target, number: new(big.Int).Set(x.number)})
		return v, ok, nil
	case "to_float": // T3, T7: one rounding from the exact source value
		if !isFloat(target) {
			return lengthValue{}, false, nil
		}
		switch {
		case x.number != nil && types.IsInteger(x.typ):
			return lengthValue{typ: target, float: roundFloat(new(big.Float).SetInt(x.number), target)}, true, nil
		case isFloat(x.typ):
			f := x.float
			if target == types.Typ[types.F32] {
				f = float64(float32(f)) // NaN stays NaN; infinities stay
			}
			return lengthValue{typ: target, float: f}, true, nil
		}
	case "trunc_int": // T7: None for a non-finite or out-of-range result
		if !isFloat(x.typ) || !types.IsInteger(target) {
			return lengthValue{}, false, nil
		}
		if math.IsNaN(x.float) || math.IsInf(x.float, 0) {
			v, ok := c.option(target, nil)
			return v, ok, nil
		}
		n, _ := new(big.Float).SetFloat64(math.Trunc(x.float)).Int(nil)
		lo, hi := c.intRange(target)
		if n.Cmp(lo) < 0 || n.Cmp(hi) > 0 {
			v, ok := c.option(target, nil)
			return v, ok, nil
		}
		v, ok := c.option(target, &lengthValue{typ: target, number: n})
		return v, ok, nil
	case "checked_enum": // K5: the variant whose discriminant is the value
		if !reprEnum(target) || x.number == nil || !types.IsInteger(x.typ) {
			return lengthValue{}, false, nil
		}
		return c.checkedEnum(e, target.(*types.Named), x.number)
	}
	return lengthValue{}, false, nil
}

// T21, K5: uniqueness makes a known match sufficient. A representable
// miss needs all the discriminants, including those declared later.
func (c *bodyChecker) checkedEnum(e *syntax.TypedCallExpr, named *types.Named, number *big.Int) (lengthValue, bool, *lengthFailure) {
	decl := named.Obj.Decl.(*syntax.EnumDecl)
	backing := unsignedRepr(attr(decl.Attrs, "repr"))
	lo, hi := c.intRange(types.ByName[backing])
	if number.Cmp(lo) < 0 || number.Cmp(hi) > 0 {
		v, ok := c.option(named, nil)
		return v, ok, nil
	}
	some := func(i int) (lengthValue, bool, *lengthFailure) {
		v, ok := c.option(named, &lengthValue{typ: named, variant: &VariantObj{Enum: named.Obj, Variant: named.Obj.Variants[i]}})
		return v, ok, nil
	}
	for i, variant := range decl.Variants {
		if value := c.info.Discriminants[variant]; value != nil && value.Cmp(number) == 0 {
			return some(i)
		}
	}
	mod := c.info.Defs[decl.Name].(*TypeObj).Module
	for {
		known := len(c.info.Discriminants)
		var cycle map[constantDefinition]bool
		missing := false
		for i, variant := range decl.Variants {
			value := c.info.Discriminants[variant]
			if value == nil && c.discriminants != nil && variant.Discr != nil {
				if fail := c.resolveDiscriminant(variant, backing, mod); fail != nil {
					if cycle == nil {
						cycle = make(map[constantDefinition]bool)
					}
					maps.Copy(cycle, fail.declCycle)
				}
				value = c.info.Discriminants[variant]
			}
			if value == nil {
				missing = true
			} else if value.Cmp(number) == 0 {
				return some(i)
			}
		}
		if !missing {
			v, ok := c.option(named, nil)
			return v, ok, nil
		}
		if len(c.info.Discriminants) != known {
			// A newly known value can unblock an earlier initializer.
			continue
		}
		if len(cycle) != 0 {
			return lengthValue{}, true, &lengthFailure{code: "CONST.0001", expr: e, declCycle: cycle}
		}
		return lengthValue{}, true, &lengthFailure{code: "CONST.0002", expr: e, dependent: true}
	}
}

// checkedScalar evaluates the checked_OP rows of E17 and E19: None
// exactly when the operation overflows or the ordinary operator would
// trap.
func (c *bodyChecker) checkedScalar(name string, args []*syntax.Arg, want types.Type, active map[*Const]bool) (lengthValue, bool, *lengthFailure) {
	hint := c.lengthHint(args[0].X)
	if !types.IsInteger(hint) {
		if o, ok := want.(*types.Option); ok {
			hint = o.Elem
		}
	}
	x, fail := c.evalLength(args[0].X, hint, active)
	if fail != nil {
		return x, true, fail
	}
	if x.number == nil || !types.IsInteger(x.typ) {
		return lengthValue{}, false, nil
	}
	var exact *big.Int
	if name == "checked_neg" {
		exact = new(big.Int).Neg(x.number)
	} else {
		y, fail := c.evalLength(args[1].X, x.typ, active)
		if fail != nil {
			return y, true, fail
		}
		if y.number == nil || !types.Identical(x.typ, y.typ) {
			return lengthValue{}, false, nil
		}
		switch name {
		case "checked_add":
			exact = new(big.Int).Add(x.number, y.number)
		case "checked_sub":
			exact = new(big.Int).Sub(x.number, y.number)
		case "checked_mul":
			exact = new(big.Int).Mul(x.number, y.number)
		case "checked_div", "checked_rem":
			if y.number.Sign() == 0 {
				v, ok := c.option(x.typ, nil)
				return v, ok, nil
			}
			if name == "checked_div" {
				exact = new(big.Int).Quo(x.number, y.number)
			} else {
				exact = new(big.Int).Rem(x.number, y.number) // E18: MIN % -1 is zero
			}
		}
	}
	lo, hi := c.intRange(x.typ)
	if exact.Cmp(lo) < 0 || exact.Cmp(hi) > 0 {
		v, ok := c.option(x.typ, nil)
		return v, ok, nil
	}
	v, ok := c.option(x.typ, &lengthValue{typ: x.typ, number: exact})
	return v, ok, nil
}

// lengthEqual is the E24-E26 equality of two constant values of one type:
// floats unordered on NaN with equal zeros, and structs, arrays and
// variants with their payloads compared part by part.
func lengthEqual(x, y lengthValue) bool {
	switch {
	case isFloat(x.typ):
		return x.float == y.float
	case x.number != nil:
		return y.number != nil && x.number.Cmp(y.number) == 0
	case x.variant != nil:
		return y.variant != nil && x.variant.Variant == y.variant.Variant &&
			slices.EqualFunc(x.payload, y.payload, lengthEqual)
	case x.fields != nil:
		for name, f := range x.fields {
			if g, ok := y.fields[name]; !ok || !lengthEqual(f, g) {
				return false
			}
		}
		return true
	}
	if n, array := x.arrayLen(); array {
		if x.repeat != nil && y.repeat != nil {
			return n == 0 || lengthEqual(*x.repeat, *y.repeat)
		}
		for i := range n {
			a, _ := x.element(i)
			b, ok := y.element(i)
			if !ok || !lengthEqual(a, b) {
				return false
			}
		}
		return true
	}
	return x.boolean == y.boolean // bool and unit
}
