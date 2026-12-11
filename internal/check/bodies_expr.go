package check

import (
	"fmt"
	"slices"
	"strings"

	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (c *bodyChecker) expr(e syntax.Expr, want types.Type) types.Type {
	return c.exprInContext(e, want, false)
}

// O36, O40: a value requirement follows parentheses and each result arm.
// Projection bases and borrowed operands can still designate a place.
func (c *bodyChecker) exprInContext(e syntax.Expr, want types.Type, valueRequired bool) types.Type {
	if e == nil {
		return invalid
	}
	if c.decl && c.declConstant && c.outsideForm(e) {
		// T29, T34, D6: a forbidden discriminant form supplies no
		// operand type. The declaration reports the form itself.
		c.info.Types[e] = invalid
		return invalid
	}
	t := c.exprType(e, want, valueRequired)
	c.info.Types[e] = t
	return t
}

func (c *bodyChecker) exprType(e syntax.Expr, want types.Type, valueRequired bool) types.Type {
	switch e := e.(type) {
	case *syntax.Lit:
		return c.literal(e, want, false, e.Sp)
	case *syntax.UnitExpr:
		return bodyUnit
	case *syntax.ParenExpr:
		return c.exprInContext(e.X, want, valueRequired)
	case *syntax.PathExpr:
		return c.pathExpr(e, want)
	case *syntax.UnaryExpr:
		return c.unary(e, want)
	case *syntax.BinaryExpr:
		return c.binary(e, want)
	case *syntax.CallExpr:
		return c.call(e, want)
	case *syntax.TypedCallExpr:
		b, _ := c.info.Uses[e.Head].(*Builtin)
		if b != nil && b.Kind == BuiltinFunc {
			_, result := c.intrinsic(b.Name(), e.TArgs, e.Args, want, e.Sp)
			return result
		}
		return invalid
	case *syntax.IndexExpr:
		return c.index(e)
	case *syntax.SelectExpr:
		return c.selectExpr(e, valueRequired)
	case *syntax.ArrayExpr:
		return c.arrayExpr(e, want)
	case *syntax.IfExpr:
		cond := c.expect(e.Cond, bodyBool, "TYPE.0001")
		c.noteConstantBool(e.Cond)
		if cond == bodyBool {
			// G10, S12: the selected arm supplies the type used by enclosing expressions.
			if arm := (&armWalk{c: c}).ifValueArm(e); arm != nil {
				return c.common([]syntax.Expr{arm}, want, valueRequired)
			}
		}
		result := c.common([]syntax.Expr{e.Then, e.Else}, want, valueRequired)
		if cond == bodyNever {
			return bodyNever
		}
		return result
	case *syntax.MatchExpr:
		return c.matchExpr(e, want, valueRequired)
	case *syntax.TryExpr:
		return c.tryExpr(e, want)
	case *syntax.MoveExpr:
		return c.moveExpr(e, want)
	case *syntax.LayoutExpr:
		return c.layoutExpr(e)
	case *syntax.ArmReturn:
		c.returnValue(e.Value, e.Sp)
		return bodyNever
	case *syntax.ArmBreak, *syntax.ArmContinue:
		if c.loops == 0 {
			c.report("FLOW.0002", bodySpan(e), "control transfer requires an enclosing loop")
		}
		return bodyNever
	default:
		return c.unsupported(bodySpan(e), "expression form")
	}
}

type inferredTryOK struct{}

func (inferredTryOK) String() string { return "_" }

// E2, E3, E6: propagation unwraps Result only and forwards an unchanged E.
// O19: view provenance is checked separately on the returning edge.
func (c *bodyChecker) tryExpr(e *syntax.TryExpr, want types.Type) types.Type {
	result, returnsResult := c.result.(*types.Result)
	var operandContext types.Type
	if returnsResult {
		if want == nil {
			want = inferredTryOK{} // contextual E is known before Ok is inferred
		}
		operandContext = c.tryOperandContext(e.X, want, result.Err)
	}
	operand := c.exprInContext(e.X, operandContext, true)
	if operand == invalid || c.result == invalid {
		return invalid
	}
	if !returnsResult {
		if !c.declConstant {
			c.report("RESULT.0002", e.Sp, "propagation requires an enclosing function returning Result")
		} // else T34, Q2 (T161): CONST.0002 reports the form, the one premise
		return invalid
	}
	if operand == bodyNever {
		return bodyNever
	}
	value, ok := operand.(*types.Result)
	if !ok {
		c.report("RESULT.0002", e.Sp, "propagation requires a Result operand")
		return invalid
	}
	if !bodyCompatible(result.Err, value.Err) {
		c.report("RESULT.0003", e.Sp, fmt.Sprintf("propagation requires error type %s, found %s", result.Err, value.Err))
		return invalid
	}
	return value.Ok
}

// T2, T22, E2: use an operand's type when it is already fixed. Otherwise
// supply the missing constructor arguments without coercing either payload.
func (c *bodyChecker) tryOperandContext(e syntax.Expr, success, failure types.Type) *types.Result {
	if result, ok := c.hint(e).(*types.Result); ok {
		return result
	}
	if call, ok := ungroupOwnership(e).(*syntax.CallExpr); ok && len(call.Args) == 1 {
		if payload := c.hint(call.Args[0].X); payload != nil && payload != invalid && payload != bodyNever {
			switch resultConstructor(c.info, call) {
			case "Ok":
				success = payload
			case "Err":
				failure = payload
			}
		}
	}
	return &types.Result{Ok: success, Err: failure}
}

// T2, T3, T8, B1
func (c *bodyChecker) literal(e *syntax.Lit, want types.Type, neg bool, sp source.Span) types.Type {
	t := want
	fits := false
	switch e.Kind {
	case "bool":
		return bodyBool
	case "char":
		return types.Typ[types.Char]
	case "text":
		return &types.View{Seq: types.Typ[types.Text], Origin: types.Origin{Kind: types.StaticOrigin}}
	case "int":
		value, suffix := lit.Int(e.Text)
		if suffix != "" {
			t = types.ByName[suffix]
		}
		if types.IsInteger(t) {
			fits = lit.IntFits(value, neg, t.String(), c.ptrBits)
		} else {
			t = nil
		}
	case "float":
		for _, kind := range []types.BasicKind{types.F32, types.F64} {
			if strings.HasSuffix(e.Text, types.Typ[kind].String()) {
				t = types.Typ[kind]
			}
		}
		if isFloat(t) {
			_, _, fits = lit.Float(e.Text, neg, t.String())
		} else {
			t = nil
		}
	}
	if t == nil {
		if want != invalid {
			c.report("TYPE.0002", sp, "numeric literal has no contextual type")
		}
		return invalid
	}
	if !fits {
		c.report("TYPE.0003", sp, fmt.Sprintf("numeric literal is outside %s", t))
		return invalid
	}
	return t
}

func (c *bodyChecker) pathExpr(e *syntax.PathExpr, want types.Type) types.Type {
	switch o := c.use(e.Path).(type) {
	case *Param:
		if o.Type != nil {
			return o.Type
		}
	case *Local:
		if _, task := o.Type.(*scopedTask); task {
			c.report("THREAD.0003", e.Sp, "a task handle may only be moved directly into thread::join or drop")
			return invalid
		}
		if o.Type != nil {
			return o.Type
		}
	case *Const:
		if o.Type != nil {
			return o.Type
		}
	case *Func:
		if o.Fn == nil {
			// A36: a foreign declaration's name is a direct callee and
			// supplies no value, whatever the expected type.
			c.report("NAME.0001", e.Sp, o.Name()+" names a foreign declaration, which has no value")
			return invalid
		}
		if !c.testReference(o, e.Sp) {
			return invalid
		}
		if hasAttr(o.Fn.Attrs, "unsafe_call") {
			// A35, Y11: a Pert function value is never a C callback
			// pointer; that rejection holds whatever the value carries.
			if wantC, _ := pointerConvention(want); wantC {
				c.report("ABI.0002", e.Sp, "a Pert function value cannot be used as a C callback pointer")
				return invalid
			}
		}
		if o.Type != nil {
			return c.funcValueType(o)
		}
	case *VariantObj:
		if variantArity(o) != 0 {
			c.report("TYPE.0007", e.Sp, "variant constructor requires a payload argument")
			return invalid
		}
		_, result := c.variantTypes(o, want, nil, e.Sp)
		return result
	case *TargetConst:
		return o.Type // G8, G27
	case *Builtin:
		// Q35: a built-in operation without a value form.
		c.report("NAME.0001", e.Sp, fmt.Sprintf("%s has no value binding", e.Path.Segs[len(e.Path.Segs)-1].Name))
		return invalid
	case *TypeObj, *ModuleObj:
		// Q35: a type or a module is not a value.
		c.report("NAME.0001", e.Sp, fmt.Sprintf("%s names a type or module, not a value", e.Path.Segs[len(e.Path.Segs)-1].Name))
		return invalid
	case nil:
		if c.builtinModule(e.Path) {
			// Q35: an absent member of a built-in module.
			c.report("NAME.0001", e.Sp, "the built-in module has no such value member")
			return invalid
		}
	}
	return invalid
}

// O4, O36: move(place) has the type of its place: a local, a parameter,
// or a field or element of one. Ownership judges the move itself (O5).
// O38: a place rooted elsewhere, such as a constant or a function, or the
// whole-array borrow a[..] is SYN.0009; an unresolved root has its name
// error already (D6).
func (c *bodyChecker) moveExpr(e *syntax.MoveExpr, want types.Type) types.Type {
	if stored, resolved := c.movePlace(e.Place); !stored && resolved {
		c.report("SYN.0009", bodySpan(e.Place), "move operand is not a value stored in a local or parameter")
		return invalid
	}
	return c.exprInContext(e.Place, want, true)
}

// movePlace reports whether e designates storage rooted in a local or
// parameter, and whether its root resolved.
func (c *bodyChecker) movePlace(e syntax.Expr) (stored, resolved bool) {
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return c.movePlace(e.X)
	case *syntax.PathExpr:
		switch c.use(e.Path).(type) {
		case *Local, *Param:
			return true, true
		case nil:
			return false, false
		}
	case *syntax.IndexExpr:
		stored, resolved := c.movePlace(e.X)
		return stored && e.Index != nil, resolved
	case *syntax.SelectExpr:
		return c.movePlace(e.X)
	}
	return false, true
}

