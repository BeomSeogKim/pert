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
	float   float64 // T3: exactly representable in typ when typ is a float
	boolean bool
	variant *VariantObj
}

type lengthFailure struct {
	code string
	expr syntax.Expr
	// outside marks a form that T29 excludes from every constant
	// expression, as against a T29 form the stage-0 evaluator lacks.
	outside bool
	// gap marks a form that T29 permits, or whose status is open, and
	// that the stage-0 evaluator lacks (V4: unsupported, UnsupportedCode).
	gap bool
}

// gapMessage is the TOOL.0015 text at a form that stage 0 cannot evaluate.
const gapMessage = "constant evaluation of this form not supported in stage 0"

// evaluatorGap is the failure at a form that stage 0 cannot evaluate.
func evaluatorGap(e syntax.Expr) *lengthFailure {
	return &lengthFailure{code: UnsupportedCode, expr: e, gap: true}
}

// declConst evaluates a constant that a declaration requires: an array
// length in a type or an enum discriminant (T9, T21, T29, I19). A
// declaration is typed once for every target, so a layout query or a pinned
// target constant, whose value is per target, fails with UnsupportedCode;
// every v0 target has a 64-bit usize (G1).
func (c *typeChecker) declConst(e syntax.Expr, want types.Type) (lengthValue, *lengthFailure) {
	b := &bodyChecker{typeChecker: c, ptrBits: 64, decl: true}
	return b.evalLength(e, want, make(map[*Const]bool))
}

