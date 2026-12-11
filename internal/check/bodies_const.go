package check

import (
	"math/big"

	"pert/internal/lit"
	"pert/internal/syntax"
	"pert/internal/types"
)

type lengthValue struct {
	typ     types.Type
	number  *big.Int
	boolean bool
	variant *VariantObj
}

type lengthFailure struct {
	code string
	expr syntax.Expr
}

// T9, T29, I19: type checking a repeat initializer requires the value of
// its length. Only evaluate the selected paths of constant expressions.
func (c *bodyChecker) repeatLength(e syntax.Expr) (uint64, bool) {
	value, fail := c.evalLength(e, bodySize, make(map[*Const]bool))
	if fail == nil && value.typ == bodySize {
		return value.number.Uint64(), true
	}
	if fail == nil {
		fail = &lengthFailure{"CONST.0002", e}
	}
	if fail.code == "CONST.0001" {
		return 0, false // constValue reports each constant on the cycle
	}
	message := "cannot evaluate required array length as a constant usize"
	sp := bodySpan(fail.expr)
	if sp.File != c.mod.Src {
		// Keep the diagnostic in the using module. The reference crosses
		// modules, whose diagnostics are ordered independently.
		sp = bodySpan(e)
	}
	c.report(fail.code, sp, message)
	return 0, false
}

// T29, I19: evaluate a constant's initializer with the evaluator of
// required lengths. A cycle (CONST.0001) and an invalid evaluated
// operation (CONST.0003) are errors; a form the stage-0 evaluator lacks
// leaves the value unknown, and lowering answers for it.
func (c *bodyChecker) constValue(k *Const) {
	e := k.Decl.Value
	v, fail := c.evalLength(e, k.Type, map[*Const]bool{k: true})
	if fail != nil {
		var message string
		switch fail.code {
		case "CONST.0001":
			message = "constant " + k.Name() + " depends cyclically on itself"
		case "CONST.0003":
			message = "evaluation of constant " + k.Name() + " is invalid"
		default:
			return
		}
		// A cycle is reported at each constant on it, and an invalid
		// operation at the operation (T29) by the constant it belongs to.
		sp, own := bodySpan(fail.expr), bodySpan(e)
		if fail.code == "CONST.0001" {
			sp = own
		} else if sp.File != own.File || sp.Start < own.Start || sp.End > own.End {
			return
		}
		c.report(fail.code, sp, message)
		return
	}
	if !types.Identical(v.typ, k.Type) {
		return
	}
	value := &ConstValue{Type: k.Type, Number: v.number, Bool: v.boolean, PtrBits: c.ptrBits}
	if v.variant != nil {
		value.Variant = v.variant.Variant
	}
	k.Value = value
}

func (c *bodyChecker) lengthInteger(e *syntax.Lit, want types.Type, negative bool) (lengthValue, *lengthFailure) {
	n, suffix := lit.Int(e.Text)
	if suffix != "" {
		want = types.ByName[suffix]
	}
	return c.lengthRange(e, n, want, negative)
}

func (c *bodyChecker) lengthRange(e syntax.Expr, n *big.Int, t types.Type, negative bool) (lengthValue, *lengthFailure) {
	if !types.IsInteger(t) {
		return lengthValue{}, &lengthFailure{"CONST.0002", e}
	}
	if !lit.IntFits(n, negative, t.String(), c.ptrBits) {
		return lengthValue{}, &lengthFailure{"CONST.0003", e}
	}
	if negative {
		n.Neg(n)
	}
	return lengthValue{typ: t, number: n}, nil
}

