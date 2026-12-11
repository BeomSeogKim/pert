package llvm

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"pert/internal/ir"
	"pert/internal/types"
)

// name reserves a temporary for a value defined later, such as a loop
// counter's next value used by a phi.
func (e *emitter) name() string {
	e.temps++
	return "%t" + strconv.Itoa(e.temps)
}

// declare registers an LLVM intrinsic and returns its name.
func (e *emitter) declare(name, result string, params ...string) string {
	e.intrinsics[name] = fmt.Sprintf("declare %s @%s(%s)\n", result, name, strings.Join(params, ", "))
	return name
}

// arithmeticOperands gives the E17 operation of an arithmetic intrinsic
// and its operands; signed negation is subtraction from zero.
func (e *emitter) arithmeticOperands(op *ir.Op) (inst, lhs, rhs string) {
	_, inst, _ = strings.Cut(op.Callee, "_")
	if inst == "neg" {
		return "sub", "0", valueName(op.Args[0])
	}
	return inst, valueName(op.Args[0]), valueName(op.Args[1])
}

// E17: wrapping arithmetic reduces modulo 2^width, which is LLVM's
// arithmetic without the no-wrap flags.
func (e *emitter) wrapping(op *ir.Op, result, typ string) {
	inst, lhs, rhs := e.arithmeticOperands(op)
	e.emitValue(result, "%s %s %s, %s", inst, typ, lhs, rhs)
}

// E17: saturating arithmetic clamps to the representable interval. LLVM
// has saturating add and sub; a product that overflows is clamped by the
// operands' signs.
func (e *emitter) saturating(op *ir.Op, result, typ string) {
	inst, lhs, rhs := e.arithmeticOperands(op)
	sign := "u"
	if types.IsSigned(op.Args[0].Type) {
		sign = "s"
	}
	if inst != "mul" {
		name := e.declare("llvm."+sign+inst+".sat."+typ, typ, typ, typ)
		e.emitValue(result, "call %s @%s(%s %s, %s %s)", typ, name, typ, lhs, typ, rhs)
		return
	}
	pair, checked := e.overflowArithmetic("mul", typ, lhs, rhs, sign == "s")
	value := e.temp("extractvalue %s %s, 0", pair, checked)
	overflow := e.temp("extractvalue %s %s, 1", pair, checked)
	bound := "-1"
	if sign == "s" {
		width := integerWidth(op.Args[0].Type)
		negative := e.temp("xor %s %s, %s", typ, lhs, rhs)
		below := e.temp("icmp slt %s %s, 0", typ, negative)
		bound = e.temp("select i1 %s, %s %d, %s %d", below, typ, int64(-1)<<(width-1), typ, uint64(1)<<(width-1)-1)
	}
	e.emitValue(result, "select i1 %s, %s %s, %s %s", overflow, typ, bound, typ, value)
}

// E18-E19: None exactly when the operator would trap: a zero divisor, or
// MIN / -1 for a signed division. MIN % -1 is Some(0). A trapping divisor
// is replaced by 1 first, because LLVM division by it is undefined.
func (e *emitter) checkedDivision(op *ir.Op, result, typ string) {
	lhs, rhs := op.Args[0], op.Args[1]
	elem := e.storageType(lhs.Type)
	x, y := valueName(lhs), valueName(rhs)
	zero := e.temp("icmp eq %s %s, 0", elem, y)
	sign, unsafe, none := "u", zero, zero
	if types.IsSigned(lhs.Type) {
		sign = "s"
		minValue := int64(-1) << (integerWidth(lhs.Type) - 1)
		isMin := e.temp("icmp eq %s %s, %d", elem, x, minValue)
		minusOne := e.temp("icmp eq %s %s, -1", elem, y)
		overflow := e.temp("and i1 %s, %s", isMin, minusOne)
		unsafe = e.temp("or i1 %s, %s", zero, overflow)
		if op.Callee == "checked_div" {
			none = unsafe
		}
	}
	divisor := e.temp("select i1 %s, %s 1, %s %s", unsafe, elem, elem, y)
	_, inst, _ := strings.Cut(op.Callee, "_")
	value := e.temp("%s%s %s %s, %s", sign, inst, elem, x, divisor)
	tag := e.temp("select i1 %s, i8 0, i8 1", none)
	withTag := e.temp("insertvalue %s undef, i8 %s, 0", typ, tag)
	e.emitValue(result, "insertvalue %s %s, %s %s, 1", typ, withTag, elem, value)
}