// T9, T29, I19: type checking a repeat initializer requires the value of
// its length. Only evaluate the selected paths of constant expressions.
func (c *bodyChecker) repeatLength(e syntax.Expr) (uint64, bool) {
	value, fail := c.evalLength(e, bodySize, make(map[*Const]bool))
	c.reportConstForms(e, "array length uses a form outside constant expressions")
	if fail == nil && value.typ == bodySize {
		return value.number.Uint64(), true
	}
	if fail == nil {
		fail = &lengthFailure{code: "CONST.0002", expr: e}
	}
	if fail.code == "CONST.0001" || !reportedHere(fail, e) {
		return 0, false // constValue reports each constant on the cycle
	}
	message := "cannot evaluate required array length as a constant usize"
	if fail.gap {
		message = gapMessage
	}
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
	c.reportConstForms(e, "constant "+k.Name()+" uses a form outside constant expressions")
	if fail != nil {
		var message string
		switch {
		case fail.code == "CONST.0001":
			message = "constant " + k.Name() + " depends cyclically on itself"
		case ownConstFailure(fail, e):
			message = "evaluation of constant " + k.Name() + " is invalid"
		case fail.gap && within(fail.expr, e):
			// V4: a permitted form the stage-0 evaluator lacks.
			message = gapMessage
		default:
			// A form the stage-0 evaluator lacks leaves the value unknown.
			return
		}
		// A cycle is reported at each constant on it, and an invalid
		// operation at the operation (T29) by the constant it belongs to.
		sp := bodySpan(fail.expr)
		if fail.code == "CONST.0001" {
			sp = bodySpan(e)
		}
		c.report(fail.code, sp, message)
		return
	}
	if !types.Identical(v.typ, k.Type) || isFloat(v.typ) {
		return // lowering evaluates a float constant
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

// T2, T3: a float literal is rounded once to its suffix's type or the
// required one. Float arithmetic is left to the stage-0 evaluator's gaps.
func (c *bodyChecker) lengthFloat(e *syntax.Lit, want types.Type, negative bool) (lengthValue, *lengthFailure) {
	_, suffix, _ := lit.Float(e.Text, negative, "f64")
	if suffix != "" {
		want = types.ByName[suffix]
	}
	if !isFloat(want) {
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
	}
	v, _, finite := lit.Float(e.Text, negative, want.String())
	if !finite {
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e} // TYPE.0003 at typing
	}
	return lengthValue{typ: want, float: v}, nil
}

func (c *bodyChecker) lengthRange(e syntax.Expr, n *big.Int, t types.Type, negative bool) (lengthValue, *lengthFailure) {
	if !types.IsInteger(t) {
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
	}
	if !lit.IntFits(n, negative, t.String(), c.ptrBits) {
		return lengthValue{}, &lengthFailure{code: "CONST.0003", expr: e}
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
		case "char":
			return lengthValue{typ: types.Typ[types.Char], number: big.NewInt(int64(lit.Char(e.Text)))}, nil
		case "float":
			return c.lengthFloat(e, want, false)
		}
	case *syntax.UnitExpr:
		return lengthValue{typ: bodyUnit}, nil
	case *syntax.ParenExpr:
		return c.evalLength(e.X, want, active)
	case *syntax.PathExpr:
		if c.outsideForm(e) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
		}
		switch o := c.use(e.Path).(type) {
		case *Const:
			// I19: a constant whose type is still being computed names
			// itself through its type.
			if active[o] || c.visiting[o] {
				return lengthValue{}, &lengthFailure{code: "CONST.0001", expr: e}
			}
			active[o] = true
			v, failure := c.evalLength(o.Decl.Value, c.constType(o), active)
			delete(active, o)
			return v, failure
		case *VariantObj:
			if !genericVariant(o) && variantArity(o) == 0 {
				return lengthValue{typ: &types.Named{Obj: o.Enum}, variant: o}, nil
			}
		case *TargetConst:
			// I19, G27: only a declared target pins the constant's value.
			if c.decl {
				return lengthValue{}, &lengthFailure{code: UnsupportedCode, expr: e}
			}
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
			if l, ok := e.X.(*syntax.Lit); ok && l.Kind == "float" {
				return c.lengthFloat(l, want, true)
			}
		}
		if e.Op == "-" || e.Op == "~" {
			// E16, E21: signed negation traps out of range; ~ inverts the
			// bits of the type's width.
			v, fail := c.evalLength(e.X, want, active)
			if fail != nil {
				return v, fail
			}
			if e.Op == "-" && isFloat(v.typ) {
				v.float = -v.float // E23
				return v, nil
			}
			if v.number != nil && types.IsInteger(v.typ) && (e.Op == "~" || types.IsSigned(v.typ)) {
				n := new(big.Int).Neg(v.number)
				if e.Op == "~" {
					n.Sub(n, big.NewInt(1))
					if !types.IsSigned(v.typ) {
						n.Add(n, new(big.Int).Lsh(big.NewInt(1), uint(c.intWidth(v.typ))))
					}
				}
				return c.lengthRange(e, n, v.typ, false)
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
		if c.decl {
			return lengthValue{}, &lengthFailure{code: UnsupportedCode, expr: e}
		}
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
		if c.outsideForm(e) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
		}
		if _, ok := c.info.Uses[e.Head].(*Builtin); ok && e.Head.Name != "convert" {
			return lengthValue{}, evaluatorGap(e)
		}
	case *syntax.CallExpr:
		if c.outsideForm(e) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
		}
		if _, builtin := c.info.Uses[lengthCallee(e)].(*Builtin); builtin {
			return lengthValue{}, evaluatorGap(e)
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
	return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
}

// T29, I19: a call of a function and a read of a local or parameter are
// outside every constant expression. Forms T29 permits and the stage-0
// evaluator lacks are not, nor are forms whose status T29 leaves open.
func (c *typeChecker) outsideForm(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.CallExpr:
		switch o := c.info.Uses[lengthCallee(e)].(type) {
		case *Func:
			return true
		case *Builtin:
			return o.Kind == BuiltinFunc && !constantBuiltin(o.Ident)
		}
	case *syntax.TypedCallExpr:
		if o, ok := c.info.Uses[e.Head].(*Builtin); ok {
			return o.Kind == BuiltinFunc && !constantBuiltin(o.Ident)
		}
	case *syntax.PathExpr:
		switch c.info.Uses[e.Path.Segs[len(e.Path.Segs)-1]].(type) {
		case *Local, *Param:
			return true
		}
	}
	return false
}

// constantBuiltin reports the intrinsics that may appear in a constant
// expression: the built-in scalar operations of T29 (chapter 09's
// conversion and integer rows), and len and copy, whose status T29 leaves
// open (R09 note 7). Every other intrinsic needs a place, a grant or an
// effect, or never returns, and is outside every constant expression.
func constantBuiltin(name string) bool {
	switch name {
	case "convert", "checked_int", "low_bits", "to_float", "trunc_int", "checked_enum",
		"wrapping_add", "wrapping_sub", "wrapping_mul", "wrapping_neg",
		"saturating_add", "saturating_sub", "saturating_mul", "saturating_neg",
		"checked_add", "checked_sub", "checked_mul", "checked_neg", "checked_div", "checked_rem",
		"rotate_left", "rotate_right", "swap_bytes", "count_ones", "leading_zeros", "trailing_zeros",
		"len", "copy":
		return true
	}
	return false
}

