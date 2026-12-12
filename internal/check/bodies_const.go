package check

import (
	"fmt"
	"math"
	"math/big"

	"pert/internal/lit"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

type lengthValue struct {
	typ     types.Type
	number  *big.Int
	float   float64 // T3: exactly representable in typ when typ is a float
	text    *string // T14, B1: decoded UTF-8 of a static text view
	boolean bool
	variant *VariantObj
	// T35: an array is its listed elements, or one repeated element and
	// a count (T9); a struct value is its fields.
	elems  []lengthValue
	repeat *lengthValue
	count  uint64
	fields map[string]lengthValue
	// payload holds a variant's payloads in order (T22, T29).
	payload []lengthValue
}

// element returns element i of a constant array value.
func (v lengthValue) element(i uint64) (lengthValue, bool) {
	if v.repeat != nil {
		return *v.repeat, i < v.count
	}
	if i < uint64(len(v.elems)) {
		return v.elems[i], true
	}
	return lengthValue{}, false
}

// arrayLen returns the length of a constant array value.
func (v lengthValue) arrayLen() (uint64, bool) {
	if v.repeat != nil {
		return v.count, true
	}
	if _, array := v.typ.(*types.Array); array {
		return uint64(len(v.elems)), true
	}
	return 0, false
}

type lengthFailure struct {
	code    string
	expr    syntax.Expr
	message string // A failure that can state its typing premise (Q37).
	// outside marks a form that T29 excludes from every constant
	// expression, as against a T29 form the stage-0 evaluator lacks.
	outside bool
	// cycle is the constant at which evaluation closed a cycle (Q34).
	cycle *Const
	// declCycle is the cycle through an enum discriminant (I19, Q34).
	declCycle map[constantDefinition]bool
	// gap marks a form that T29 permits, or whose status is open, and
	// that the stage-0 evaluator lacks (V4: unsupported, UnsupportedCode).
	gap bool
	// premise marks an operation that typing already rejected, such as an
	// intrinsic with the wrong number of arguments: D6, reported there.
	premise bool
	// dependent marks a query of a type or discriminant left unknown by
	// another diagnostic (D6), still subject to required-expression typing.
	dependent bool
	// importRoot is an already reported failed import needed by evaluation
	// (D6, D27). It follows only the dependencies reached under I2.
	importRoot *Import
}

// elsewhere reports a failure that another diagnostic already covers: a
// form outside constant expressions (T34) or a failed typing premise (D6).
func (f *lengthFailure) elsewhere() bool {
	return f.outside || f.premise || f.dependent || f.importRoot != nil
}

// binaryTyping reports a failed operator premise under Q37.
func (f *lengthFailure) binaryTyping() bool { return f.code == "TYPE.0001" || f.code == "TYPE.0004" }

// gapMessage is the TOOL.0015 text at a form that stage 0 cannot evaluate.
const gapMessage = "constant evaluation of this form not supported in stage 0"

// evaluatorGap is the failure at a form that stage 0 cannot evaluate.
func evaluatorGap(e syntax.Expr) *lengthFailure {
	return &lengthFailure{code: UnsupportedCode, expr: e, gap: true}
}

// declConst evaluates a constant that a declaration requires: an array
// length in a type or an enum discriminant (T9, T21, T29, I19).
func (c *typeChecker) declConst(e syntax.Expr, want types.Type, target targetfile.Descriptor) (lengthValue, *lengthFailure) {
	ptrBits := target.PointerBits
	if ptrBits == 0 {
		ptrBits = 64 // G1: the target-neutral pass has no pinned constants.
	}
	b := &bodyChecker{typeChecker: c, ptrBits: ptrBits, target: target, decl: true}
	return b.evalLength(e, want, make(map[*Const]bool))
}

// T9, T29, I19: type checking a repeat initializer requires the value of
// its length. Only evaluate the selected paths of constant expressions.
func (c *bodyChecker) repeatLength(e syntax.Expr) (uint64, bool) {
	value, fail := c.evalLength(e, bodySize, make(map[*Const]bool))
	// D27, T9: the reached length is a typing premise even under G30.
	if fail != nil && fail.importRoot != nil {
		c.info.failedRepeatImports[e] = fail.importRoot
	}
	c.reportConstForms(e, "array length uses a form outside constant expressions", fail)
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
	c.reportConstForms(e, "constant "+k.Name()+" uses a form outside constant expressions", fail)
	if fail != nil {
		var message string
		switch {
		case fail.code == "CONST.0001" && fail.cycle == k:
			message = "constant " + k.Name() + " depends cyclically on itself"
		case fail.code == "CONST.0001":
			return // Q34, D6: k reaches a cycle it is not a member of
		case ownConstFailure(fail, e):
			message = "evaluation of constant " + k.Name() + " is invalid"
		case fail.gap && within(fail.expr, e):
			// V4: a permitted form the stage-0 evaluator lacks.
			message = gapMessage
		case fail.code == "CONST.0002" && !fail.elsewhere() && aggregateType(k.Type) && within(fail.expr, e) &&
			!c.targetDependent(e, make(map[*Const]bool)):
			// A target-dependent aggregate is evaluated per target in
			// lowering (TargetConstValue); any other one lowering cannot keep.
			// B1, V4: lowering cannot keep an aggregate it cannot evaluate.
			fail.code, message = UnsupportedCode, "constant "+k.Name()+" of this aggregate form not supported in stage 0"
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
	if !bodyCompatible(k.Type, v.typ) {
		return
	}
	k.Value = c.toConstValue(v, k.Type)
	if k.Value != nil && k.Value.written() > maxWrittenElements {
		// I19: lowering writes every element of a repeat that is not
		// zero; beyond this many the evaluator reaches its limit.
		k.Value = nil
		c.report("CONST.0004", bodySpan(e), fmt.Sprintf("constant %s needs more than %d written elements", k.Name(), maxWrittenElements))
		return
	}
	if k.Value == nil && aggregateType(k.Type) {
		// B1, V4: lowering keeps an aggregate constant only as a value of
		// the forms toConstValue converts.
		c.report(UnsupportedCode, bodySpan(e), "constant "+k.Name()+" of this aggregate form not supported in stage 0")
	}
}

func aggregateType(t types.Type) bool {
	return (&ConstValue{Type: t}).Aggregate()
}

// toConstValue converts an evaluated value to the representation lowering keeps.
func (c *bodyChecker) toConstValue(v lengthValue, t types.Type) *ConstValue {
	value := &ConstValue{Type: t, PtrBits: c.ptrBits}
	switch t := t.(type) {
	case *types.View:
		// T14, B1: the evaluator keeps only views of text literal storage.
		if t.Seq == types.Typ[types.Text] && v.text != nil {
			value.Text = v.text
			return value
		}
		return nil
	case *types.Array:
		if v.repeat != nil {
			if t.Len == 0 {
				return value // T9: the operand was evaluated, but no elements are stored.
			}
			// T9, I19: one element and its count, whatever the length.
			cv := c.toConstValue(*v.repeat, t.Elem)
			if cv == nil {
				return nil
			}
			value.Elems, value.Repeat = []*ConstValue{cv}, t.Len
			return value
		}
		for i := range t.Len {
			elem, ok := v.element(i)
			if !ok {
				return nil
			}
			cv := c.toConstValue(elem, t.Elem)
			if cv == nil {
				return nil
			}
			value.Elems = append(value.Elems, cv)
		}
		return value
	case *types.Named:
		if t.Obj.Kind == types.StructType {
			for _, f := range t.Obj.Fields {
				field, ok := v.fields[f.Name]
				if !ok {
					return nil
				}
				cv := c.toConstValue(field, f.Type)
				if cv == nil {
					return nil
				}
				value.Elems = append(value.Elems, cv)
			}
			return value
		}
		if v.variant != nil {
			return c.variantConst(value, v, v.variant.Variant.Payloads)
		}
		return nil
	case *types.Option:
		if v.variant != nil {
			return c.variantConst(value, v, []types.Type{t.Elem})
		}
		return nil
	case *types.Result:
		if v.variant != nil {
			payload := t.Ok
			if v.variant.Name() == "Err" {
				payload = t.Err
			}
			return c.variantConst(value, v, []types.Type{payload})
		}
		return nil
	}
	switch {
	case isFloat(t):
		value.Float = v.float // T3: exact in t
	case t == bodyUnit:
	case t == bodyBool:
		value.Bool = v.boolean
	case v.number != nil && (types.IsInteger(t) || t == types.Typ[types.Char]):
		value.Number = v.number
	default:
		return nil
	}
	return value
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
		case "text":
			bytes := lit.Text(e.Text)
			return lengthValue{typ: c.hint(e), text: &bytes}, nil
		}
	case *syntax.UnitExpr:
		return lengthValue{typ: bodyUnit}, nil
	case *syntax.ParenExpr:
		return c.evalLength(e.X, want, active)
	case *syntax.PathExpr:
		if root := c.info.failedImports[e.Path]; root != nil {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, importRoot: root}
		}
		if c.outsideForm(e) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
		}
		switch o := c.use(e.Path).(type) {
		case *Const:
			// I19: a constant whose type is still being computed names
			// itself through its type.
			if active[o] || c.visiting[o] {
				return lengthValue{}, &lengthFailure{code: "CONST.0001", expr: e, cycle: o}
			}
			active[o] = true
			typ := c.constType(o)
			if root := c.info.requiredTypeImportFailure(o.Decl.Type); root != nil {
				delete(active, o)
				return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, importRoot: root}
			}
			if typ == invalid {
				delete(active, o)
				// D6: a reference depends on the constant's failed type.
				if current := c.discriminantEval; current != nil && current.layoutFailure != nil {
					return lengthValue{}, current.layoutFailure
				}
				return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, dependent: true}
			}
			saved := c.mod
			c.mod = o.Module
			stack := c.constStack
			if c.discriminants != nil {
				c.constStack = append(stack, constantDefinition{o.Decl.Value, o.Module})
			}
			v, failure := c.evalLength(o.Decl.Value, typ, active)
			c.constStack = stack
			c.mod = saved
			delete(active, o)
			return v, failure
		case *VariantObj:
			if !genericVariant(o) && variantArity(o) == 0 {
				return lengthValue{typ: &types.Named{Obj: o.Enum}, variant: o}, nil
			}
			if o.Name() == "None" {
				// T22, T29: None of the required Option type.
				t := want
				if !c.variantOf(o, t) {
					t = c.lengthHint(e)
				}
				if c.variantOf(o, t) {
					return lengthValue{typ: t, variant: o}, nil
				}
			}
		case *TargetConst:
			// I19, G27: only a declared target pins the constant's value.
			if c.decl && c.target.ID == "" {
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
		if c.decl && c.target.ID == "" {
			return lengthValue{}, &lengthFailure{code: UnsupportedCode, expr: e}
		}
		t := c.typeOf(e.Type)
		if c.shapes != nil && !c.prepareLayout(t, make(map[*types.TypeName]bool)) {
			return lengthValue{}, c.layoutCycle(e)
		}
		_, _, state := Layout(t, c.ptrBits)
		if state == Unknown {
			// D6, D27, T17: retain the failed import of this reached type operand.
			return lengthValue{}, &lengthFailure{
				code: "CONST.0002", expr: e, dependent: true,
				importRoot: c.info.requiredTypeImportFailure(e.Type),
			}
		}
		if state == Sized {
			if e.Op == "offsetof" {
				field := structField(t, e.Field.Name)
				if field == nil || !c.fieldAccessible(c.structModule(t.(*types.Named)), field) {
					break // T17: required-expression typing reports the field error.
				}
			}
			n := new(big.Int).SetUint64(LayoutValue(c.info, e, c.ptrBits))
			return c.lengthRange(e, n, bodySize, false)
		}
	case *syntax.TypedCallExpr:
		if _, ok := c.info.Uses[e.Head].(*Builtin); ok {
			if typeArgs, count, known := intrinsicArity(e.Head.Name); known && (count != len(e.Args) || typeArgs != len(e.TArgs)) {
				// S26, B4, D6 (T157): TYPE.0006 or TYPE.0007 is reported
				// by typing.
				return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, premise: true}
			}
		}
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
		if e.Head.Name == "low_bits" && len(e.TArgs) == 1 && len(e.Args) == 1 {
			// T6: the low bits of a wider integer, read with the
			// destination's signedness.
			target := c.lengthHint(e)
			if !types.IsInteger(target) {
				target = c.typeOf(e.TArgs[0])
			}
			x, fail := c.evalLength(e.Args[0].X, c.lengthHint(e.Args[0].X), active)
			if fail != nil {
				return x, fail
			}
			if x.number != nil && types.IsInteger(x.typ) && types.IsInteger(target) && c.intWidth(x.typ) > c.intWidth(target) {
				return lengthValue{typ: target, number: c.fromBits(c.toBits(x.number, target), target)}, nil
			}
		}
		if v, done, fail := c.typedScalar(e, active); done {
			return v, fail
		}
		if _, ok := c.info.Uses[e.Head].(*Builtin); ok && e.Head.Name != "convert" {
			return lengthValue{}, evaluatorGap(e)
		}
	case *syntax.CallExpr:
		if o, ok := c.info.Uses[lengthCallee(e)].(*Builtin); ok {
			if _, count, known := intrinsicArity(o.Ident); known && count != len(e.Args) {
				// S26, D6 (T157): the wrong argument count is the error
				// (TYPE.0007), reported by typing; nothing is evaluated.
				return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, premise: true}
			}
		}
		if c.outsideForm(e) {
			return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
		}
		switch o := c.info.Uses[lengthCallee(e)].(type) {
		case *Builtin:
			if o.Kind != BuiltinFunc {
				break // Y19, Q35: typing diagnoses a layout name used as a value.
			}
			if v, done, fail := c.scalarIntrinsic(o.Ident, e.Args, want, active); done {
				if fail != nil {
					return v, fail
				}
				return v, nil
			}
			if o.Ident == "len" && len(e.Args) == 1 {
				// B2, T35, I1: the operand is evaluated, then measured.
				v, fail := c.evalLength(e.Args[0].X, c.lengthHint(e.Args[0].X), active)
				if fail != nil {
					return v, fail
				}
				if n, ok := v.arrayLen(); ok {
					return lengthValue{typ: bodySize, number: new(big.Int).SetUint64(n)}, nil
				}
				if v.text != nil {
					// T35, T34: a forward projection can reveal the non-array
					// type only during evaluation.
					return lengthValue{}, &lengthFailure{code: "CONST.0002", expr: e, outside: true}
				}
			}
			return lengthValue{}, evaluatorGap(e)
		case *VariantObj:
			return c.variantValue(e, o, want, active)
		case *TypeObj:
			// T29, T35: a named struct constructor of constant fields.
			if n, ok := o.Named.Obj, o.Named != nil; ok && n.Kind == types.StructType && len(e.Args) == 0 {
				if c.shapes != nil && c.target.ID != "" && !c.shape(o) {
					return lengthValue{}, c.layoutCycle(e)
				}
				fields := make(map[string]lengthValue, len(e.Fields))
				for _, init := range e.Fields {
					var want types.Type
					for _, f := range n.Fields {
						if f.Name == init.Name.Name {
							want = f.Type
						}
					}
					v, fail := c.evalLength(init.Value, want, active)
					if fail != nil {
						return v, fail
					}
					fields[init.Name.Name] = v
				}
				return lengthValue{typ: o.Named, fields: fields}, nil
			}
		}
	case *syntax.ArrayExpr:
		// T9, T35: a listed or repeated array literal.
		t, _ := want.(*types.Array)
		if t == nil {
			t, _ = c.lengthHint(e).(*types.Array)
		}
		if t == nil {
			break
		}
		if e.Repeat != nil {
			elem, fail := c.evalLength(e.Elems[0], t.Elem, active)
			if fail != nil {
				return elem, fail
			}
			return lengthValue{typ: t, repeat: &elem, count: t.Len}, nil
		}
		v := lengthValue{typ: t, elems: make([]lengthValue, 0, len(e.Elems))}
		for _, x := range e.Elems {
			elem, fail := c.evalLength(x, t.Elem, active)
			if fail != nil {
				return elem, fail
			}
			v.elems = append(v.elems, elem)
		}
		return v, nil
	case *syntax.SelectExpr:
		// S22, T35: a field of a constant struct value.
		x, fail := c.evalLength(e.X, c.lengthHint(e.X), active)
		if fail != nil {
			return x, fail
		}
		if f, ok := x.fields[e.Name.Name]; ok {
			return f, nil
		}
	case *syntax.IndexExpr:
		// T13, T35: an element of a constant array at a constant index;
		// an index out of bounds is an invalid evaluation (Q5).
		x, fail := c.evalLength(e.X, c.lengthHint(e.X), active)
		if fail != nil {
			return x, fail
		}
		i, fail := c.evalLength(e.Index, bodySize, active)
		if fail != nil {
			return i, fail
		}
		if _, array := x.arrayLen(); array && i.typ == bodySize {
			if v, ok := x.element(i.number.Uint64()); ok && i.number.IsUint64() {
				return v, nil
			}
			return lengthValue{}, &lengthFailure{code: "CONST.0003", expr: e}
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

// I19, Q5: a query can re-enter the shape whose length requires it.
func (c *typeChecker) layoutCycle(e syntax.Expr) *lengthFailure {
	if current := c.discriminantEval; current != nil {
		if current.layoutFailure == nil && c.shapeCycleStart < len(c.constStack) {
			current.layoutFailure = c.declarationCycle(e, c.shapeCycleStart)
		}
		if current.layoutFailure != nil {
			return current.layoutFailure
		}
	}
	c.report("CONST.0001", bodySpan(e), "constant evaluation depends cyclically on a declaration type")
	return &lengthFailure{code: "CONST.0001", expr: e}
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
			if o.Ident == "len" && len(e.Args) == 1 {
				// T35, T34: the B2 non-array domains are runtime forms.
				// A forbidden operand such as an O18 borrow is diagnosed
				// at the operand itself.
				arg := e.Args[0].X
				b := bodyChecker{typeChecker: c}
				t := sequence(b.lengthHint(arg))
				if _, slice := t.(*types.Slice); slice || t == types.Typ[types.Text] || IsBuffer(t) {
					return !c.outsideForm(ungroupOwnership(arg))
				}
			}
			return o.Kind == BuiltinFunc && !constantBuiltin(o.Ident)
		}
	case *syntax.TypedCallExpr:
		if o, ok := c.info.Uses[e.Head].(*Builtin); ok {
			return o.Kind == BuiltinFunc && !constantBuiltin(o.Ident)
		}
	case *syntax.PathExpr:
		switch c.info.Uses[e.Path.Segs[len(e.Path.Segs)-1]].(type) {
		case *Local, *Param, *Func:
			// T35: a free function's value is not a constant form; a
			// call's callee is not visited as a value.
			return true
		}
	case *syntax.IndexExpr:
		return e.Index == nil // T35, O18: a whole-array borrow
	case *syntax.TryExpr:
		return true // T29 (T161): propagation is no constant form
	}
	return false
}