// T2: only a minus immediately before a numeric literal belongs to it.
// E16, E21, E23: otherwise unary - negates a signed integer with a check
// or a float, and ~ complements an integer at its own width.
func (c *bodyChecker) unary(e *syntax.UnaryExpr, want types.Type) types.Type {
	switch e.Op {
	case "!":
		return c.expect(e.X, bodyBool, "TYPE.0004")
	case "-":
		x, ok := e.X.(*syntax.Lit)
		if ok && (x.Kind == "int" || x.Kind == "float") {
			t := c.literal(x, want, true, e.Sp)
			c.info.Types[x] = t
			return t
		}
	case "~":
	default:
		return c.unsupported(e.Sp, "unary "+e.Op)
	}
	if !types.IsInteger(want) && !(e.Op == "-" && isFloat(want)) {
		want = nil
	}
	x := c.exprInContext(e.X, want, true)
	if x == invalid || x == bodyNever {
		return x
	}
	// E23: unary - on a float flips the sign, NaN and zeros included.
	if e.Op == "-" && (types.IsSigned(x) || isFloat(x)) || e.Op == "~" && types.IsInteger(x) {
		return x
	}
	c.report("TYPE.0004", e.Sp, fmt.Sprintf("operator %s is undefined on %s", e.Op, x))
	return invalid
}