// T3, T7: round an integer or float to F, to nearest even. sitofp, uitofp
// and fptrunc round under the default environment; fpext is exact.
func (e *emitter) toFloat(op *ir.Op, result, typ string) {
	arg := op.Args[0]
	from, x := e.storageType(arg.Type), valueName(arg)
	switch {
	case from == typ:
		e.emitValue(result, "freeze %s %s", typ, x)
	case types.IsSigned(arg.Type):
		e.emitValue(result, "sitofp %s %s to %s", from, x, typ)
	case types.IsInteger(arg.Type):
		e.emitValue(result, "uitofp %s %s to %s", from, x, typ)
	case from == "float":
		e.emitValue(result, "fpext float %s to %s", x, typ)
	default:
		e.emitValue(result, "fptrunc double %s to %s", x, typ)
	}
}

// T7: Some exactly when x is finite and its truncation toward zero is a
// value of J. The bounds -2^(n-1), 2^(n-1) and 2^n are exact in both float
// types, and the ordered comparisons reject NaN and both infinities.
func (e *emitter) truncInt(op *ir.Op, result, typ string) {
	arg, dst := op.Args[0], op.TypeArgs[0]
	from, width := e.storageType(arg.Type), integerWidth(dst)
	name := "llvm.trunc." + map[string]string{"float": "f32", "double": "f64"}[from]
	e.intrinsics[name] = fmt.Sprintf("declare %s @%s(%s)\n", from, name, from)
	t := e.temp("call %s @%s(%s %s)", from, name, from, valueName(arg))
	low, high, conv := 0.0, math.Ldexp(1, width), "fptoui"
	if types.IsSigned(dst) {
		low, high, conv = -math.Ldexp(1, width-1), math.Ldexp(1, width-1), "fptosi"
	}
	above := e.temp("fcmp oge %s %s, 0x%016X", from, t, math.Float64bits(low))
	below := e.temp("fcmp olt %s %s, 0x%016X", from, t, math.Float64bits(high))
	fits := e.temp("and i1 %s, %s", above, below)
	// fptosi and fptoui give poison out of range; freeze keeps the unused
	// payload of None an ordinary value.
	value := e.temp("%s %s %s to i%d", conv, from, t, width)
	value = e.temp("freeze i%d %s", width, value)
	tag := e.temp("select i1 %s, i8 1, i8 0", fits)
	withTag := e.temp("insertvalue %s undef, i8 %s, 0", typ, tag)
	e.emitValue(result, "insertvalue %s %s, i%d %s, 1", typ, withTag, width, value)
}

// T6: Some exactly when the mathematical value of x is a value of J.
func (e *emitter) checkedInt(op *ir.Op, result, typ string) {
	arg, dst := op.Args[0], op.TypeArgs[0]
	from, to := integerWidth(arg.Type), integerWidth(dst)
	fromSigned, toSigned := types.IsSigned(arg.Type), types.IsSigned(dst)
	x := valueName(arg)
	value := e.temp("%s", resizeInteger(x, from, to, fromSigned))
	fits := "true"
	if to < from {
		// Truncation keeps x exactly when extending back restores it.
		back := e.temp("%s", resizeInteger(value, to, from, toSigned))
		fits = e.temp("icmp eq i%d %s, %s", from, back, x)
	}
	switch {
	case fromSigned && !toSigned:
		nonNegative := e.temp("icmp sge i%d %s, 0", from, x)
		fits = e.temp("and i1 %s, %s", fits, nonNegative)
	case !fromSigned && toSigned:
		nonNegative := e.temp("icmp sge i%d %s, 0", to, value)
		fits = e.temp("and i1 %s, %s", fits, nonNegative)
	}
	tag := e.temp("select i1 %s, i8 1, i8 0", fits)
	withTag := e.temp("insertvalue %s undef, i8 %s, 0", typ, tag)
	e.emitValue(result, "insertvalue %s %s, i%d %s, 1", typ, withTag, to, value)
}

