package llvm

import (
	"fmt"

	"pert/internal/ir"
	"pert/internal/types"
)

func (e *emitter) intrinsic(op *ir.Op, result, typ string) {
	switch op.Callee {
	case "load_be":
		e.loadBE(op, result, typ)
	case "convert":
		// T5: the checker has proved the conversion preserves every value.
		arg := op.Args[0]
		e.emitValue(result, "%s", resizeInteger(valueName(arg), integerWidth(arg.Type), integerWidth(op.TypeArgs[0]), types.IsSigned(arg.Type)))
	case "checked_add":
		e.checkedAdd(op, result, typ)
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
	default:
		e.fail("unsupported intrinsic %q", op.Callee)
	}
}

// E29, B11: check the full range before performing an unaligned load.
func (e *emitter) loadBE(op *ir.Op, result, typ string) {
	src, at := valueName(op.Args[0]), valueName(op.Args[1])
	word := op.TypeArgs[0]
	wordType, size := e.storageType(word), integerWidth(word)/8
	length := e.temp("extractvalue %s %s, 1", viewType, src)
	enough := e.temp("icmp uge i64 %s, %d", length, size)
	limit := e.temp("sub i64 %s, %d", length, size)
	startFits := e.temp("icmp ule i64 %s, %s", at, limit)
	fits := e.temp("and i1 %s, %s", enough, startFits)
	ok, done := e.freshLabel("load"), e.freshLabel("loaded")
	from := e.label
	e.line("br i1 %s, label %%%s, label %%%s", fits, ok, done)
	e.start(ok)
	data := e.temp("extractvalue %s %s, 0", viewType, src)
	ptr := e.temp("getelementptr inbounds i8, ptr %s, i64 %s", data, at)
	value := e.temp("load %s, ptr %s, align 1", wordType, ptr)
	if size > 1 {
		name := "llvm.bswap." + wordType
		e.intrinsics[name] = fmt.Sprintf("declare %s @%s(%s)\n", wordType, name, wordType)
		value = e.temp("call %s @%s(%s %s)", wordType, name, wordType, value)
	}
	tag := e.temp("insertvalue %s undef, i8 0, 0", typ)
	loaded := e.temp("insertvalue %s %s, %s %s, 1", typ, tag, wordType, value)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ { i8 1, %s undef, i8 0 }, %%%s ], [ %s, %%%s ]", typ, wordType, from, loaded, ok)
}

// E17: the overflow bit chooses None or Some in the T19 layout.
func (e *emitter) checkedAdd(op *ir.Op, result, typ string) {
	lhs, rhs := op.Args[0], op.Args[1]
	elem := e.storageType(lhs.Type)
	pair, checked := e.overflowArithmetic("add", elem, valueName(lhs), valueName(rhs), types.IsSigned(lhs.Type))
	value := e.temp("extractvalue %s %s, 0", pair, checked)
	overflow := e.temp("extractvalue %s %s, 1", pair, checked)
	tag := e.temp("select i1 %s, i8 0, i8 1", overflow)
	withTag := e.temp("insertvalue %s undef, i8 %s, 0", typ, tag)
	e.emitValue(result, "insertvalue %s %s, %s %s, 1", typ, withTag, elem, value)
}

// T12-T13, B7, K6: slice addressable sequences in units of their elements,
// keeping the original allocation as the backing storage.
func (e *emitter) checkedSlice(op *ir.Op, result, typ string) {
	src := op.Args[0]
	switch src.Type.(type) {
	case *types.View, *types.Slice:
	default:
		e.fail("unsupported checked_slice operand type %v", src.Type)
		return
	}
	view := op.Result.Type.(*types.Option).Elem.(*types.View)
	slice, ok := view.Seq.(*types.Slice)
	if !ok {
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
	data := e.temp("extractvalue %s %s, 0", viewType, valueName(src))
	ptr := e.temp("getelementptr %s, ptr %s, i64 %s", e.storageType(slice.Elem), data, start)
	count := e.temp("sub i64 %s, %s", end, start)
	tag := e.temp("insertvalue %s zeroinitializer, i8 1, 0", typ)
	withPtr := e.temp("insertvalue %s %s, ptr %s, 1, 0", typ, tag, ptr)
	sliced := e.temp("insertvalue %s %s, i64 %s, 1, 1", typ, withPtr, count)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ zeroinitializer, %%%s ], [ %s, %%%s ]", typ, from, sliced, some)
}

// E25, X6: the milestone compares integer, bool and fieldless enum values.
func (e *emitter) assertEqual(op *ir.Op) {
	lhs, rhs := op.Args[0], op.Args[1]
	named, isNamed := lhs.Type.(*types.Named)
	if !types.IsInteger(lhs.Type) && lhs.Type != types.Typ[types.Bool] &&
		!(isNamed && named.Obj.Kind == types.EnumType) {
		e.fail("unsupported assert_eq operand type %v", lhs.Type)
		return
	}
	failed := e.temp("icmp ne %s %s, %s", e.storageType(lhs.Type), valueName(lhs), valueName(rhs))
	e.check(failed, "assert_failed", op.Site)
}