// isFloat reports f32 or f64 (T3).
func isFloat(t types.Type) bool {
	return t == types.Typ[types.F32] || t == types.Typ[types.F64]
}

// T4, T31, E16, E23, E25–E27, S30, Q37
func (c *bodyChecker) binary(e *syntax.BinaryExpr, want types.Type) types.Type {
	switch e.Op {
	case "&&", "||":
		x := c.expect(e.X, bodyBool, "TYPE.0004")
		c.noteConstantBool(e.X)
		y := c.exprInContext(e.Y, bodyBool, true)
		if x == invalid || y == invalid {
			return invalid
		}
		if !c.require(bodyBool, y, bodySpan(e.Y), "TYPE.0001") { // S30, Q3
			return invalid
		}
		if x == bodyNever {
			return bodyNever
		}
		// I2, T24: a constant can require the never-returning right operand.
		if y == bodyNever {
			if value, known := c.constantBool(e.X); known && value == (e.Op == "&&") {
				return bodyNever
			}
		}
		return bodyBool
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
		if !types.IsInteger(want) && !isFloat(want) && want != invalid {
			want = nil
		}
	case "==", "!=", "<", "<=", ">", ">=":
		want = nil
	default:
		return c.unsupported(e.Sp, "binary "+e.Op)
	}
	x, y := c.binaryOperands(e.X, e.Y, want, e.Op != "==" && e.Op != "!=") // E27
	if x == invalid || y == invalid {
		return invalid
	}
	if x == bodyNever || y == bodyNever {
		return bodyNever
	}
	result := binaryResult(e.Op, x)
	if result == invalid {
		c.report("TYPE.0004", e.Sp, fmt.Sprintf("operator %s is undefined on %s", e.Op, x))
		return invalid
	}
	if !types.Identical(x, y) {
		c.report("TYPE.0001", bodySpan(e.Y), fmt.Sprintf("expected %s, found %s", x, y))
		return invalid
	}
	if e.Op == "==" || e.Op == "!=" {
		c.comparedResults(e.X, e.Y)
	}
	return result
}

