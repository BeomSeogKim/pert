package check

import (
	"fmt"
	"math/big"

	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (c *bodyChecker) call(e *syntax.CallExpr, want types.Type) types.Type {
	path := bodyPath(e.Fun)
	var callee Object
	if path != nil {
		callee = c.use(path)
	}
	if o, ok := callee.(*TypeObj); ok {
		return c.structCall(o, e)
	}
	if e.Fields != nil {
		c.constructorForm(e)
		return invalid
	}
	if path != nil {
		switch o := callee.(type) {
		case *Builtin:
			if o.Kind == BuiltinFunc {
				if o.Name() == "thread::join" || o.Name() == "drop" && c.taskOperand(e.Args) != nil {
					return c.joinTask(e, o.Name() == "drop")
				}
				t, result := c.intrinsic(o.Name(), nil, e.Args, want, e.Sp)
				c.calleeType(e.Fun, t)
				return result
			}
		case *VariantObj:
			t, result := c.variantCall(o, e, want)
			c.calleeType(e.Fun, t)
			return result
		}
	}

	var t types.Type
	if fn, direct := callee.(*Func); direct {
		if !c.testReference(fn, bodySpan(e.Fun)) {
			for _, a := range e.Args {
				c.expr(a.X, invalid)
			}
			return invalid
		}
		t = fn.Type
		c.calleeType(e.Fun, t)
	} else {
		t = c.exprInContext(e.Fun, nil, true)
	}
	f, ok := t.(*types.Func)
	if !ok {
		for _, a := range e.Args {
			c.expr(a.X, invalid)
		}
		if _, raw := t.(*types.RawPtr); raw {
			// A19, A23: a data pointer is not a C callback pointer.
			c.report("ABI.0002", bodySpan(e.Fun), fmt.Sprintf("call requires a function or C callback pointer, found %s", t))
			return invalid
		}
		if t != invalid && t != bodyNever {
			c.report("NAME.0013", bodySpan(e.Fun), fmt.Sprintf("call requires a function, found %s", t))
			return invalid
		}
		return t
	}
	if f.C && !c.trusted {
		// A13, I10: a call through a C callback pointer is a foreign call.
		c.report("AUTH.0008", e.Sp, "call through a C callback pointer requires a trusted body")
	}
	if _, direct := callee.(*Func); !direct && f.Unsafe && !c.trusted {
		// A12: a call through the value of an @unsafe_call function is a
		// call of that function.
		c.report("AUTH.0008", e.Sp, "call through a function value with a caller obligation requires a trusted body")
	}

	if len(e.Args) != len(f.Params) {
		c.argumentCount(e.Args, len(f.Params), e.Sp)
		return invalid
	}
	bad, diverges := false, false
	for i, a := range e.Args {
		p := f.Params[i]
		var actual types.Type
		switch p.Mode {
		case syntax.Read:
			actual = c.readArg(a, p.Type)
		case syntax.Write:
			// O10, O18: write a[..] lends the whole array as a slice.
			actual = c.writeArg(a, p.Type)
		default:
			actual = c.expect(a.X, p.Type, "TYPE.0001")
		}
		bad = bad || actual == invalid
		diverges = diverges || actual == bodyNever
	}
	switch {
	case bad:
		return invalid
	case diverges:
		return bodyNever
	default:
		return c.callResult(f, e.Args)
	}
}

// Y10, O19, H10: project the signature's origin through the actual
// argument, including for a worker whose result is delivered at join.
func (c *bodyChecker) callResult(f *types.Func, args []*syntax.Arg) types.Type {
	switch f.Origin.Kind {
	case types.ParamOrigin:
		origin := c.origin(args[f.Origin.Param].X)
		return mapBodyOrigins(f.Result, func(types.Origin) types.Origin { return origin })
	case types.StaticOrigin:
		return mapBodyOrigins(f.Result, func(types.Origin) types.Origin {
			return types.Origin{Kind: types.StaticOrigin}
		})
	default:
		return f.Result
	}
}

func (c *bodyChecker) calleeType(e syntax.Expr, t types.Type) {
	c.info.Types[e] = t
	if p, ok := e.(*syntax.ParenExpr); ok {
		c.calleeType(p.X, t)
	}
}

// O17, O18: a view lends its sequence to a read parameter. An array does
// not become a slice implicitly.
func (c *bodyChecker) readArg(a *syntax.Arg, want types.Type) types.Type {
	got := c.expr(a.X, want)
	if got == invalid || got == bodyNever || want == nil || want == invalid || bodyCompatible(want, got) {
		return got
	}
	if v, ok := got.(*types.View); ok && bodyCompatible(want, v.Seq) {
		return got
	}
	code := "TYPE.0001"
	if _, slice := want.(*types.Slice); slice {
		if _, array := got.(*types.Array); array {
			code = "TYPE.0009"
		}
	}
	c.require(want, got, a.Sp, code)
	return invalid
}

func (c *bodyChecker) argumentCount(args []*syntax.Arg, n int, sp source.Span) {
	c.report("TYPE.0007", sp, fmt.Sprintf("expected %d arguments, found %d", n, len(args)))
	for _, a := range args {
		c.expr(a.X, invalid)
	}
}

func (c *bodyChecker) variantCall(v *VariantObj, e *syntax.CallExpr, want types.Type) (types.Type, types.Type) {
	n := variantArity(v)
	if len(e.Args) != n {
		c.argumentCount(e.Args, n, e.Sp)
		return invalid, invalid
	}
	if !genericVariant(v) {
		return c.payloadsCall(v, e)
	}
	var actual types.Type
	if n != 0 {
		payload, _ := variantPayload(v, want)
		// E2: a propagation operand can have contextual E before Ok's
		// payload type is known. Infer that payload from its expression.
		if payload == (inferredTryOK{}) {
			payload = nil
		}
		actual = c.expect(e.Args[0].X, payload, "TYPE.0001")
		if actual == invalid {
			return invalid, invalid
		}
		if noallocContract(payload, actual) {
			actual = payload // C6 (T148): the payload was converted
		}
	}
	payload, ret := c.variantTypes(v, want, actual, e.Sp)
	if ret == invalid {
		return invalid, invalid
	}
	f := &types.Func{Result: ret}
	if payload != nil {
		f.Params = []types.Param{{Type: payload}}
	}
	if actual == bodyNever {
		return f, bodyNever
	}
	return f, ret
}

// T20, Y21: the arguments of a declared variant are its payloads in
// declared order, each checked against its declared type.
func (c *bodyChecker) payloadsCall(v *VariantObj, e *syntax.CallExpr) (types.Type, types.Type) {
	f := &types.Func{Result: &types.Named{Obj: v.Enum}}
	bad, never := false, false
	for j, payload := range v.Variant.Payloads {
		f.Params = append(f.Params, types.Param{Type: payload})
		switch c.expect(e.Args[j].X, payload, "TYPE.0001") {
		case invalid:
			bad = true
		case bodyNever:
			never = true
		}
	}
	switch {
	case bad:
		return invalid, invalid
	case never:
		return f, bodyNever
	}
	return f, f.Result
}

// T20, T22: Option can be inferred from Some's payload. The unused type
// argument of None, Ok, or Err needs context.
func (c *bodyChecker) variantTypes(v *VariantObj, want, actual types.Type, sp source.Span) (types.Type, types.Type) {
	if !genericVariant(v) {
		return v.Variant.Payload, &types.Named{Obj: v.Enum}
	}
	payload, same := variantPayload(v, want)
	if actual == bodyNever {
		actual = payload
	}
	switch v.Name() {
	case "Some":
		if actual != nil {
			return actual, &types.Option{Elem: actual}
		}
	case "None":
		if same {
			return nil, want
		}
	case "Ok":
		if r, ok := want.(*types.Result); ok && actual != nil {
			return actual, &types.Result{Ok: actual, Err: r.Err}
		}
	case "Err":
		if r, ok := want.(*types.Result); ok && r.Ok != (inferredTryOK{}) && actual != nil {
			return actual, &types.Result{Ok: r.Ok, Err: actual}
		}
	}
	if want != invalid {
		c.report("TYPE.0002", sp, "context does not determine the variant's generic type")
	}
	return invalid, invalid
}

func genericVariant(v *VariantObj) bool {
	return v.Enum.Decl == nil && (v.Enum.Name == "Option" || v.Enum.Name == "Result")
}

func variantArity(v *VariantObj) int {
	if genericVariant(v) {
		if v.Name() == "None" {
			return 0
		}
		return 1
	}
	return len(v.Variant.Payloads)
}

func variantPayload(v *VariantObj, subject types.Type) (types.Type, bool) {
	if genericVariant(v) {
		switch s := subject.(type) {
		case *types.Option:
			if v.Enum.Name == "Option" {
				if v.Name() == "Some" {
					return s.Elem, true
				}
				return nil, true
			}
		case *types.Result:
			if v.Enum.Name == "Result" {
				if v.Name() == "Ok" {
					return s.Ok, true
				}
				return s.Err, true
			}
		}
		return nil, false
	}
	s, ok := subject.(*types.Named)
	return v.Variant.Payload, ok && v.Enum == s.Obj
}

// K3: check overload domains explicitly and record an instantiated callee
// type for the unqualified intrinsic path.
func (c *bodyChecker) intrinsic(name string, ts []syntax.Type, args []*syntax.Arg, want types.Type, sp source.Span) (types.Type, types.Type) {
	typeArgs, count, ok := intrinsicArity(name)
	if !ok {
		t := c.unsupported(sp, "intrinsic "+name)
		return t, t
	}
	if len(ts) != typeArgs {
		c.report("TYPE.0006", sp, fmt.Sprintf("%s takes %d type arguments, found %d", name, typeArgs, len(ts)))
		for _, arg := range args {
			c.expr(arg.X, invalid)
		}
		return invalid, invalid
	}
	if len(args) != count {
		c.argumentCount(args, count, sp)
		return invalid, invalid
	}

	var explicit types.Type
	if typeArgs != 0 {
		explicit = c.annotation(ts[0])
	}
	params := make([]types.Param, count)
	bad, diverges := false, false
	get := func(i int, t types.Type, mode syntax.Mode) types.Type {
		a := args[i]
		var got types.Type
		if mode == syntax.Read {
			got = c.readArg(a, t)
		} else {
			got = c.expect(a.X, t, "TYPE.0001")
		}
		if t == nil {
			t = got
		}
		params[i] = types.Param{Type: t, Mode: mode}
		bad = bad || got == invalid
		diverges = diverges || got == bodyNever
		return got
	}
	// infer takes an operand's type from the operand itself, with an
	// integer context only fixing the type of literals (T2).
	infer := func(i int, hint types.Type, mode syntax.Mode) types.Type {
		got := c.exprInContext(args[i].X, hint, mode == syntax.NoMode)
		params[i] = types.Param{Type: got, Mode: mode}
		bad = bad || got == invalid
		diverges = diverges || got == bodyNever
		return got
	}
	// O10, O18, O35: a write argument lends a writable place.
	write := func(i int, t types.Type) types.Type {
		got := c.writeArg(args[i], t)
		if t == nil {
			t = got
		}
		params[i] = types.Param{Type: t, Mode: syntax.Write}
		bad = bad || got == invalid
		diverges = diverges || got == bodyNever
		return got
	}
	// K8, K9: the element type of a slice operand; an array is borrowed
	// explicitly with a[..] (O18).
	sliceElem := func(i int, t types.Type) types.Type {
		if t == invalid || t == bodyNever {
			return invalid
		}
		if s, ok := t.(*types.Slice); ok {
			return s.Elem
		}
		code := "TYPE.0027"
		if _, array := t.(*types.Array); array {
			code = "TYPE.0009"
		}
		c.report(code, args[i].Sp, fmt.Sprintf("%s requires a slice, found %s", name, t))
		bad = true
		return invalid
	}
	domain := func(t types.Type, condition bool, message string) {
		if t != invalid && t != bodyNever && !condition {
			c.report("TYPE.0027", sp, message)
			bad = true
		}
	}
	var result types.Type
	bytes := &types.Slice{Elem: types.Typ[types.U8]}
	switch name {
	case "convert": // T5
		src := get(0, nil, syntax.NoMode)
		if explicit == invalid {
			bad = true
		} else if !types.IsInteger(explicit) || src != invalid && src != bodyNever && !c.conversionFits(src, explicit) {
			c.report("TYPE.0005", sp, fmt.Sprintf("convert from %s to %s is not total on the %d-bit target", src, explicit, c.ptrBits))
			bad = true
		}
		result = explicit
	case "checked_int", "low_bits", "checked_enum": // T6, T21, K5
		src := get(0, nil, syntax.NoMode)
		srcInteger := src == invalid || src == bodyNever || types.IsInteger(src)
		switch {
		case explicit == invalid:
			bad = true
		case name == "checked_enum" && (!reprEnum(explicit) || !srcInteger):
			c.report("TYPE.0005", sp, fmt.Sprintf("checked_enum from %s to %s requires an integer and a fieldless enum with an unsigned @repr", src, explicit))
			bad = true
		case name != "checked_enum" && (!types.IsInteger(explicit) || !srcInteger):
			c.report("TYPE.0005", sp, fmt.Sprintf("%s from %s to %s requires integer types", name, src, explicit))
			bad = true
		case name == "low_bits" && src != invalid && src != bodyNever && c.intWidth(src) <= c.intWidth(explicit):
			c.report("TYPE.0005", sp, fmt.Sprintf("low_bits from %s to %s requires a narrower destination on the %d-bit target", src, explicit, c.ptrBits))
			bad = true
		}
		result = explicit
		if name != "low_bits" {
			result = &types.Option{Elem: explicit}
		}
	case "to_float": // T7: from an integer or either float type to F
		src := get(0, nil, syntax.NoMode)
		srcOK := src == invalid || src == bodyNever || types.IsInteger(src) || isFloat(src)
		if explicit == invalid {
			bad = true
		} else if !isFloat(explicit) || !srcOK {
			c.report("TYPE.0005", sp, fmt.Sprintf("to_float from %s to %s requires an integer or float source and a float destination", src, explicit))
			bad = true
		}
		result = explicit
	case "trunc_int": // T7: from F to Option<J>
		src := get(0, nil, syntax.NoMode)
		srcOK := src == invalid || src == bodyNever || isFloat(src)
		if explicit == invalid {
			bad = true
		} else if !types.IsInteger(explicit) || !srcOK {
			c.report("TYPE.0005", sp, fmt.Sprintf("trunc_int from %s to %s requires a float source and an integer destination", src, explicit))
			bad = true
		}
		result = &types.Option{Elem: explicit}
	case "load_be", "load_le", "store_be", "store_le": // E29, B11
		store := name == "store_be" || name == "store_le"
		if store {
			write(0, bytes)
		} else {
			get(0, bytes, syntax.Read)
		}
		get(1, bodySize, syntax.NoMode)
		switch {
		case explicit == invalid:
			bad = true
		case !types.IsInteger(explicit) || explicit == types.Typ[types.Isize] || explicit == bodySize:
			c.report("TYPE.0006", sp, name+" requires a fixed-width integer type argument")
			bad = true
			explicit = invalid
		}
		ok := explicit
		if store {
			get(2, explicit, syntax.NoMode)
			ok = bodyUnit
		}
		err := c.mod.Scope.Parent.Lookup("BoundsError").(*TypeObj).Named
		result = &types.Result{Ok: ok, Err: err}
	case "checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem",
		"wrapping_add", "wrapping_sub", "wrapping_mul",
		"saturating_add", "saturating_sub", "saturating_mul", "assert_eq": // E17–E19, E25–E26, X6
		var operand types.Type
		mode := syntax.NoMode
		if name == "assert_eq" {
			mode = syntax.Read
		} else {
			operand = integerContext(name, want)
		}
		x, y := c.operands(args[0].X, args[1].X, operand, mode == syntax.NoMode)
		if x == invalid || y == invalid {
			return invalid, invalid
		}
		diverges = x == bodyNever || y == bodyNever
		if x == bodyNever {
			x = y
		}
		if y != bodyNever && !types.Identical(x, y) {
			c.report("TYPE.0001", args[1].Sp, fmt.Sprintf("expected %s, found %s", x, y))
			return invalid, invalid
		}
		params[0], params[1] = types.Param{Type: x, Mode: mode}, types.Param{Type: x, Mode: mode}
		switch {
		case name == "assert_eq":
			equality := bodyEquality(x, make(map[*types.TypeName]bool))
			domain(x, equality, "assert_eq requires an equality type")
			if equality {
				c.comparedResults(args[0].X, args[1].X)
			}
			result = bodyUnit
		case optionResult(name):
			domain(x, types.IsInteger(x), name+" requires integer operands")
			result = &types.Option{Elem: x}
		default:
			domain(x, types.IsInteger(x), name+" requires integer operands")
			result = x
		}
	case "wrapping_neg", "saturating_neg", "checked_neg": // E17
		x := infer(0, integerContext(name, want), syntax.NoMode)
		domain(x, types.IsInteger(x) && types.IsSigned(x), name+" requires a signed integer operand")
		result = x
		if optionResult(name) {
			result = &types.Option{Elem: x}
		}
	case "rotate_left", "rotate_right", "swap_bytes": // E22
		x := infer(0, integerContext(name, want), syntax.NoMode)
		if name != "swap_bytes" {
			get(1, bodySize, syntax.NoMode)
		}
		domain(x, types.IsInteger(x), name+" requires an integer operand")
		result = x
	case "count_ones", "leading_zeros", "trailing_zeros": // E22
		x := infer(0, nil, syntax.NoMode)
		domain(x, types.IsInteger(x), name+" requires an integer operand")
		result = bodySize
	case "equal_elements": // E26–E28, K8
		elem := sliceElem(0, sequence(get(0, nil, syntax.Read))) // O17
		var other types.Type = invalid
		if elem != invalid {
			other = &types.Slice{Elem: elem}
		}
		get(1, other, syntax.Read)
		params[0].Type = other
		domain(elem, elem == invalid || bodyEquality(elem, make(map[*types.TypeName]bool)), "equal_elements requires an equality element type")
		result = bodyBool
	case "fill": // O1, K9
		elem := sliceElem(0, write(0, nil))
		if elem != invalid {
			params[0].Type = &types.Slice{Elem: elem}
		}
		get(1, elem, syntax.NoMode)
		domain(elem, elem == invalid || bodyCopies(elem), "fill requires an implicitly copying element type")
		result = bodyUnit
	case "copy": // O2–O3
		x := infer(0, want, syntax.Read)
		if x != invalid && x != bodyNever && !duplicable(x, make(map[*types.TypeName]bool)) {
			// O2, Q2 (T162): OWN.0006 is the specific row; TYPE.0027
			// applies only absent one.
			c.report("OWN.0006", sp, "copy would duplicate a nonduplicable component or a pending obligation")
			bad = true
		}
		result = x
	case "alloc_bytes", "copy_bytes": // O27, O30, K10, G19
		get(0, nominalType("Allocator"), syntax.Read)
		if name == "alloc_bytes" {
			get(1, bodySize, syntax.NoMode)
			get(2, types.Typ[types.U8], syntax.NoMode)
		} else {
			get(1, bytes, syntax.Read)
		}
		err := c.mod.Scope.Parent.Lookup("AllocError").(*TypeObj).Named
		result = &types.Result{Ok: nominalType("Buffer"), Err: err}
	case "drop": // F2, K11: any owned value; one without cleanup needs no release.
		get(0, nil, syntax.NoMode)
		result = bodyUnit
	case "unreachable": // E10–E11
		result = bodyNever
	case "atomic_u32": // H14
		get(0, types.Typ[types.U32], syntax.NoMode)
		result = atomicType()
	case "atomic_load", "atomic_store", "atomic_fetch_add": // H14–H16, K16, K17
		get(0, atomicType(), syntax.Read)
		order := 1
		result = types.Typ[types.U32]
		if name != "atomic_load" {
			get(1, types.Typ[types.U32], syntax.NoMode)
			order = 2
		}
		if name == "atomic_store" {
			result = bodyUnit
		}
		ordering := c.mod.Scope.Parent.Lookup("AtomicOrdering").(*TypeObj).Named
		if got := get(order, ordering, syntax.NoMode); got != invalid && got != bodyNever {
			c.atomicOrder(name, args[order].X)
		}
	case "len": // B2
		t := sequence(get(0, nil, syntax.Read))
		domain(t, indexElem(t) != nil || t == types.Typ[types.Text] || t == nominalType("Buffer"), "len requires a sequence or view")
		result = bodySize
	case "validate_utf8": // T14, K7
		get(0, bytes, syntax.Read)
		result = &types.Option{Elem: &types.View{Seq: types.Typ[types.Text], Origin: c.origin(args[0].X)}}
	case "equal_text": // E26, K8
		get(0, types.Typ[types.Text], syntax.Read)
		get(1, types.Typ[types.Text], syntax.Read)
		result = bodyBool
	case "checked_slice": // B7
		source := get(0, nil, syntax.Read)
		get(1, bodySize, syntax.NoMode)
		get(2, bodySize, syntax.NoMode)
		seq := sequence(source)
		var r types.Type
		switch {
		case seq == types.Typ[types.Text]:
			r = seq
		case indexElem(seq) != nil:
			r = &types.Slice{Elem: indexElem(seq)}
		default:
			r = invalid
			if seq != invalid && seq != bodyNever {
				c.report("TYPE.0009", args[0].Sp, "checked_slice requires an array, slice, Text, or view of one")
				bad = true
			}
		}
		result = &types.Option{Elem: &types.View{Seq: r, Origin: c.origin(args[0].X)}}
	case "assert": // E10–E11
		get(0, bodyBool, syntax.NoMode)
		result = bodyUnit
	case "raw_read_bytes": // A29
		get(0, &types.RawPtr{Elem: types.Typ[types.U8]}, syntax.NoMode)
		get(1, bodySize, syntax.NoMode)
		result = &types.View{Seq: bytes, Origin: c.origin(args[0].X)}
	case "raw_data": // A30, K13
		t := get(0, nil, syntax.NoMode)
		v, view := t.(*types.View)
		var elem types.Type = invalid
		if view {
			elem = indexElem(v.Seq)
			if v.Seq == types.Typ[types.Text] || v.Seq == nominalType("Buffer") {
				elem = types.Typ[types.U8]
			}
		}
		domain(t, view && elem != nil, "raw_data requires a view of contiguous storage")
		result = &types.RawPtr{Elem: elem}
	case "raw_store": // A19, K14
		t := get(0, nil, syntax.NoMode)
		p, ptr := t.(*types.RawPtr)
		var elem types.Type = invalid
		if ptr {
			elem = p.Elem
		}
		domain(t, ptr && rawStoreType(elem), "raw_store requires a pointer to an ABI scalar or pointer")
		get(1, elem, syntax.NoMode)
		result = bodyUnit
	}
	if bad {
		return invalid, invalid
	}
	f := &types.Func{Params: params, Result: result}
	if diverges {
		return f, bodyNever
	}
	return f, result
}

func rawStoreType(t types.Type) bool {
	if _, ok := t.(*types.RawPtr); ok {
		return true
	}
	return types.IsInteger(t) || t == types.Typ[types.F32] || t == types.Typ[types.F64]
}

// T5: the source's minimum and maximum suffice for an integer interval.
func (c *bodyChecker) conversionFits(src, dst types.Type) bool {
	if !types.IsInteger(src) || !types.IsInteger(dst) {
		return false
	}
	width := c.intWidth(src)
	min := new(big.Int)
	if types.IsSigned(src) {
		width--
		min.Lsh(big.NewInt(1), uint(width))
		min.Neg(min)
	}
	max := new(big.Int).Lsh(big.NewInt(1), uint(width))
	max.Sub(max, big.NewInt(1))
	return lit.IntFits(min, false, dst.String(), c.ptrBits) && lit.IntFits(max, false, dst.String(), c.ptrBits)
}

func (c *bodyChecker) origin(e syntax.Expr) types.Origin {
	view, isView := c.info.Types[e].(*types.View)
	if isView && view.Origin.Kind != types.NoOrigin {
		return view.Origin
	}
	switch e := e.(type) {
	case *syntax.PathExpr:
		switch o := c.use(e.Path).(type) {
		case *Param:
			if isView || o.Mode == syntax.Read || o.Mode == syntax.Write {
				return types.Origin{Kind: types.ParamOrigin, Name: o.Name()}
			}
		case *Const:
			return types.Origin{Kind: types.StaticOrigin}
		}
	case *syntax.ParenExpr:
		return c.origin(e.X)
	case *syntax.IndexExpr:
		return c.origin(e.X)
	case *syntax.SelectExpr:
		return c.origin(e.X) // O13: a field is part of its root's storage
	case *syntax.CallExpr:
		if p := bodyPath(e.Fun); p != nil {
			if b, ok := c.use(p).(*Builtin); ok && b.Name() == "raw_data" && len(e.Args) == 1 {
				return c.origin(e.Args[0].X)
			}
		}
	}
	return types.Origin{}
}

func mapBodyOrigins(t types.Type, mapOrigin func(types.Origin) types.Origin) types.Type {
	switch t := t.(type) {
	case *types.View:
		return &types.View{Seq: t.Seq, Origin: mapOrigin(t.Origin)}
	case *types.Option:
		return &types.Option{Elem: mapBodyOrigins(t.Elem, mapOrigin)}
	case *types.Result:
		return &types.Result{Ok: mapBodyOrigins(t.Ok, mapOrigin), Err: mapBodyOrigins(t.Err, mapOrigin)}
	case *types.Array:
		return &types.Array{Elem: mapBodyOrigins(t.Elem, mapOrigin), Len: t.Len}
	}
	return t
}

// mergeBodyOrigins joins the origins of two compatible types. An invalid
// part, already reported, is compatible with any type and merges as x.
func mergeBodyOrigins(x, y types.Type) types.Type {
	switch x := x.(type) {
	case *types.View:
		v, ok := y.(*types.View)
		if !ok {
			return x
		}
		origin, other := x.Origin, v.Origin
		switch {
		case origin == other || other.Kind == types.StaticOrigin:
		case origin.Kind == types.StaticOrigin:
			origin = other
		default:
			origin = types.Origin{}
		}
		return &types.View{Seq: x.Seq, Origin: origin}
	case *types.Option:
		if o, ok := y.(*types.Option); ok {
			return &types.Option{Elem: mergeBodyOrigins(x.Elem, o.Elem)}
		}
	case *types.Result:
		if r, ok := y.(*types.Result); ok {
			return &types.Result{Ok: mergeBodyOrigins(x.Ok, r.Ok), Err: mergeBodyOrigins(x.Err, r.Err)}
		}
	case *types.Array:
		if a, ok := y.(*types.Array); ok {
			return &types.Array{Elem: mergeBodyOrigins(x.Elem, a.Elem), Len: x.Len}
		}
	}
	return x
}
