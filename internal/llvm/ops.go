package llvm

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/types"
)

// I7, I16: lower each operation in IR order; checked operations introduce
// control flow before any later operation in the block.
func (e *emitter) operation(op *ir.Op) {
	var result, typ string
	if hasValue(op.Result) {
		result = valueName(op.Result)
		typ = e.storageType(op.Result.Type)
	}
	switch op.Kind {
	case ir.Const:
		if result == "" {
			break
		}
		if _, view := op.Result.Type.(*types.View); view {
			e.text(result, op.Lit) // T14, B1: a text literal
		} else {
			e.constant(result, typ, op.Lit)
		}
	case ir.Add, ir.Sub, ir.Mul, ir.Neg:
		if isFloat(op.Result.Type) {
			e.floatArithmetic(op, result, typ)
		} else {
			e.checkedArithmetic(op, result, typ)
		}
	case ir.Div, ir.Rem:
		if isFloat(op.Result.Type) {
			e.floatArithmetic(op, result, typ)
		} else if op.Kind == ir.Rem && types.IsSigned(op.Result.Type) {
			e.signedRemainder(op, result, typ)
		} else {
			e.division(op, result, typ)
		}
	case ir.Shl, ir.Shr:
		e.shift(op, result, typ)
	case ir.BitAnd, ir.BitOr, ir.BitXor:
		inst := [...]string{"and", "or", "xor"}[op.Kind-ir.BitAnd]
		e.emitValue(result, "%s %s %s, %s", inst, typ, valueName(op.Args[0]), valueName(op.Args[1]))
	case ir.Not:
		e.emitValue(result, "xor %s %s, -1", typ, valueName(op.Args[0]))
	case ir.Eq, ir.Ne, ir.Lt, ir.Le, ir.Gt, ir.Ge:
		e.compare(op, result)
	case ir.Convert:
		arg := op.Args[0]
		e.emitValue(result, "%s", resizeInteger(valueName(arg), integerWidth(arg.Type), integerWidth(op.Result.Type), types.IsSigned(arg.Type)))
	case ir.Call:
		e.call(op, result)
	case ir.FuncAddr:
		e.functionAddress(op, result)
	case ir.CallIndirect:
		e.callIndirect(op, result)
	case ir.Release:
		e.release(op.Args[0].Type, valueName(op.Args[0]))
	case ir.Intrinsic:
		e.intrinsic(op, result, typ)
	case ir.MakeVariant:
		e.makeVariant(op, result, typ)
	case ir.VariantTag:
		arg := op.Args[0]
		tag := valueName(arg)
		if !fieldlessVariant(arg.Type) {
			tag = e.project("", arg.Type, tag, types.Typ[types.U8], 0)
		}
		e.emitValue(result, "zext i8 %s to i64", tag)
	case ir.VariantPayload:
		if result != "" {
			arg := op.Args[0]
			position := 0
			if len(op.Fields) > 0 {
				position = op.Fields[0]
			}
			e.project(result, arg.Type, valueName(arg), op.Result.Type, payloadField(arg.Type, op.Variant, position))
		}
	case ir.MakeArray:
		e.makeArray(op, result, typ)
	case ir.Load:
		if result != "" {
			e.loadValue(result, op.Result.Type, slotName(op.Slot))
		}
	case ir.Store:
		arg := op.Args[0]
		if hasValue(arg) {
			e.storeValue(arg.Type, valueName(arg), slotName(op.Slot))
		}
	case ir.SlotView:
		e.slotView(op, result)
	case ir.ViewLen, ir.SplitLen:
		e.length(op, result)
	case ir.ViewIndex:
		e.viewIndex(op, result, typ)
	case ir.MakeStruct:
		e.makeAggregate(op, result, typ)
	case ir.Field:
		if result != "" {
			arg := op.Args[0]
			e.project(result, arg.Type, valueName(arg), op.Result.Type, op.Fields...)
		}
	case ir.StoreField:
		e.storeField(op)
	case ir.SlotAddr:
		e.emitValue(result, "getelementptr inbounds %s, ptr %s, i32 0", e.storageType(op.Slot.Type), slotName(op.Slot))
	case ir.FieldAddr:
		e.fieldAddr(op, result)
	case ir.ElemAddr:
		e.elemAddr(op, result)
	case ir.SplitPart:
		e.splitPart(op, result)
	case ir.ThreadReserve, ir.ThreadReady, ir.ThreadStart, ir.ThreadJoin:
		e.thread(op, result)
	case ir.LoadAddr:
		if result != "" {
			e.loadValue(result, op.Result.Type, valueName(op.Args[0]))
		}
	case ir.StoreAddr:
		if arg := op.Args[1]; hasValue(arg) {
			e.storeValue(arg.Type, valueName(arg), valueName(op.Args[0]))
		}
	default:
		e.fail("unsupported LLVM operation %d", op.Kind)
	}
}