// Q37: test operator admissibility on the established left type before
// comparing operand types. The same domain applies to compound assignment.
func binaryResult(op string, left types.Type) types.Type {
	switch op {
	case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
		if types.IsInteger(left) || isFloat(left) && strings.Contains("+-*/", op) {
			return left // E16, E20, E21, E23
		}
	case "&&", "||":
		if left == bodyBool {
			return bodyBool // S30
		}
	case "==", "!=":
		if bodyEquality(left, make(map[*types.TypeName]bool)) {
			return bodyBool // E25, E26
		}
	case "<", "<=", ">", ">=":
		if types.IsInteger(left) || isFloat(left) || left == types.Typ[types.Char] {
			return bodyBool // E25
		}
	}
	return invalid
}

// T2, T4, T31, Q37: the other operand and the enclosing context supply
// types for expressions that need one, including unsuffixed literals.
func (c *bodyChecker) binaryOperands(x, y syntax.Expr, want types.Type, valueRequired bool) (types.Type, types.Type) {
	left, right := c.hint(x), c.hint(y)
	if left == nil {
		left = want
		if left == nil {
			left = right
		}
	}
	if left == nil && c.needsLiteralContext(x) && !c.needsLiteralContext(y) {
		b := c.binaryOperand(y, right, valueRequired)
		if b != bodyNever {
			left = b
		}
		return c.binaryOperand(x, left, valueRequired), b
	}
	a := c.binaryOperand(x, left, valueRequired)
	if right == nil {
		right = left
		if a != bodyNever {
			right = a
		}
	}
	return a, c.binaryOperand(y, right, valueRequired)
}

func (c *bodyChecker) binaryOperand(e syntax.Expr, want types.Type, valueRequired bool) types.Type {
	if _, arrayContext := want.(*types.Array); arrayContext && c.hint(e) == nil && c.arrayOperandHasType(e) {
		// T31, Q37: a repeated array can determine its own type while
		// checking its length. Compare the complete operand types.
		want = nil
	}
	return c.exprInContext(e, want, valueRequired)
}

func (c *bodyChecker) arrayOperandHasType(e syntax.Expr) bool {
	a, ok := ungroupOwnership(e).(*syntax.ArrayExpr)
	if !ok {
		return false
	}
	for _, elem := range a.Elems {
		if c.hint(elem) != nil || c.arrayOperandHasType(elem) {
			return true
		}
	}
	return false
}

