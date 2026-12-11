package llvm

import (
	"fmt"

	"pert/internal/ir"
	"pert/internal/types"
)

func (e *emitter) intrinsic(op *ir.Op, result, typ string) {
	switch op.Callee {
	case "alloc_bytes", "copy_bytes":
		e.allocateBuffer(op, result, typ)
	case "buffer_bytes":
		e.bufferBytes(op, result)
	case "load_be", "load_le":
		e.loadBE(op, result, typ)
	case "store_be", "store_le":
		e.store(op, result, typ)
	case "convert":
		// T5: the checker has proved the conversion preserves every value.
		arg := op.Args[0]
		e.emitValue(result, "%s", resizeInteger(valueName(arg), integerWidth(arg.Type), integerWidth(op.TypeArgs[0]), types.IsSigned(arg.Type)))
	case "checked_add", "checked_sub", "checked_mul", "checked_neg":
		e.checkedAdd(op, result, typ)
	case "checked_int":
		e.checkedInt(op, result, typ)
	case "to_float":
		e.toFloat(op, result, typ)
	case "trunc_int":
		e.truncInt(op, result, typ)
	case "low_bits":
		// T6: the checker has proved the destination is narrower.
		arg := op.Args[0]
		e.emitValue(result, "%s", resizeInteger(valueName(arg), integerWidth(arg.Type), integerWidth(op.TypeArgs[0]), false))
	case "wrapping_add", "wrapping_sub", "wrapping_mul", "wrapping_neg":
		e.wrapping(op, result, typ)
	case "saturating_add", "saturating_sub", "saturating_mul", "saturating_neg":
		e.saturating(op, result, typ)
	case "checked_div", "checked_rem":
		e.checkedDivision(op, result, typ)
	case "rotate_left", "rotate_right", "swap_bytes", "count_ones", "leading_zeros", "trailing_zeros":
		e.bits(op, result)
	case "equal_elements", "equal_text": // K8: text compares its UTF-8 bytes
		e.equalElements(op, result)
	case "validate_utf8":
		e.validateUTF8(op, result, typ)
	case "fill":
		e.fill(op)
	case "checked_slice":
		e.checkedSlice(op, result, typ)
	case "len":
		e.length(op, result)
	case "assert":
		// E10-E11: retain the individual assertion site on the trap path.
		failed := e.temp("xor i1 %s, true", valueName(op.Args[0]))
		e.check(failed, "assert_failed", op.Site)
	case "assert_eq":
		e.assertEqual(op)
	case "raw_read_bytes":
		// B9, A29, K15: construct the view without inspecting or offsetting p.
		ptr := e.temp("insertvalue %s undef, ptr %s, 0", typ, valueName(op.Args[0]))
		e.emitValue(result, "insertvalue %s %s, i64 %s, 1", typ, ptr, valueName(op.Args[1]))
	case "raw_data":
		// B9, A30, K13: the view already holds the start pointer.
		e.emitValue(result, "extractvalue %s %s, 0", viewType, valueName(op.Args[0]))
	case "raw_store":
		// B9, A28, K14: the caller supplies valid aligned storage.
		ptr, value := op.Args[0], op.Args[1]
		e.line("store %s %s, ptr %s", e.storageType(value.Type), valueName(value), valueName(ptr))
	case "atomic_u32", "atomic_load", "atomic_store", "atomic_fetch_add":
		e.atomic(op, result)
	default:
		e.fail("unsupported intrinsic %q", op.Callee)
	}
}

// H16: the C++20 orderings in the LLVM memory model.
var llvmOrderings = map[string]string{
	"Relaxed": "monotonic", "Acquire": "acquire", "Release": "release",
	"AcqRel": "acq_rel", "SeqCst": "seq_cst",
}

// H14, H16, K17: the cell's u32 representation is accessed only by
// atomic instructions; fetch_add returns the previous value and wraps.
func (e *emitter) atomic(op *ir.Op, result string) {
	if op.Callee == "atomic_u32" {
		e.emitValue(result, "freeze i32 %s", valueName(op.Args[0]))
		return
	}
	order, ok := llvmOrderings[op.Lit]
	if !ok {
		e.fail("atomic ordering %q", op.Lit)
		return
	}
	cell := valueName(op.Args[0])
	switch op.Callee {
	case "atomic_load":
		e.emitValue(result, "load atomic i32, ptr %s %s, align 4", cell, order)
	case "atomic_store":
		e.line("store atomic i32 %s, ptr %s %s, align 4", valueName(op.Args[1]), cell, order)
	case "atomic_fetch_add":
		e.emitValue(result, "atomicrmw add ptr %s, i32 %s %s, align 4", cell, valueName(op.Args[1]), order)
	}
}