// E22: rotations take the count modulo the width; LLVM funnel shifts do
// the same, and a power-of-two width survives truncating the count.
// Both zero counts of zero equal the width, so ctlz and cttz are called
// with zero defined.
func (e *emitter) bits(op *ir.Op, result string) {
	arg := op.Args[0]
	typ, width := e.storageType(arg.Type), integerWidth(arg.Type)
	x := valueName(arg)
	switch op.Callee {
	case "rotate_left", "rotate_right":
		name := "llvm.fshl." + typ
		if op.Callee == "rotate_right" {
			name = "llvm.fshr." + typ
		}
		count := valueName(op.Args[1])
		if width != 64 {
			count = e.temp("trunc i64 %s to %s", count, typ)
		}
		e.declare(name, typ, typ, typ, typ)
		e.emitValue(result, "call %s @%s(%s %s, %s %s, %s %s)", typ, name, typ, x, typ, x, typ, count)
	case "swap_bytes":
		e.emitValue(result, "%s", resizeInteger(e.swapBytes(x, typ, width/8), width, width, false))
	default:
		var count string
		switch op.Callee {
		case "count_ones":
			name := e.declare("llvm.ctpop."+typ, typ, typ)
			count = e.temp("call %s @%s(%s %s)", typ, name, typ, x)
		case "leading_zeros", "trailing_zeros":
			name := "llvm.ctlz." + typ
			if op.Callee == "trailing_zeros" {
				name = "llvm.cttz." + typ
			}
			e.declare(name, typ, typ, "i1")
			count = e.temp("call %s @%s(%s %s, i1 false)", typ, name, typ, x)
		}
		e.emitValue(result, "%s", resizeInteger(count, width, 64, false))
	}
}

// swapBytes reverses the bytes of a word; a single byte is unchanged.
func (e *emitter) swapBytes(value, typ string, size int) string {
	if size <= 1 {
		return value
	}
	name := e.declare("llvm.bswap."+typ, typ, typ)
	return e.temp("call %s @%s(%s %s)", typ, name, typ, value)
}

// E29, B11: branch to ok when size bytes at offset at lie inside the view,
// with ptr the first of them, and otherwise to done without touching any
// byte. The caller continues in ok; from is the label before the check.
func (e *emitter) byteRange(view, offset *ir.Value, size int, prefix string) (from, ok, done, ptr string) {
	src, at := valueName(view), valueName(offset)
	length := e.temp("extractvalue %s %s, 1", viewType, src)
	enough := e.temp("icmp uge i64 %s, %d", length, size)
	limit := e.temp("sub i64 %s, %d", length, size)
	startFits := e.temp("icmp ule i64 %s, %s", at, limit)
	fits := e.temp("and i1 %s, %s", enough, startFits)
	ok, done = e.freshLabel(prefix), e.freshLabel(prefix+"ed")
	from = e.label
	e.line("br i1 %s, label %%%s, label %%%s", fits, ok, done)
	e.start(ok)
	data := e.temp("extractvalue %s %s, 0", viewType, src)
	ptr = e.temp("getelementptr inbounds i8, ptr %s, i64 %s", data, at)
	return from, ok, done, ptr
}

// E29, B11: store_le and store_be write every byte or none.
func (e *emitter) store(op *ir.Op, result, typ string) {
	word := op.Args[2]
	wordType, size := e.storageType(word.Type), integerWidth(word.Type)/8
	from, ok, done, ptr := e.byteRange(op.Args[0], op.Args[1], size, "store")
	value := valueName(word)
	if op.Callee == "store_be" {
		value = e.swapBytes(value, wordType, size)
	}
	e.line("store %s %s, ptr %s, align 1", wordType, value, ptr)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ { i8 1, [0 x i8] zeroinitializer, i8 0 }, %%%s ], [ { i8 0, [0 x i8] zeroinitializer, i8 0 }, %%%s ]", typ, from, ok)
}