func (c *bodyChecker) operands(x, y syntax.Expr, want types.Type, valueRequired bool) (types.Type, types.Type) {
	if want == nil {
		want = c.hint(x)
		if want == nil {
			want = c.hint(y)
		}
	}
	if want == nil && c.needsLiteralContext(x) && !c.needsLiteralContext(y) {
		b := c.exprInContext(y, nil, valueRequired)
		if b != bodyNever {
			want = b
		}
		return c.exprInContext(x, want, valueRequired), b
	}
	a := c.exprInContext(x, want, valueRequired)
	if want == nil && a != bodyNever {
		want = a
	}
	return a, c.exprInContext(y, want, valueRequired)
}

// T2: defer an untyped literal (or integer operation on such literals)
// when another operand may establish the type.
func (c *bodyChecker) needsLiteralContext(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.Lit:
		return (e.Kind == "int" || e.Kind == "float") && c.hint(e) == nil
	case *syntax.ParenExpr:
		return c.needsLiteralContext(e.X)
	case *syntax.UnaryExpr:
		return (e.Op == "-" || e.Op == "~") && c.needsLiteralContext(e.X)
	case *syntax.BinaryExpr:
		switch e.Op {
		case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
			return c.needsLiteralContext(e.X) && c.needsLiteralContext(e.Y)
		}
	}
	return false
}

// hint finds a type fixed by syntax or a resolved binding, without
// diagnostics or writes. It supplies context to earlier untyped literals.
func (c *bodyChecker) hint(e syntax.Expr) types.Type {
	switch e := e.(type) {
	case *syntax.Lit:
		switch e.Kind {
		case "bool":
			return bodyBool
		case "char":
			return types.Typ[types.Char]
		case "text":
			return &types.View{Seq: types.Typ[types.Text], Origin: types.Origin{Kind: types.StaticOrigin}}
		case "int":
			_, suffix := lit.Int(e.Text)
			if t := types.ByName[suffix]; t != nil {
				return t
			}
		case "float":
			for _, suffix := range []string{"f32", "f64"} {
				if strings.HasSuffix(e.Text, suffix) {
					return types.ByName[suffix]
				}
			}
		}
	case *syntax.UnitExpr:
		return bodyUnit
	case *syntax.ParenExpr:
		return c.hint(e.X)
	case *syntax.TryExpr:
		if t, ok := c.hint(e.X).(*types.Result); ok {
			return t.Ok
		}
	case *syntax.MoveExpr:
		return c.hint(e.Place)
	case *syntax.PathExpr:
		switch o := c.use(e.Path).(type) {
		case *Local:
			return o.Type
		case *Param:
			return o.Type
		case *Const:
			return c.constType(o)
		case *TargetConst:
			return o.Type
		case *Func:
			if o.Type != nil && o.Fn != nil {
				return c.funcValueType(o) // T148: joins see the value's type
			}
		case *VariantObj:
			if o.Enum.Decl != nil || o.Enum.Name != "Option" && o.Enum.Name != "Result" {
				return &types.Named{Obj: o.Enum}
			}
		}
	case *syntax.UnaryExpr:
		if e.Op == "!" {
			return bodyBool
		}
		return c.hint(e.X)
	case *syntax.BinaryExpr:
		switch e.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return bodyBool
		case "+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>":
			return c.firstHint([]syntax.Expr{e.X, e.Y})
		}
	case *syntax.CallExpr:
		if path := bodyPath(e.Fun); path != nil {
			switch o := c.use(path).(type) {
			case *Func:
				if o.Type != nil {
					return o.Type.Result
				}
			case *Builtin:
				switch o.Name() {
				case "len":
					return bodySize
				case "assert", "assert_eq", "raw_store":
					return bodyUnit
				}
			case *VariantObj:
				if o.Enum.Decl != nil {
					return &types.Named{Obj: o.Enum}
				}
				if o.Enum.Name == "Option" && o.Name() == "Some" && len(e.Args) == 1 {
					if elem := c.hint(e.Args[0].X); elem != nil {
						return &types.Option{Elem: elem}
					}
				}
			case *TypeObj:
				if o.Named != nil && o.Named.Obj.Kind == types.StructType {
					return o.Named
				}
			}
		}
		if f, ok := c.hint(e.Fun).(*types.Func); ok {
			return f.Result
		}
	case *syntax.TypedCallExpr:
		if (e.Head.Name == "convert" || e.Head.Name == "to_float") && len(e.TArgs) == 1 {
			if t, ok := e.TArgs[0].(*syntax.NamedType); ok && len(t.Path.Segs) == 1 {
				if basic := types.ByName[t.Path.Segs[0].Name]; basic != nil {
					return basic
				}
			}
		}
	case *syntax.IndexExpr:
		if e.Index != nil {
			return indexElem(sequence(c.hint(e.X)))
		}
	case *syntax.SelectExpr:
		if field := structField(c.hint(e.X), e.Name.Name); field != nil {
			return field.Type
		}
	case *syntax.ArrayExpr:
		if elem := c.firstHint(e.Elems); elem != nil && e.Repeat == nil {
			return &types.Array{Elem: elem, Len: uint64(len(e.Elems))}
		}
	case *syntax.IfExpr:
		if arm := (&armWalk{c: c}).ifValueArm(e); arm != nil {
			return c.hint(arm)
		}
		return c.firstHint([]syntax.Expr{e.Then, e.Else})
	case *syntax.MatchExpr:
		if i := (&armWalk{c: c}).valueArm(e); i >= 0 {
			return c.hint(e.Arms[i].Value)
		}
		for _, arm := range e.Arms {
			if t := c.hint(arm.Value); t != nil && t != invalid && t != bodyNever {
				return t
			}
		}
	}
	return nil
}