func (e *emitter) constant(result, typ, lit string) {
	if typ == "float" || typ == "double" {
		// T3, Y5: the lowering rounded the literal to the type, so its
		// binary64 bits are an exact LLVM constant of either type.
		bits, ok := floatBits(lit)
		if !ok {
			e.fail("invalid float literal %q", lit)
			return
		}
		e.emitValue(result, "freeze %s %s", typ, bits)
		return
	}
	if typ == "i1" {
		if lit != "true" && lit != "false" {
			e.fail("invalid boolean literal %q", lit)
			return
		}
	} else {
		n, ok := new(big.Int).SetString(lit, 0)
		if !ok {
			e.fail("invalid integer literal %q", lit)
			return
		}
		lit = n.String()
	}
	e.emitValue(result, "freeze %s %s", typ, lit)
}

// isFloat reports f32 or f64 (T3).
func isFloat(t types.Type) bool {
	return t == types.Typ[types.F32] || t == types.Typ[types.F64]
}

// T3, E23, I16: IEEE operations in the default environment, without
// fast-math flags, so LLVM neither traps, contracts a multiply into a
// later add, nor reassociates.
func (e *emitter) floatArithmetic(op *ir.Op, result, typ string) {
	if op.Kind == ir.Neg {
		e.emitValue(result, "fneg %s %s", typ, valueName(op.Args[0]))
		return
	}
	inst := map[ir.OpKind]string{ir.Add: "fadd", ir.Sub: "fsub", ir.Mul: "fmul", ir.Div: "fdiv"}[op.Kind]
	if inst == "" {
		e.fail("unsupported float operation %d", op.Kind)
		return
	}
	e.emitValue(result, "%s %s %s, %s", inst, typ, valueName(op.Args[0]), valueName(op.Args[1]))
}

func (e *emitter) checkedArithmetic(op *ir.Op, result, typ string) {
	var inst, lhs, rhs string
	if op.Kind == ir.Neg {
		inst, lhs, rhs = "sub", "0", valueName(op.Args[0])
	} else {
		inst = [...]string{"add", "sub", "mul"}[op.Kind-ir.Add]
		lhs, rhs = valueName(op.Args[0]), valueName(op.Args[1])
	}
	pair, checked := e.overflowArithmetic(inst, typ, lhs, rhs, types.IsSigned(op.Result.Type))
	overflow := e.temp("extractvalue %s %s, 1", pair, checked)
	e.check(overflow, "integer_overflow", op.Site)
	e.emitValue(result, "extractvalue %s %s, 0", pair, checked)
}

// E16-E17: share the overflow computation for trapping and fallible arithmetic.
func (e *emitter) overflowArithmetic(inst, typ, lhs, rhs string, signed bool) (string, string) {
	sign := "u"
	if signed {
		sign = "s"
	}
	name := "llvm." + sign + inst + ".with.overflow." + typ
	pair := "{ " + typ + ", i1 }"
	e.intrinsics[name] = fmt.Sprintf("declare %s @%s(%s, %s)\n", pair, name, typ, typ)
	checked := e.temp("call %s @%s(%s %s, %s %s)", pair, name, typ, lhs, typ, rhs)
	return pair, checked
}

func (e *emitter) division(op *ir.Op, result, typ string) {
	lhs, rhs := valueName(op.Args[0]), valueName(op.Args[1])
	zero := e.temp("icmp eq %s %s, 0", typ, rhs)
	e.check(zero, "zero_divisor", op.Site)
	sign := "u"
	if types.IsSigned(op.Result.Type) {
		sign = "s"
		minValue := int64(-1) << (integerWidth(op.Result.Type) - 1)
		min := e.temp("icmp eq %s %s, %d", typ, lhs, minValue)
		minusOne := e.temp("icmp eq %s %s, -1", typ, rhs)
		overflow := e.temp("and i1 %s, %s", min, minusOne)
		e.check(overflow, "integer_overflow", op.Site)
	}
	inst := "div"
	if op.Kind == ir.Rem {
		inst = "rem"
	}
	e.emitValue(result, "%s%s %s %s, %s", sign, inst, typ, lhs, rhs)
}