// loop emits a counted loop over the indices [0, n) and calls body in
// the loop block with the index. A condition that body returns leaves the
// loop early for the label early; it returns the label of that exit edge.
// Emission continues after the loop once every index has been visited.
func (e *emitter) loop(n, prefix, early string, body func(index string) string) string {
	from := e.label
	head, step, exit := e.freshLabel(prefix), e.freshLabel(prefix+"body"), e.freshLabel(prefix+"done")
	index, next := e.name(), e.name()
	e.line("br label %%%s", head)
	e.start(head)
	e.emitValue(index, "phi i64 [ 0, %%%s ], [ %s, %%%s ]", from, next, step)
	more := e.temp("icmp ult i64 %s, %s", index, n)
	e.line("br i1 %s, label %%%s, label %%%s", more, step, exit)
	e.start(step)
	stop := body(index)
	e.emitValue(next, "add nuw i64 %s, 1", index)
	if stop != "" {
		e.line("br i1 %s, label %%%s, label %%%s", stop, early, head)
	} else {
		e.line("br label %%%s", head)
	}
	e.start(exit)
	return step
}

func (e *emitter) element(view *ir.Value, index string) (typ, ptr string) {
	typ = e.storageType(viewElement(view.Type))
	data := e.temp("extractvalue %s %s, 0", viewType, valueName(view))
	ptr = e.temp("getelementptr inbounds %s, ptr %s, i64 %s", typ, data, index)
	return typ, ptr
}

func viewElement(t types.Type) types.Type {
	if v, ok := t.(*types.View); ok {
		t = v.Seq
	}
	if t == types.Typ[types.Text] {
		return types.Typ[types.U8] // T14: text is addressed by byte
	}
	switch t := t.(type) {
	case *types.Slice:
		return t.Elem
	case *types.Array:
		return t.Elem
	}
	return nil
}

// K8, E26-E27: unequal lengths are unequal; otherwise compare elements in
// ascending order until the first mismatch. This intrinsic handles scalar
// elements; lowering emits structural comparisons for aggregate elements.
func (e *emitter) equalElements(op *ir.Op, result string) {
	a, b := op.Args[0], op.Args[1]
	length := e.temp("extractvalue %s %s, 1", viewType, valueName(a))
	other := e.temp("extractvalue %s %s, 1", viewType, valueName(b))
	same := e.temp("icmp eq i64 %s, %s", length, other)
	from, compare := e.label, e.freshLabel("compare")
	exit := e.freshLabel("compared")
	e.line("br i1 %s, label %%%s, label %%%s", same, compare, exit)
	e.start(compare)
	early := e.loop(length, "elements", exit, func(index string) string {
		typ, x := e.element(a, index)
		_, y := e.element(b, index)
		lhs := e.temp("load %s, ptr %s", typ, x)
		rhs := e.temp("load %s, ptr %s", typ, y)
		return e.temp("%s", unequal(viewElement(a.Type), typ, lhs, rhs))
	})
	exhausted := e.label
	e.line("br label %%%s", exit)
	e.start(exit)
	e.emitValue(result, "phi i1 [ false, %%%s ], [ true, %%%s ], [ false, %%%s ]", from, exhausted, early)
}

// K9: assign the value to every element in index order; length zero
// performs no write.
func (e *emitter) fill(op *ir.Op) {
	dst, value := op.Args[0], op.Args[1]
	if !hasValue(value) {
		return
	}
	length := e.temp("extractvalue %s %s, 1", viewType, valueName(dst))
	e.loop(length, "fill", "", func(index string) string {
		typ, ptr := e.element(dst, index)
		e.line("store %s %s, ptr %s", typ, valueName(value), ptr)
		return ""
	})
}