func (c *bodyChecker) firstHint(es []syntax.Expr) types.Type {
	for _, e := range es {
		if t := c.hint(e); t != nil && t != invalid && t != bodyNever {
			return t
		}
	}
	return nil
}

// S12, S33: the first non-never result fixes the common type. Context is
// enough to type an unsuffixed arm, but never turns a typed arm into another type.
func (c *bodyChecker) common(es []syntax.Expr, want types.Type, valueRequired bool) types.Type {
	var common types.Type = bodyNever
	context := want
	if context == nil {
		context = c.firstHint(es)
	}
	if context == nil && len(es) > 1 && c.needsLiteralContext(es[0]) {
		for _, e := range es[1:] {
			switch e.(type) {
			case *syntax.MatchExpr, *syntax.IfExpr, *syntax.IndexExpr, *syntax.TryExpr:
				if t := c.exprInContext(e, nil, valueRequired); t != invalid && t != bodyNever {
					context = t
				}
			}
			if context != nil {
				break
			}
		}
	}
	for _, e := range es {
		t := c.info.Types[e]
		if t == nil {
			t = c.expectInContext(e, context, "TYPE.0001", valueRequired)
		}
		if _, fn := t.(*types.Func); fn {
			t = bodyBindingType(t, want) // C6: an explicit result type can forget the guarantee.
		}
		switch {
		case common == invalid || t == bodyNever:
		case t == invalid:
			common = invalid
		case common == bodyNever:
			common = t
			if context == nil {
				context = t
			} else if r, partial := context.(*types.Result); partial && r.Ok == (inferredTryOK{}) {
				if actual, ok := t.(*types.Result); ok {
					context = &types.Result{Ok: actual.Ok, Err: r.Err}
				}
			}
		case !bodyCompatible(common, t):
			c.report("TYPE.0001", bodySpan(e), fmt.Sprintf("expected %s, found %s", common, t))
			common = invalid
		default:
			common = mergeBodyOrigins(common, t)
		}
	}
	return common
}

// E25–E27: equality is structural only for the listed aggregates.
func bodyEquality(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Basic:
		return t.Kind >= types.I8 && t.Kind <= types.Unit
	case *types.Array:
		return bodyEquality(t.Elem, active)
	case *types.Option:
		return bodyEquality(t.Elem, active)
	case *types.Result:
		return bodyEquality(t.Ok, active) && bodyEquality(t.Err, active)
	case *types.Named:
		if active[t.Obj] || t.Obj.Decl == nil && t.Obj.Kind == types.StructType {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if !bodyEquality(f.Type, active) {
				return false
			}
		}
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				if !bodyEquality(p, active) {
					return false
				}
			}
		}
		return true
	}
	return false
}