func (c *bodyChecker) evalLength(e syntax.Expr, want types.Type, active map[*Const]bool) (lengthValue, *lengthFailure) {
	switch e := e.(type) {
	case *syntax.Lit:
		switch e.Kind {
		case "int":
			return c.lengthInteger(e, want, false)
		case "bool":
			return lengthValue{typ: bodyBool, boolean: e.Text == "true"}, nil
		}
	case *syntax.ParenExpr:
		return c.evalLength(e.X, want, active)
	case *syntax.PathExpr:
		switch o := c.use(e.Path).(type) {
		case *Const:
			if active[o] {
				return lengthValue{}, &lengthFailure{"CONST.0001", e}
			}
			active[o] = true
			v, failure := c.evalLength(o.Decl.Value, o.Type, active)
			delete(active, o)
			return v, failure
		case *VariantObj:
			if !genericVariant(o) && !multiPayload(o) && variantArity(o) == 0 {
				return lengthValue{typ: &types.Named{Obj: o.Enum}, variant: o}, nil
			}
		case *TargetConst:
			// I19, G27: only a declared target pins the constant's value.
			if c.target.ID != "" {
				values := c.target.Values()
				if v := findVariant(o.Type.Obj, values[o.Index]); v != nil {
					return lengthValue{typ: o.Type, variant: &VariantObj{Enum: o.Type.Obj, Variant: v}}, nil
				}
			}
		}
	case *syntax.UnaryExpr:
		if e.Op == "-" {
			if l, ok := e.X.(*syntax.Lit); ok && l.Kind == "int" {
				return c.lengthInteger(l, want, true)
			}
		}
		if e.Op == "!" {
			v, fail := c.evalLength(e.X, bodyBool, active)
			if fail != nil {
				return v, fail
			}
			if v.typ == bodyBool {
				v.boolean = !v.boolean
				return v, nil
			}
		}
	case *syntax.BinaryExpr:
		return c.evalLengthBinary(e, want, active)
	case *syntax.LayoutExpr:
		// T29: a layout query is a constant of the target (T17).
		if t := c.typeOf(e.Type); layoutDefined(t, e, c.ptrBits) {
			n := new(big.Int).SetUint64(LayoutValue(c.info, e, c.ptrBits))
			return c.lengthRange(e, n, bodySize, false)
		}
	case *syntax.TypedCallExpr:
		if b, ok := c.info.Uses[e.Head].(*Builtin); ok && b.Name() == "convert" && len(e.TArgs) == 1 && len(e.Args) == 1 {
			target := c.lengthHint(e)
			operand, fail := c.evalLength(e.Args[0].X, c.lengthHint(e.Args[0].X), active)
			if fail != nil {
				return operand, fail
			}
			if c.conversionFits(operand.typ, target) {
				return c.lengthRange(e, operand.number, target, false)
			}
		}
	case *syntax.IfExpr:
		cond, fail := c.evalLength(e.Cond, bodyBool, active)
		if fail != nil {
			return cond, fail
		}
		if cond.typ == bodyBool {
			if cond.boolean {
				return c.evalLength(e.Then, want, active)
			}
			return c.evalLength(e.Else, want, active)
		}
	case *syntax.MatchExpr:
		subject, fail := c.evalLength(e.Subject, c.lengthHint(e.Subject), active)
		if fail != nil {
			return subject, fail
		}
		for _, arm := range e.Arms {
			for _, pat := range arm.Pats {
				if c.lengthMatch(pat, subject) {
					return c.evalLength(arm.Value, want, active)
				}
			}
		}
	}
	return lengthValue{}, &lengthFailure{"CONST.0002", e}
}

func (c *bodyChecker) lengthHint(e syntax.Expr) types.Type {
	if t := c.info.Types[e]; t != nil {
		return t
	}
	return c.hint(e)
}

func (c *bodyChecker) evalLengthBinary(e *syntax.BinaryExpr, want types.Type, active map[*Const]bool) (lengthValue, *lengthFailure) {
	switch e.Op {
	case "&&", "||":
		want = bodyBool
	case "+", "-", "*":
		if !types.IsInteger(want) {
			want = c.lengthHint(e)
		}
	case "==", "!=", "<", "<=", ">", ">=":
		want = c.lengthHint(e.X)
		if want == nil {
			want = c.lengthHint(e.Y)
		}
	default:
		return lengthValue{}, &lengthFailure{"CONST.0002", e}
	}
	x, fail := c.evalLength(e.X, want, active)
	if fail != nil {
		return x, fail
	}
	if x.typ == bodyBool && (e.Op == "&&" && !x.boolean || e.Op == "||" && x.boolean) {
		return x, nil
	}
	y, fail := c.evalLength(e.Y, x.typ, active)
	if fail != nil {
		return y, fail
	}
	if !types.Identical(x.typ, y.typ) {
		return lengthValue{}, &lengthFailure{"CONST.0002", e}
	}
	var result bool
	switch e.Op {
	case "+", "-", "*":
		if x.number == nil || y.number == nil {
			return lengthValue{}, &lengthFailure{"CONST.0002", e}
		}
		switch e.Op {
		case "+":
			x.number.Add(x.number, y.number)
		case "-":
			x.number.Sub(x.number, y.number)
		case "*":
			x.number.Mul(x.number, y.number)
		}
		return c.lengthRange(e, x.number, x.typ, false)
	case "&&", "||":
		if x.typ != bodyBool {
			return lengthValue{}, &lengthFailure{"CONST.0002", e}
		}
		result = y.boolean
	case "==", "!=":
		equal := x.boolean == y.boolean
		if x.number != nil {
			equal = x.number.Cmp(y.number) == 0
		} else if x.variant != nil {
			equal = x.variant.Variant == y.variant.Variant
		}
		result = equal == (e.Op == "==")
	case "<", "<=", ">", ">=":
		if x.number == nil || y.number == nil {
			return lengthValue{}, &lengthFailure{"CONST.0002", e}
		}
		cmp := x.number.Cmp(y.number)
		result = e.Op == "<" && cmp < 0 || e.Op == "<=" && cmp <= 0 ||
			e.Op == ">" && cmp > 0 || e.Op == ">=" && cmp >= 0
	}
	return lengthValue{typ: bodyBool, boolean: result}, nil
}

func (c *bodyChecker) lengthMatch(p syntax.Pattern, v lengthValue) bool {
	switch p := p.(type) {
	case *syntax.WildPat:
		return true
	case *syntax.LitPat:
		switch p.Lit.Kind {
		case "bool":
			return v.typ == bodyBool && v.boolean == (p.Lit.Text == "true")
		case "int":
			i, fail := c.lengthInteger(p.Lit, v.typ, p.Neg)
			return fail == nil && v.number != nil && types.Identical(v.typ, i.typ) && v.number.Cmp(i.number) == 0
		}
	case *syntax.VariantPat:
		if o, ok := c.use(p.Head).(*VariantObj); ok && v.variant != nil {
			return o.Variant == v.variant.Variant
		}
	}
	return false
}