// constantBuiltin reports the intrinsics that may appear in a constant
// expression: the built-in scalar operations of T29 (chapter 09's
// conversion and integer rows) and len of a constant array (T35). Every
// other intrinsic, copy included (T35), needs a place, a grant or an
// effect, or never returns, and is outside every constant expression.
func constantBuiltin(name string) bool {
	switch name {
	case "convert", "checked_int", "low_bits", "to_float", "trunc_int", "checked_enum",
		"wrapping_add", "wrapping_sub", "wrapping_mul", "wrapping_neg",
		"saturating_add", "saturating_sub", "saturating_mul", "saturating_neg",
		"checked_add", "checked_sub", "checked_mul", "checked_neg", "checked_div", "checked_rem",
		"rotate_left", "rotate_right", "swap_bytes", "count_ones", "leading_zeros", "trailing_zeros",
		"len":
		return true
	}
	return false
}

// T34: report CONST.0002 at each form of e outside constant expressions,
// in every operand and arm, also one that I2 skips. An outside form is
// not searched further, and a named constant is checked at its own
// declaration.
func (c *typeChecker) reportConstForms(e syntax.Expr, message string, fail *lengthFailure) {
	report := func(e syntax.Expr) {
		if fail != nil && fail.code == "CONST.0002" && within(fail.expr, e) {
			fail.outside = true // Q2: one report at the disallowed form.
		}
		c.report("CONST.0002", bodySpan(e), message)
	}
	walkConstExpr(e, func(e syntax.Expr) bool {
		if c.outsideForm(e) {
			report(e)
			return false
		}
		if call, ok := e.(*syntax.CallExpr); ok && c.shapes != nil && len(call.Args) == 1 {
			if b, ok := c.info.Uses[lengthCallee(call)].(*Builtin); ok && b.Ident == "len" {
				// T34, T35: the operand may project a field of a
				// later declaration. Recheck after declaration typing.
				c.deferDeclCheck(func() {
					if c.outsideForm(call) {
						report(call)
					}
				})
			}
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

// targetDependent reports whether e contains a pinned target constant or
// a layout query, directly or through a constant it names: G10 makes such
// an expression depend on the target, so the target-neutral Bodies does
// not establish its value (G31 defers what depends on it).
func (c *typeChecker) targetDependent(e syntax.Expr, seen map[*Const]bool) bool {
	found := false
	walkConstExpr(e, func(x syntax.Expr) bool {
		switch x := x.(type) {
		case *syntax.LayoutExpr:
			found = true
		case *syntax.PathExpr:
			switch o := c.info.Uses[x.Path.Segs[len(x.Path.Segs)-1]].(type) {
			case *TargetConst:
				found = true
			case *Const:
				if !seen[o] {
					seen[o] = true
					found = found || c.targetDependent(o.Decl.Value, seen)
				}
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
	case fail.elsewhere():
		return false
	case fail.binaryTyping():
		// D6, Q37: a binary typing failure in a named constant is
		// reported at that constant's declaration by Bodies.
		return within(fail.expr, e)
	case fail.code == "CONST.0003":
		return ownConstFailure(fail, e)
	case fail.code == "CONST.0001":
		// D6: a cycle among constants is reported at each of them; e
		// reports only one closed inside it through a constant's type.
		// Layout cycles have already been reported in layoutCycle.
		return fail.cycle != nil && within(fail.expr, e)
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
	if c.info.Types[e] != bodyBool || c.target.ID == "" && c.targetDependent(e, make(map[*Const]bool)) {
		return false, false // G10: a target-dependent value is the target's
	}
	v, fail := c.evalLength(e, bodyBool, make(map[*Const]bool))
	return v.boolean, fail == nil && v.typ == bodyBool
}

// noteConstantKey records the value key of a match subject that constant
// evaluation, not a literal, establishes, for every selection user
// (matchKey; G30, S16, Y24). A target-dependent subject is left to G10.
func (c *bodyChecker) noteConstantKey(e syntax.Expr) {
	if c.info.ConstantKeys == nil || matchKey(c.info, e) != "" || c.targetDependent(e, make(map[*Const]bool)) {
		return
	}
	v, fail := c.evalLength(e, c.info.Types[e], make(map[*Const]bool))
	if fail != nil || !types.Identical(v.typ, c.info.Types[e]) {
		return
	}
	var key string
	switch {
	case v.variant != nil:
		key = v.variant.Name()
	case v.typ == bodyUnit:
		key = "()"
	case v.typ == types.Typ[types.Char] && v.number != nil:
		key = fmt.Sprintf("'%d", v.number)
	case types.IsInteger(v.typ) && v.number != nil:
		key = v.number.String()
	default:
		return
	}
	c.info.ConstantKeys[ungroupOwnership(e)] = key
}

// noteConstantBool records a Boolean that constant evaluation, not a
// literal, establishes, for the walkers' selection (G30).
func (c *bodyChecker) noteConstantBool(e syntax.Expr) {
	if c.targetDependent(e, make(map[*Const]bool)) {
		c.targetControl = true // G31: completion may depend on the target
	}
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
		if !types.IsInteger(want) && !isFloat(want) {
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
	if binaryResult(e.Op, x.typ) == invalid {
		return lengthValue{}, &lengthFailure{code: "TYPE.0004", expr: e, message: fmt.Sprintf("operator %s is undefined on %s", e.Op, x.typ)}
	}
	if x.typ == bodyBool && (e.Op == "&&" && !x.boolean || e.Op == "||" && x.boolean) {
		return x, nil
	}
	y, fail := c.evalLength(e.Y, x.typ, active)
	if fail != nil {
		return y, fail
	}
	if !types.Identical(x.typ, y.typ) {
		// Q37: an operator admitted by the left type requires that type
		// on the right. Do not evaluate the mismatched binary operation.
		return lengthValue{}, &lengthFailure{code: "TYPE.0001", expr: e.Y, message: fmt.Sprintf("expected %s, found %s", x.typ, y.typ)}
	}
	var result bool
	switch e.Op {
	case "+", "-", "*":
		if isFloat(x.typ) {
			return lengthValue{typ: x.typ, float: floatArithmetic(e.Op, x.typ, x.float, y.float)}, nil // T3, E23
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
			return lengthValue{typ: x.typ, float: floatArithmetic(e.Op, x.typ, x.float, y.float)}, nil // T3, E23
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
		result = lengthEqual(x, y) == (e.Op == "==") // E24-E26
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

// requiredConstImportFailure finds the D6 root of a failed required value
// (D27, T29, I19). The evaluator follows only reached dependencies (I2).
func (prog *Program) requiredConstImportFailure(target string, k *Const) *Import {
	d := prog.TargetDescriptor(target)
	c := &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d}
	c.mod = k.Module
	_, fail := c.evalLength(k.Decl.Value, k.Type, map[*Const]bool{k: true})
	if fail != nil {
		return fail.importRoot
	}
	return nil
}

// TargetConstValue evaluates k for the declared target d, with its pinned
// constants and layout (G8, I19), for a constant whose value Bodies could
// not establish target-neutrally. It returns nil when evaluation fails or
// the value is not one lowering keeps.
func (prog *Program) TargetConstValue(k *Const, d targetfile.Descriptor) *ConstValue {
	if prog.targetConsts == nil {
		prog.targetConsts = make(map[string]map[*Const]*ConstValue)
	}
	cache := prog.targetConsts[d.ID]
	if cache == nil {
		cache = make(map[*Const]*ConstValue)
		prog.targetConsts[d.ID] = cache
	}
	if v, done := cache[k]; done {
		return v
	}
	c := &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d}
	c.mod = k.Module
	var value *ConstValue
	if k.Type != nil && d.ID != "" {
		v, fail := c.evalLength(k.Decl.Value, k.Type, map[*Const]bool{k: true})
		if fail == nil && bodyCompatible(k.Type, v.typ) && !isFloat(v.typ) {
			value = c.toConstValue(v, k.Type)
		}
	}
	cache[k] = value
	return value
}

// maxWrittenElements bounds the scalar elements lowering writes out for
// one constant (I19, CONST.0004).
const maxWrittenElements = 1 << 20

// Zero reports a value whose storage is all zero bytes: lowering writes a
// zero repeat, of any length, as one zero initializer.
func (v *ConstValue) Zero() bool {
	for _, e := range v.Elems {
		if !e.Zero() {
			return false
		}
	}
	switch {
	case v.Text != nil:
		return false // B1: even the empty view points at its literal storage.
	case v.Variant != nil:
		return v.Variant.Index == 0
	case v.Number != nil:
		return v.Number.Sign() == 0
	case isFloat(v.Type):
		return math.Float64bits(v.Float) == 0 // +0.0 only
	}
	return !v.Bool
}

// written counts the scalar elements lowering writes for v, saturating
// above maxWrittenElements.
func (v *ConstValue) written() uint64 {
	if v.Zero() {
		return 0
	}
	if len(v.Elems) == 0 {
		return 1
	}
	var n uint64
	for _, e := range v.Elems {
		n += e.written()
		if n > maxWrittenElements {
			return n
		}
	}
	if v.Repeat != 0 {
		if n > maxWrittenElements/v.Repeat+1 {
			return maxWrittenElements + 1
		}
		n *= v.Repeat
	}
	return n
}

// toBits is the two's-complement bit pattern of n in the width of t.
func (c *bodyChecker) toBits(n *big.Int, t types.Type) *big.Int {
	modulus := new(big.Int).Lsh(big.NewInt(1), uint(c.intWidth(t)))
	return new(big.Int).Mod(n, modulus)
}

// fromBits reads a bit pattern of the width of t with t's signedness.
func (c *bodyChecker) fromBits(bits *big.Int, t types.Type) *big.Int {
	width := c.intWidth(t)
	n := new(big.Int).Set(bits)
	if types.IsSigned(t) && n.Bit(width-1) == 1 {
		n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(width)))
	}
	return n
}

// intRange is the representable interval of the integer type t.
func (c *bodyChecker) intRange(t types.Type) (lo, hi *big.Int) {
	width := uint(c.intWidth(t))
	if types.IsSigned(t) {
		hi = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), width-1), big.NewInt(1))
		lo = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), width-1))
		return lo, hi
	}
	return big.NewInt(0), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), width), big.NewInt(1))
}