// E28, X6: equality borrows its operands and never discharges a Result,
// so a temporary holding one would leave its obligation (E4) unmet.
func (c *bodyChecker) comparedResults(operands ...syntax.Expr) {
	for _, e := range operands {
		if c.comparedOperandHoldsResult(e) {
			c.report("RESULT.0001", bodySpan(e), "a Result compared as a temporary is never discharged")
		}
	}
}

// O36: each value-producing arm of a conditional operand is classified
// on its own; a place arm keeps its value and a never arm yields none.
func (c *bodyChecker) comparedOperandHoldsResult(e syntax.Expr) bool {
	if arms, ok := c.valueArms(e); ok {
		return slices.ContainsFunc(arms, c.comparedOperandHoldsResult)
	}
	return !c.comparedPlace(e) && c.comparedValueHoldsResult(e)
}

// valueArms returns the arm values of a conditional, leaving out the
// arms that never yield a value.
func (c *bodyChecker) valueArms(e syntax.Expr) ([]syntax.Expr, bool) {
	arms, ok := selectedArms(c.info, nil, e)
	return slices.DeleteFunc(arms, func(arm syntax.Expr) bool {
		t := c.info.Types[arm]
		return t == nil || t == bodyNever // G10, T24: no value from an excluded or diverging arm.
	}), ok
}

// comparedPlace reports a place that keeps its value after the
// comparison, or a variant without payload, which holds no Result.
func (c *bodyChecker) comparedPlace(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return c.comparedPlace(e.X)
	case *syntax.PathExpr:
		switch c.use(e.Path).(type) {
		case *Local, *Param, *VariantObj:
			return true
		}
	case *syntax.SelectExpr:
		return c.comparedPlace(e.X)
	case *syntax.IndexExpr:
		return e.Index != nil && c.comparedPlace(e.X)
	}
	return false
}

// E4, E28, F4: check the components that a constructor actually stores. For
// an unknown value, check all possible by-value components.
func (c *bodyChecker) comparedValueHoldsResult(e syntax.Expr) bool {
	t := c.info.Types[e]
	if ownershipResultType(t) {
		return true
	}
	if arms, ok := c.valueArms(e); ok {
		return slices.ContainsFunc(arms, c.comparedValueHoldsResult)
	}
	switch e := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		if matchKnownVariant(c.info, e) != nil {
			return false
		}
	case *syntax.CallExpr:
		if matchKnownVariant(c.info, e) != nil {
			return slices.ContainsFunc(e.Args, func(arg *syntax.Arg) bool {
				return c.comparedValueHoldsResult(arg.X)
			})
		}
		if len(e.Fields) > 0 {
			return slices.ContainsFunc(e.Fields, func(field *syntax.FieldInit) bool {
				return c.comparedValueHoldsResult(field.Value)
			})
		}
	case *syntax.ArrayExpr:
		if a, ok := t.(*types.Array); ok {
			return a.Len != 0 && slices.ContainsFunc(e.Elems, c.comparedValueHoldsResult)
		}
	}
	return ownershipContains(t, ownershipResultType, make(map[*types.TypeName]bool))
}

func sequence(t types.Type) types.Type {
	if view, ok := t.(*types.View); ok {
		return view.Seq
	}
	return t
}

func indexElem(t types.Type) types.Type {
	switch t := t.(type) {
	case *types.Array:
		return t.Elem
	case *types.Slice:
		return t.Elem
	}
	return nil
}

// T1, T13, T14, O18
func (c *bodyChecker) index(e *syntax.IndexExpr) types.Type {
	x := c.expr(e.X, nil)
	if e.Index == nil {
		if x == invalid || x == bodyNever {
			return x
		}
		// Y23, O18: a field or element of a binding is a place too.
		a, ok := x.(*types.Array)
		if !ok || !c.arrayPlace(e.X) {
			c.report("TYPE.0009", e.Sp, "whole-array borrowing requires an array place")
			return invalid
		}
		return &types.View{Seq: &types.Slice{Elem: a.Elem}, Origin: c.origin(e.X)}
	}
	i := c.expect(e.Index, bodySize, "TYPE.0010")
	if i == invalid || x == invalid {
		return invalid
	}
	if x == bodyNever || i == bodyNever {
		return bodyNever
	}
	if elem := indexElem(sequence(x)); elem != nil {
		return elem
	}
	c.report("TYPE.0010", e.Sp, "indexing requires an array or slice")
	return invalid
}