// E18: MIN % -1 yields zero. A divisor of -1 always leaves remainder zero,
// so it is replaced by 1 and srem never sees the overflowing pair.
func (e *emitter) signedRemainder(op *ir.Op, result, typ string) {
	lhs, rhs := valueName(op.Args[0]), valueName(op.Args[1])
	zero := e.temp("icmp eq %s %s, 0", typ, rhs)
	e.check(zero, "zero_divisor", op.Site)
	minusOne := e.temp("icmp eq %s %s, -1", typ, rhs)
	divisor := e.temp("select i1 %s, %s 1, %s %s", minusOne, typ, typ, rhs)
	e.emitValue(result, "srem %s %s, %s", typ, lhs, divisor)
}

func (e *emitter) shift(op *ir.Op, result, typ string) {
	lhs, count := op.Args[0], op.Args[1]
	width, countWidth := integerWidth(lhs.Type), integerWidth(count.Type)
	bad := e.temp("icmp uge %s %s, %d", e.storageType(count.Type), valueName(count), width)
	e.check(bad, "invalid_shift_count", op.Site)
	shift := valueName(count)
	if countWidth != width {
		shift = e.temp("%s", resizeInteger(shift, countWidth, width, false))
	}
	inst := "shl"
	if op.Kind == ir.Shr {
		inst = "lshr"
		if types.IsSigned(lhs.Type) {
			inst = "ashr"
		}
	}
	e.emitValue(result, "%s %s %s, %s", inst, typ, valueName(lhs), shift)
}

func (e *emitter) compare(op *ir.Op, result string) {
	lhs, rhs := op.Args[0], op.Args[1]
	pred := [...]string{"eq", "ne", "lt", "le", "gt", "ge"}[op.Kind-ir.Eq]
	if isFloat(lhs.Type) {
		// E24: ordered predicates are false on NaN and only != is
		// unordered; +0 and -0 compare equal.
		if op.Kind == ir.Ne {
			pred = "une"
		} else {
			pred = "o" + pred
		}
		e.emitValue(result, "fcmp %s %s %s, %s", pred, e.storageType(lhs.Type), valueName(lhs), valueName(rhs))
		return
	}
	if op.Kind != ir.Eq && op.Kind != ir.Ne {
		sign := "u"
		if types.IsSigned(lhs.Type) {
			sign = "s"
		}
		pred = sign + pred
	}
	e.emitValue(result, "icmp %s %s %s, %s", pred, e.storageType(lhs.Type), valueName(lhs), valueName(rhs))
}

func resizeInteger(value string, from, to int, signed bool) string {
	if from == to {
		return fmt.Sprintf("or i%d %s, 0", from, value)
	}
	inst := "trunc"
	if from < to {
		inst = "zext"
		if signed {
			inst = "sext"
		}
	}
	return fmt.Sprintf("%s i%d %s to i%d", inst, from, value, to)
}

// I17, A18-A20: reproduce the callee's ABI attributes at the call site.
func (e *emitter) call(op *ir.Op, result string) {
	fn := e.funcs[op.Callee]
	if fn == nil {
		e.fail("unknown callee %q", op.Callee)
		return
	}
	if cABI(fn) {
		params := make([]types.Type, len(fn.Params))
		for i, p := range fn.Params {
			params[i] = p.Type
		}
		e.cCall(symbol(fn), params, fn.Result, op.Args, result)
		return
	}
	e.pertCall(symbol(fn), fn.Result, op.Args, result)
}

// I17: Pert calls use the same lowered argument representations for direct
// calls and calls through a Pert function value.
func (e *emitter) pertCall(target string, resultType types.Type, operands []*ir.Value, result string) {
	var args []string
	ret := "void"
	if check.LargeArray(resultType) {
		out := result
		if out == "" {
			out = e.entryAlloca(e.storageType(resultType))
		} else {
			e.valueStorage(out, resultType)
		}
		args = append(args, e.largeResult(resultType)+" "+out)
		result = ""
	} else if resultType != nil && !unit(resultType) && resultType != types.Typ[types.Never] { // T24
		ret = e.storageType(resultType)
	}
	for _, arg := range operands {
		if hasValue(arg) {
			// O8: a value argument is already a snapshot. The callee
			// copies it into its own slot if it needs an addressable place.
			args = append(args, e.valueType(arg.Type)+" "+valueName(arg))
		}
	}
	call := fmt.Sprintf("call %s %s(%s)", ret, target, strings.Join(args, ", "))
	if result == "" {
		e.line("%s", call)
	} else {
		e.emitValue(result, "%s", call)
	}
}