// T34: report CONST.0002 at each form of e outside constant expressions,
// in every operand and arm, also one that I2 skips. An outside form is
// not searched further, and a named constant is checked at its own
// declaration.
func (c *typeChecker) reportConstForms(e syntax.Expr, message string) {
	walkConstExpr(e, func(e syntax.Expr) bool {
		if c.outsideForm(e) {
			c.report("CONST.0002", bodySpan(e), message)
			return false
		}
		return true
	})
}

// walkConstExpr visits e and every operand and arm in it, also one that
// I2 skips, in source order; it does not descend below a node for which
// visit returns false.
func walkConstExpr(e syntax.Expr, visit func(syntax.Expr) bool) {
	var walk func(e syntax.Expr)
	walk = func(e syntax.Expr) {
		if e == nil || !visit(e) {
			return
		}
		switch e := e.(type) {
		case *syntax.ParenExpr:
			walk(e.X)
		case *syntax.UnaryExpr:
			walk(e.X)
		case *syntax.BinaryExpr:
			walk(e.X)
			walk(e.Y)
		case *syntax.CallExpr:
			walk(e.Fun)
			for _, a := range e.Args {
				walk(a.X)
			}
			for _, f := range e.Fields {
				walk(f.Value)
			}
		case *syntax.TypedCallExpr:
			for _, a := range e.Args {
				walk(a.X)
			}
		case *syntax.IndexExpr:
			walk(e.X)
			walk(e.Index)
		case *syntax.SelectExpr:
			walk(e.X)
		case *syntax.TryExpr:
			walk(e.X)
		case *syntax.ArrayExpr:
			for _, x := range e.Elems {
				walk(x)
			}
			walk(e.Repeat)
		case *syntax.MoveExpr:
			walk(e.Place)
		case *syntax.IfExpr:
			walk(e.Cond)
			walk(e.Then)
			walk(e.Else)
		case *syntax.MatchExpr:
			walk(e.Subject)
			for _, arm := range e.Arms {
				walk(arm.Value)
			}
		case *syntax.ArmReturn:
			walk(e.Value)
		}
	}
	walk(e)
}

// layoutDependent reports whether e contains a layout query, directly or
// through a constant it names: G10 makes such an expression depend on the
// target, so the target-neutral Bodies does not establish its value.
func (c *typeChecker) layoutDependent(e syntax.Expr, seen map[*Const]bool) bool {
	found := false
	walkConstExpr(e, func(x syntax.Expr) bool {
		switch x := x.(type) {
		case *syntax.LayoutExpr:
			found = true
		case *syntax.PathExpr:
			if k, ok := c.info.Uses[x.Path.Segs[len(x.Path.Segs)-1]].(*Const); ok && !seen[k] {
				seen[k] = true
				found = found || c.layoutDependent(k.Decl.Value, seen)
			}
		}
		return !found
	})
	return found
}

// ownConstFailure reports whether an invalid evaluation (CONST.0003) is
// at an operation inside e. Q32, D6: one inside a constant that e names is
// reported once, by that constant, and its dependents stay silent.
func ownConstFailure(fail *lengthFailure, e syntax.Expr) bool {
	return fail.code == "CONST.0003" && within(fail.expr, e)
}

// within reports whether x lies inside e.
func within(x, e syntax.Expr) bool {
	sp, own := bodySpan(x), bodySpan(e)
	return sp.File == own.File && sp.Start >= own.Start && sp.End <= own.End
}

// reportedHere reports whether the evaluation of the required constant e
// reports its failure: a form outside constant expressions is reported by
// reportConstForms at e or at the constant it belongs to (T34), and an
// invalid evaluation by ownConstFailure's rule.
func reportedHere(fail *lengthFailure, e syntax.Expr) bool {
	switch {
	case fail.outside:
		return false
	case fail.code == "CONST.0003":
		return ownConstFailure(fail, e)
	case fail.code == "CONST.0001":
		// D6: a cycle among constants is reported at each of them; e
		// reports only a cycle closed inside it, through a type.
		return within(fail.expr, e)
	case fail.gap:
		// A gap inside a constant that e names is that constant's.
		return within(fail.expr, e)
	}
	return true
}

// I2, T29, I19: the value of a Boolean fixed by a literal or by successful
// constant evaluation, which decides the operands that are evaluated.
func (c *bodyChecker) constantBool(e syntax.Expr) (value, known bool) {
	if value, known := knownBool(c.info, e); known {
		return value, true
	}
	if c.info.Types[e] != bodyBool || c.layoutDependent(e, make(map[*Const]bool)) {
		return false, false // G10: a target-dependent value is the target's
	}
	v, fail := c.evalLength(e, bodyBool, make(map[*Const]bool))
	return v.boolean, fail == nil && v.typ == bodyBool
}