// Y23: an array borrow projects storage rather than an array temporary.
func (c *bodyChecker) arrayPlace(e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.PathExpr:
		switch c.use(e.Path).(type) {
		case *Local, *Param, *Const:
			return true
		}
	case *syntax.ParenExpr:
		return c.arrayPlace(e.X)
	case *syntax.IndexExpr:
		return e.Index != nil && c.arrayPlace(e.X)
	case *syntax.SelectExpr:
		return c.arrayPlace(e.X)
	}
	return false
}

// T9, O1
func (c *bodyChecker) arrayExpr(e *syntax.ArrayExpr, want types.Type) types.Type {
	var elem types.Type
	if a, ok := want.(*types.Array); ok {
		elem = a.Elem
	}
	length := uint64(len(e.Elems))
	if e.Repeat != nil {
		value := c.expect(e.Elems[0], elem, "TYPE.0001")
		size := c.expect(e.Repeat, bodySize, "TYPE.0001")
		if value == invalid || size == invalid {
			return invalid
		}
		if value == bodyNever || size == bodyNever {
			return bodyNever
		}
		if !bodyCopies(value) {
			c.report("TYPE.0008", bodySpan(e.Elems[0]), "repeated array element does not copy implicitly")
			return invalid
		}
		n, ok := c.repeatLength(e.Repeat)
		if !ok {
			return invalid
		}
		return &types.Array{Elem: value, Len: n}
	}
	if length == 0 {
		if elem == nil {
			if want != invalid {
				c.report("TYPE.0002", e.Sp, "empty array has no contextual element type")
			}
			return invalid
		}
		return &types.Array{Elem: elem, Len: 0}
	}
	elem = c.common(e.Elems, elem, true)
	if elem == invalid {
		return invalid
	}
	for _, x := range e.Elems {
		if c.info.Types[x] == bodyNever {
			return bodyNever
		}
	}
	return &types.Array{Elem: elem, Len: length}
}

func bodyCopies(t types.Type) bool {
	switch t := t.(type) {
	case *types.Basic:
		return t.Kind >= types.I8 && t.Kind <= types.Unit
	case *types.View, *types.RawPtr, *types.Func:
		return true
	case *types.Named:
		if t.Obj.Kind == types.EnumType {
			for _, v := range t.Obj.Variants {
				if v.Payload != nil {
					return false
				}
			}
			return true
		}
	}
	return false
}

// testReference reports NAME.0001 for a reference to a test function, as a
// direct callee, a worker or a value, outside the body of a test of the
// same package (X30, X1, X29); it reports whether the reference is valid.
func (c *bodyChecker) testReference(fn *Func, at source.Span) bool {
	if fn.Fn == nil || !hasAttr(fn.Fn.Attrs, "test") {
		return true
	}
	if c.inTest && fn.Module != nil && c.mod != nil && fn.Module.Package == c.mod.Package {
		return true
	}
	c.report("NAME.0001", at, fn.Name()+" is a test function, named only inside test bodies of its package")
	return false
}

// funcValueType is the type of a function's value: an @unsafe_call
// function's carries the caller obligation (A12, T25, Y10), one type per
// function, which shares the declared contract (obligationBase).
func (c *bodyChecker) funcValueType(o *Func) *types.Func {
	if o.Fn == nil || !hasAttr(o.Fn.Attrs, "unsafe_call") {
		return o.Type
	}
	if o.valueType == nil || c.info.obligationBase[o.valueType] != o.Type {
		t := *o.Type
		t.Unsafe = true
		o.valueType = &t
		if c.info.obligationBase == nil {
			c.info.obligationBase = make(map[*types.Func]*types.Func)
		}
		c.info.obligationBase[o.valueType] = o.Type
	}
	return o.valueType
}