// E29, B11: check the full range before performing an unaligned load.
func (e *emitter) loadBE(op *ir.Op, result, typ string) {
	word := op.TypeArgs[0]
	wordType, size := e.storageType(word), integerWidth(word)/8
	from, ok, done, ptr := e.byteRange(op.Args[0], op.Args[1], size, "load")
	value := e.temp("load %s, ptr %s, align 1", wordType, ptr)
	if op.Callee == "load_be" {
		value = e.swapBytes(value, wordType, size)
	}
	tag := e.temp("insertvalue %s undef, i8 0, 0", typ)
	loaded := e.temp("insertvalue %s %s, %s %s, 1", typ, tag, wordType, value)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ { i8 1, %s undef, i8 0 }, %%%s ], [ %s, %%%s ]", typ, wordType, from, loaded, ok)
}

// E17: the overflow bit chooses None or Some in the T19 layout.
func (e *emitter) checkedAdd(op *ir.Op, result, typ string) {
	lhs := op.Args[0]
	elem := e.storageType(lhs.Type)
	inst, x, y := e.arithmeticOperands(op)
	pair, checked := e.overflowArithmetic(inst, elem, x, y, types.IsSigned(lhs.Type))
	value := e.temp("extractvalue %s %s, 0", pair, checked)
	overflow := e.temp("extractvalue %s %s, 1", pair, checked)
	tag := e.temp("select i1 %s, i8 0, i8 1", overflow)
	withTag := e.temp("insertvalue %s undef, i8 %s, 0", typ, tag)
	e.emitValue(result, "insertvalue %s %s, %s %s, 1", typ, withTag, elem, value)
}

// T12-T13, B7, K6: slice addressable sequences in units of their elements,
// keeping the original allocation as the backing storage; text offsets are
// bytes, and both must also be UTF-8 boundaries (T14).
func (e *emitter) checkedSlice(op *ir.Op, result, typ string) {
	src := op.Args[0]
	switch src.Type.(type) {
	case *types.View, *types.Slice:
	default:
		e.fail("unsupported checked_slice operand type %v", src.Type)
		return
	}
	view := op.Result.Type.(*types.Option).Elem.(*types.View)
	elem := viewElement(view.Seq)
	if elem == nil {
		e.fail("unsupported checked_slice operand type %v", src.Type)
		return
	}
	start, end := valueName(op.Args[1]), valueName(op.Args[2])
	length := e.temp("extractvalue %s %s, 1", viewType, valueName(src))
	ordered := e.temp("icmp ule i64 %s, %s", start, end)
	inRange := e.temp("icmp ule i64 %s, %s", end, length)
	fits := e.temp("and i1 %s, %s", ordered, inRange)
	some, done := e.freshLabel("slice"), e.freshLabel("sliced")
	from := e.label
	e.line("br i1 %s, label %%%s, label %%%s", fits, some, done)
	e.start(some)
	none := ""
	if view.Seq == types.Typ[types.Text] {
		boundaries, build := e.textBoundaries(valueName(src), start, end), e.freshLabel("slice")
		none = fmt.Sprintf(", [ zeroinitializer, %%%s ]", e.label)
		e.line("br i1 %s, label %%%s, label %%%s", boundaries, build, done)
		e.start(build)
		some = build
	}
	data := e.temp("extractvalue %s %s, 0", viewType, valueName(src))
	ptr := e.temp("getelementptr %s, ptr %s, i64 %s", e.storageType(elem), data, start)
	count := e.temp("sub i64 %s, %s", end, start)
	tag := e.temp("insertvalue %s zeroinitializer, i8 1, 0", typ)
	withPtr := e.temp("insertvalue %s %s, ptr %s, 1, 0", typ, tag, ptr)
	sliced := e.temp("insertvalue %s %s, i64 %s, 1, 1", typ, withPtr, count)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ zeroinitializer, %%%s ]%s, [ %s, %%%s ]", typ, from, none, sliced, some)
}

// E25-E27, X6: use a precomputed predicate for structural equality and
// preserve both original operands on the failure path.
func (e *emitter) assertEqual(op *ir.Op) {
	lhs, rhs := op.Args[0], op.Args[1]
	var failed string
	if len(op.Args) == 3 {
		failed = e.temp("xor i1 %s, true", valueName(op.Args[2]))
	} else {
		if !types.IsInteger(lhs.Type) && !isFloat(lhs.Type) && lhs.Type != types.Typ[types.Bool] &&
			lhs.Type != types.Typ[types.Char] && !fieldlessVariant(lhs.Type) {
			e.fail("unsupported assert_eq operand type %v", lhs.Type)
			return
		}
		failed = e.temp("%s", unequal(lhs.Type, e.storageType(lhs.Type), valueName(lhs), valueName(rhs)))
	}
	e.checkTrap(failed, func() { e.assertionTrap(op) })
}

// unequal is the != of E24 and E25 on two scalars of type t: true on NaN
// for a float, and false for +0 against -0.
func unequal(t types.Type, typ, lhs, rhs string) string {
	if isFloat(t) {
		return fmt.Sprintf("fcmp une %s %s, %s", typ, lhs, rhs)
	}
	return fmt.Sprintf("icmp ne %s %s, %s", typ, lhs, rhs)
}