// payloadField is the aggregate index of payload position of variant
// (T20): after the tag, Result has one field per variant, and an enum one
// field per payload of each variant in declared order.
func payloadField(t types.Type, variant, position int) int {
	switch t := t.(type) {
	case *types.Result:
		return 1 + variant
	case *types.Named:
		field := 1
		for _, v := range t.Obj.Variants[:variant] {
			field += len(v.Payloads)
		}
		return field + position
	}
	return 1
}

func fieldlessVariant(t types.Type) bool {
	named, ok := t.(*types.Named)
	if !ok || named.Obj.Kind != types.EnumType {
		return false
	}
	for _, v := range named.Obj.Variants {
		if v.Payload != nil {
			return false
		}
	}
	return true
}

func (e *emitter) makeVariant(op *ir.Op, result, typ string) {
	tag := strconv.Itoa(op.Variant)
	if check.LargeArray(op.Result.Type) {
		t := op.Result.Type
		e.valueStorage(result, t)
		e.line("store i8 %s, ptr %s", tag, e.memberAddress(t, result, []int{0}))
		for i, arg := range op.Args {
			if hasValue(arg) {
				dst := e.memberAddress(t, result, []int{payloadField(t, op.Variant, i)})
				e.storeValue(arg.Type, valueName(arg), dst)
			}
		}
		return
	}
	if fieldlessVariant(op.Result.Type) {
		e.emitValue(result, "freeze i8 %s", tag)
		return
	}
	aggregate := "undef"
	insert := "i8 " + tag
	field := 0
	for j, arg := range op.Args {
		if !hasValue(arg) {
			continue
		}
		aggregate = e.temp("insertvalue %s %s, %s, %d", typ, aggregate, insert, field)
		insert = e.storageType(arg.Type) + " " + valueName(arg)
		field = payloadField(op.Result.Type, op.Variant, j)
	}
	e.emitValue(result, "insertvalue %s %s, %s, %d", typ, aggregate, insert, field)
}

func fieldIndices(fields []int) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = strconv.Itoa(f)
	}
	return strings.Join(parts, ", ")
}

// T15: insert each field with a value; a unit field has none.
func (e *emitter) makeAggregate(op *ir.Op, result, typ string) {
	if check.LargeArray(op.Result.Type) {
		e.valueStorage(result, op.Result.Type)
		for i, arg := range op.Args {
			if hasValue(arg) {
				dst := e.memberAddress(op.Result.Type, result, []int{i})
				e.storeValue(arg.Type, valueName(arg), dst)
			}
		}
		return
	}
	aggregate := "undef"
	var last int
	for i, arg := range op.Args {
		if hasValue(arg) {
			last = i + 1
		}
	}
	if last == 0 {
		e.emitValue(result, "freeze %s zeroinitializer", typ)
		return
	}
	for i, arg := range op.Args[:last] {
		if !hasValue(arg) {
			continue
		}
		insert := fmt.Sprintf("insertvalue %s %s, %s %s, %d", typ, aggregate, e.storageType(arg.Type), valueName(arg), i)
		if i == last-1 {
			e.emitValue(result, "%s", insert)
		} else {
			aggregate = e.temp("%s", insert)
		}
	}
}

func (e *emitter) storeField(op *ir.Op) {
	arg := op.Args[0]
	if !hasValue(arg) {
		return
	}
	ptr := e.memberAddress(op.Slot.Type, slotName(op.Slot), op.Fields)
	e.storeValue(arg.Type, valueName(arg), ptr)
}

func (e *emitter) makeArray(op *ir.Op, result, typ string) {
	if check.LargeArray(op.Result.Type) {
		e.makeAggregate(op, result, typ)
		return
	}
	if len(op.Args) == 0 || !hasValue(op.Args[0]) {
		e.emitValue(result, "freeze %s zeroinitializer", typ)
		return
	}
	array := "undef"
	for i, arg := range op.Args {
		elem := e.storageType(arg.Type)
		if i == len(op.Args)-1 {
			e.emitValue(result, "insertvalue %s %s, %s %s, %d", typ, array, elem, valueName(arg), i)
		} else {
			array = e.temp("insertvalue %s %s, %s %s, %d", typ, array, elem, valueName(arg), i)
		}
	}
}