// noteConstantBool records a Boolean that constant evaluation, not a
// literal, establishes, for the walkers' selection (G30).
func (c *bodyChecker) noteConstantBool(e syntax.Expr) {
	if _, literal := ownershipBool(e); literal || c.info.ConstantBools == nil {
		return
	}
	if value, known := c.constantBool(e); known {
		c.info.ConstantBools[ungroupOwnership(e)] = value
	}
}

func lengthCallee(e *syntax.CallExpr) *syntax.Ident {
	if path := bodyPath(e.Fun); path != nil {
		return path.Segs[len(path.Segs)-1]
	}
	return nil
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
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
		if !types.IsInteger(want) {
			want = c.lengthHint(e)
		}
	case "==", "!=", "<", "<=", ">", ">=":
		want = c.lengthHint(e.X)
		if want == nil {
			want = c.lengthHint(e.Y)
		}
	default:
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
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
		return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
	}
	var result bool
	switch e.Op {
	case "+", "-", "*":
		if isFloat(x.typ) {
			return lengthValue{}, evaluatorGap(e) // E23
		}
		if x.number == nil || y.number == nil {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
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
	case "/", "%", "&", "|", "^", "<<", ">>":
		if isFloat(x.typ) && e.Op == "/" {
			return lengthValue{}, evaluatorGap(e) // E23
		}
		if x.number == nil || y.number == nil || !types.IsInteger(x.typ) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
		}
		return c.lengthBits(e, x, y)
	case "&&", "||":
		if x.typ != bodyBool {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
		}
		result = y.boolean
	case "==", "!=":
		equal := x.boolean == y.boolean
		if isFloat(x.typ) {
			equal = x.float == y.float // E24
		} else if x.number != nil {
			equal = x.number.Cmp(y.number) == 0
		} else if x.variant != nil {
			equal = x.variant.Variant == y.variant.Variant
		}
		result = equal == (e.Op == "==")
	case "<", "<=", ">", ">=":
		if isFloat(x.typ) {
			// E24: unordered on NaN; the zeros compare equal.
			result = e.Op == "<" && x.float < y.float || e.Op == "<=" && x.float <= y.float ||
				e.Op == ">" && x.float > y.float || e.Op == ">=" && x.float >= y.float
			break
		}
		if x.number == nil || y.number == nil {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e}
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
		case "char":
			return v.typ == types.Typ[types.Char] && v.number.Int64() == int64(lit.Char(p.Lit.Text))
		}
	case *syntax.UnitPat:
		return v.typ == bodyUnit
	case *syntax.VariantPat:
		if o, ok := c.use(p.Head).(*VariantObj); ok && v.variant != nil {
			return o.Variant == v.variant.Variant
		}
	}
	return false
}

// lengthBits evaluates the division and bit operators on two integers of
// one type: E18 truncates toward zero and traps on a zero divisor, E20
// takes a count in [0, width) and E21 operates on the type's width.
func (c *bodyChecker) lengthBits(e *syntax.BinaryExpr, x, y lengthValue) (lengthValue, *lengthFailure) {
	n, width := new(big.Int), c.intWidth(x.typ)
	switch e.Op {
	case "/", "%":
		if y.number.Sign() == 0 {
			return lengthValue{}, &lengthFailure{code: "CONST.0003", expr: e}
		}
		if e.Op == "/" {
			n.Quo(x.number, y.number)
		} else {
			n.Rem(x.number, y.number)
		}
	case "&":
		n.And(x.number, y.number)
	case "|":
		n.Or(x.number, y.number)
	case "^":
		n.Xor(x.number, y.number)
	case "<<", ">>":
		if y.number.Sign() < 0 || y.number.Cmp(big.NewInt(int64(width))) >= 0 {
			return lengthValue{}, &lengthFailure{code: "CONST.0003", expr: e}
		}
		count := uint(y.number.Uint64())
		if e.Op == ">>" {
			n.Rsh(x.number, count)
			break
		}
		// E20: << discards the high bits; the rest is read back in the
		// type's two's-complement range.
		modulus := new(big.Int).Lsh(big.NewInt(1), uint(width))
		n.Lsh(x.number, count).Mod(n, modulus)
		if types.IsSigned(x.typ) && n.Bit(width-1) == 1 {
			n.Sub(n, modulus)
		}
	}
	return c.lengthRange(e, n, x.typ, false)
}