// scalarIntrinsic evaluates the built-in scalar operations of E17 and E22
// that return their operand type or usize, never trapping (T29, T133). done
// is false for any other name or operand, which stays an evaluator gap.
func (c *bodyChecker) scalarIntrinsic(name string, args []*syntax.Arg, want types.Type, active map[*Const]bool) (lengthValue, bool, *lengthFailure) {
	operand := func(i int, t types.Type) (lengthValue, *lengthFailure) {
		if t == nil {
			t = c.lengthHint(args[i].X)
		}
		return c.evalLength(args[i].X, t, active)
	}
	binary := func(op func(x, y *big.Int) *big.Int, saturate bool) (lengthValue, bool, *lengthFailure) {
		hint := c.lengthHint(args[0].X)
		if !types.IsInteger(hint) {
			hint = want
		}
		x, fail := operand(0, hint)
		if fail != nil {
			return x, true, fail
		}
		y, fail := operand(1, x.typ)
		if fail != nil {
			return y, true, fail
		}
		if x.number == nil || y.number == nil || !types.IsInteger(x.typ) || !types.Identical(x.typ, y.typ) {
			return lengthValue{}, false, nil
		}
		exact := op(new(big.Int).Set(x.number), y.number)
		if saturate {
			lo, hi := c.intRange(x.typ)
			if exact.Cmp(lo) < 0 {
				exact = lo
			} else if exact.Cmp(hi) > 0 {
				exact = hi
			}
			return lengthValue{typ: x.typ, number: exact}, true, nil
		}
		return lengthValue{typ: x.typ, number: c.fromBits(c.toBits(exact, x.typ), x.typ)}, true, nil
	}
	unary := func() (lengthValue, bool) {
		hint := c.lengthHint(args[0].X)
		if !types.IsInteger(hint) {
			hint = want
		}
		x, fail := operand(0, hint)
		if fail != nil || x.number == nil || !types.IsInteger(x.typ) {
			return x, false
		}
		return x, true
	}
	switch name {
	case "checked_add", "checked_sub", "checked_mul", "checked_neg", "checked_div", "checked_rem":
		return c.checkedScalar(name, args, want, active)
	}
	add := func(x, y *big.Int) *big.Int { return x.Add(x, y) }
	sub := func(x, y *big.Int) *big.Int { return x.Sub(x, y) }
	mul := func(x, y *big.Int) *big.Int { return x.Mul(x, y) }
	switch name {
	case "wrapping_add":
		return binary(add, false)
	case "wrapping_sub":
		return binary(sub, false)
	case "wrapping_mul":
		return binary(mul, false)
	case "saturating_add":
		return binary(add, true)
	case "saturating_sub":
		return binary(sub, true)
	case "saturating_mul":
		return binary(mul, true)
	case "wrapping_neg", "saturating_neg":
		x, ok := unary()
		if !ok {
			return x, false, nil
		}
		n := new(big.Int).Neg(x.number)
		if name == "saturating_neg" {
			if _, hi := c.intRange(x.typ); n.Cmp(hi) > 0 {
				n = hi
			}
			return lengthValue{typ: x.typ, number: n}, true, nil
		}
		return lengthValue{typ: x.typ, number: c.fromBits(c.toBits(n, x.typ), x.typ)}, true, nil
	case "rotate_left", "rotate_right":
		x, ok := unary()
		if !ok {
			return x, false, nil
		}
		count, fail := operand(1, bodySize)
		if fail != nil {
			return count, true, fail
		}
		if count.number == nil {
			return lengthValue{}, false, nil
		}
		width := uint(c.intWidth(x.typ))
		k := uint(new(big.Int).Mod(count.number, big.NewInt(int64(width))).Uint64())
		if name == "rotate_right" {
			k = (width - k) % width
		}
		bits, mask := c.toBits(x.number, x.typ), new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), width), big.NewInt(1))
		rotated := new(big.Int).Or(new(big.Int).Lsh(bits, k), new(big.Int).Rsh(bits, width-k))
		return lengthValue{typ: x.typ, number: c.fromBits(rotated.And(rotated, mask), x.typ)}, true, nil
	case "swap_bytes":
		x, ok := unary()
		if !ok {
			return x, false, nil
		}
		bytes := c.intWidth(x.typ) / 8
		bits, swapped := c.toBits(x.number, x.typ), new(big.Int)
		for i := 0; i < bytes; i++ {
			b := new(big.Int).And(new(big.Int).Rsh(bits, uint(8*i)), big.NewInt(0xff))
			swapped.Or(swapped, b.Lsh(b, uint(8*(bytes-1-i))))
		}
		return lengthValue{typ: x.typ, number: c.fromBits(swapped, x.typ)}, true, nil
	case "count_ones", "leading_zeros", "trailing_zeros":
		x, ok := unary()
		if !ok {
			return x, false, nil
		}
		width := c.intWidth(x.typ)
		bits := c.toBits(x.number, x.typ)
		var n int
		switch name {
		case "count_ones":
			for i := 0; i < width; i++ {
				n += int(bits.Bit(i))
			}
		case "leading_zeros":
			n = width - bits.BitLen()
		default:
			n = width // E22: a zero operand's count is its width
			if bits.Sign() != 0 {
				n = int(bits.TrailingZeroBits())
			}
		}
		return lengthValue{typ: bodySize, number: big.NewInt(int64(n))}, true, nil
	}
	return lengthValue{}, false, nil
}

// variantConst converts a variant and its payloads of the given types
// (T22, T29): the payloads are the value's Elems.
func (c *bodyChecker) variantConst(value *ConstValue, v lengthValue, payloads []types.Type) *ConstValue {
	value.Variant = v.variant.Variant
	if len(v.payload) != variantArity(v.variant) {
		return nil
	}
	for i, p := range v.payload {
		cv := c.toConstValue(p, payloads[i])
		if cv == nil {
			return nil
		}
		value.Elems = append(value.Elems, cv)
	}
	return value
}