func (e *emitter) slotView(op *ir.Op, result string) {
	var array *types.Array
	var base string
	if op.Slot != nil {
		array, _ = op.Slot.Type.(*types.Array)
		base = slotName(op.Slot)
	} else if len(op.Args) == 1 {
		// O18: the whole-array place a[..] reached through a write place.
		if p, ok := op.Args[0].Type.(*types.RawPtr); ok {
			array, _ = p.Elem.(*types.Array)
		}
		base = valueName(op.Args[0])
	}
	if array == nil {
		e.fail("SlotView requires an array slot or array pointer")
		return
	}
	ptr := e.temp("getelementptr inbounds %s, ptr %s, i64 0, i64 0", e.storageType(array), base)
	withPtr := e.temp("insertvalue %s undef, ptr %s, 0", viewType, ptr)
	e.emitValue(result, "insertvalue %s %s, i64 %d, 1", viewType, withPtr, array.Len)
}

// O10, O14: the address of a field of a write place.
func (e *emitter) fieldAddr(op *ir.Op, result string) {
	p, ok := op.Args[0].Type.(*types.RawPtr)
	if !ok {
		e.fail("FieldAddr requires a pointer operand")
		return
	}
	indices := make([]string, len(op.Fields))
	for i, f := range op.Fields {
		indices[i] = ", i32 " + strconv.Itoa(f)
	}
	e.emitValue(result, "getelementptr inbounds %s, ptr %s, i32 0%s", e.storageType(p.Elem), valueName(op.Args[0]), strings.Join(indices, ""))
}

// O10, E9: the address of an element of a write place, after the same
// bounds check as ViewIndex.
func (e *emitter) elemAddr(op *ir.Op, result string) {
	seq, index := op.Args[0], valueName(op.Args[1])
	var length, data, elem string
	switch t := seq.Type.(type) {
	case *types.RawPtr:
		array, ok := t.Elem.(*types.Array)
		if !ok {
			e.fail("ElemAddr requires an array pointer")
			return
		}
		length, data, elem = strconv.FormatUint(array.Len, 10), valueName(seq), e.storageType(array.Elem)
	case *types.View, *types.Slice:
		length = e.temp("extractvalue %s %s, 1", viewType, valueName(seq))
		data = e.temp("extractvalue %s %s, 0", viewType, valueName(seq))
		elem = e.storageType(op.Result.Type.(*types.RawPtr).Elem)
	default:
		e.fail("ElemAddr requires a view or array pointer, found %v", seq.Type)
		return
	}
	outOfBounds := e.temp("icmp uge i64 %s, %s", index, length)
	e.check(outOfBounds, "index_out_of_bounds", op.Site)
	e.emitValue(result, "getelementptr inbounds %s, ptr %s, i64 %s", elem, data, index)
}

func (e *emitter) length(op *ir.Op, result string) {
	arg := op.Args[0]
	if check.IsBuffer(arg.Type) {
		e.emitValue(result, "extractvalue %s %s, 1", bufferType, valueName(arg))
		return
	}
	switch typ := arg.Type.(type) {
	case *types.Array:
		e.emitValue(result, "freeze i64 %d", typ.Len)
	case *types.View, *types.Slice:
		e.emitValue(result, "extractvalue %s %s, 1", viewType, valueName(arg))
	default:
		e.fail("unsupported len operand type %v", arg.Type)
	}
}

func (e *emitter) viewIndex(op *ir.Op, result, typ string) {
	view, index := valueName(op.Args[0]), valueName(op.Args[1])
	length := e.temp("extractvalue %s %s, 1", viewType, view)
	outOfBounds := e.temp("icmp uge i64 %s, %s", index, length)
	e.check(outOfBounds, "index_out_of_bounds", op.Site)
	if result != "" {
		data := e.temp("extractvalue %s %s, 0", viewType, view)
		ptr := e.temp("getelementptr inbounds %s, ptr %s, i64 %s", typ, data, index)
		e.loadValue(result, op.Result.Type, ptr)
	}
}

// floatBits renders a float value as the LLVM hexadecimal constant of its
// binary64 bits, exact for either float type (T3, Y5). NaN takes the one
// quiet NaN both types represent: no payload is guaranteed (E23, I22).
func floatBits(lit string) (string, bool) {
	v, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		return "", false
	}
	if math.IsNaN(v) {
		return "0x7FF8000000000000", true
	}
	return fmt.Sprintf("0x%016X", math.Float64bits(v)), true
}
