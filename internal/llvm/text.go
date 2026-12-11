package llvm

import (
	"fmt"
	"strconv"

	"pert/internal/ir"
)

func (e *emitter) text(result, lit string) {
	name, length := e.textStorage(lit)
	if name == "" {
		return
	}
	ptr := e.temp("insertvalue %s undef, ptr @%s, 0", viewType, name)
	e.emitValue(result, "insertvalue %s %s, i64 %d, 1", viewType, ptr, length)
}

// T14, B1: text views point into private constants holding their UTF-8
// bytes. Equal literals in one LLVM module share one constant.
func (e *emitter) textStorage(lit string) (string, int) {
	bytes, err := strconv.Unquote(lit)
	if err != nil {
		e.fail("invalid text literal %s", lit)
		return "", 0
	}
	name, ok := e.texts[bytes]
	if !ok {
		name = "pert.text." + strconv.Itoa(len(e.texts)+1)
		e.texts[bytes] = name
		init := "zeroinitializer"
		if bytes != "" {
			init = `c"` + llvmBytes(bytes) + `"`
		}
		e.intrinsics[name] = fmt.Sprintf("@%s = private unnamed_addr constant [%d x i8] %s\n", name, len(bytes), init)
	}
	return name, len(bytes)
}

// T14, K7: Some of the same bytes viewed as Text exactly when they are
// well-formed UTF-8 (the empty sequence included), and None otherwise.
func (e *emitter) validateUTF8(op *ir.Op, result, typ string) {
	src := valueName(op.Args[0])
	e.intrinsics["pert.validate_utf8"] = validateHelper
	data := e.temp("extractvalue %s %s, 0", viewType, src)
	length := e.temp("extractvalue %s %s, 1", viewType, src)
	valid := e.temp("call i1 @pert.validate_utf8(ptr %s, i64 %s)", data, length)
	tag := e.temp("insertvalue %s zeroinitializer, i8 1, 0", typ)
	some := e.temp("insertvalue %s %s, %s %s, 1", typ, tag, viewType, src)
	e.emitValue(result, "select i1 %s, %s %s, %s zeroinitializer", valid, typ, some, typ)
}

// textBoundaries gives an i1 that holds exactly when both offsets of a
// valid text view, each at most its length, are UTF-8 boundaries (T14).
func (e *emitter) textBoundaries(view, start, end string) string {
	e.intrinsics["pert.text_boundary"] = boundaryHelper
	data := e.temp("extractvalue %s %s, 0", viewType, view)
	length := e.temp("extractvalue %s %s, 1", viewType, view)
	first := e.temp("call i1 @pert.text_boundary(ptr %s, i64 %s, i64 %s)", data, length, start)
	last := e.temp("call i1 @pert.text_boundary(ptr %s, i64 %s, i64 %s)", data, length, end)
	return e.temp("and i1 %s, %s", first, last)
}

// boundaryHelper decides T14 for an offset at most the length of valid
// UTF-8: zero and the length are boundaries, and an offset inside the text
// is one exactly when its byte is not a continuation byte (10xxxxxx).
const boundaryHelper = `define internal i1 @pert.text_boundary(ptr %data, i64 %length, i64 %at) nounwind {
entry:
  %inside = icmp ult i64 %at, %length
  br i1 %inside, label %byte, label %edge
byte:
  %ptr = getelementptr inbounds i8, ptr %data, i64 %at
  %b = load i8, ptr %ptr
  %top = and i8 %b, -64
  %continuation = icmp eq i8 %top, -128
  %boundary = xor i1 %continuation, true
  ret i1 %boundary
edge:
  ret i1 true
}
`

// validateHelper accepts exactly the well-formed UTF-8 byte sequences of
// Unicode Table 3-7: an ASCII byte, or a lead byte C2-F4 followed by its
// continuation bytes, the second restricted to A0-BF after E0, 80-9F after
// ED, 90-BF after F0 and 80-8F after F4, which excludes overlong forms,
// surrogates and values above U+10FFFF.
const validateHelper = `define internal i1 @pert.validate_utf8(ptr %data, i64 %length) nounwind {
entry:
  br label %head
head:
  %i = phi i64 [ 0, %entry ], [ %after_ascii, %ascii ], [ %after_scalar, %scalar ]
  %more = icmp ult i64 %i, %length
  br i1 %more, label %lead, label %valid
lead:
  %lead_ptr = getelementptr inbounds i8, ptr %data, i64 %i
  %lead_byte = load i8, ptr %lead_ptr
  %w = zext i8 %lead_byte to i32
  %is_ascii = icmp ult i32 %w, 128
  br i1 %is_ascii, label %ascii, label %multi
ascii:
  %after_ascii = add nuw i64 %i, 1
  br label %head
multi:
  %below_e0 = icmp ult i32 %w, 224
  %below_f0 = icmp ult i32 %w, 240
  %need_34 = select i1 %below_f0, i64 2, i64 3
  %need = select i1 %below_e0, i64 1, i64 %need_34
  %is_e0 = icmp eq i32 %w, 224
  %is_f0 = icmp eq i32 %w, 240
  %lo_f0 = select i1 %is_f0, i32 144, i32 128
  %lo = select i1 %is_e0, i32 160, i32 %lo_f0
  %is_ed = icmp eq i32 %w, 237
  %is_f4 = icmp eq i32 %w, 244
  %hi_f4 = select i1 %is_f4, i32 143, i32 191
  %hi = select i1 %is_ed, i32 159, i32 %hi_f4
  %lead_low = icmp uge i32 %w, 194
  %lead_high = icmp ule i32 %w, 244
  %lead_ok = and i1 %lead_low, %lead_high
  %left = sub nuw i64 %length, %i
  %rest = sub nuw i64 %left, 1
  %fits = icmp ule i64 %need, %rest
  %start_ok = and i1 %lead_ok, %fits
  br i1 %start_ok, label %second, label %invalid
second:
  %second_at = add nuw i64 %i, 1
  %second_ptr = getelementptr inbounds i8, ptr %data, i64 %second_at
  %second_byte = load i8, ptr %second_ptr
  %s = zext i8 %second_byte to i32
  %second_low = icmp uge i32 %s, %lo
  %second_high = icmp ule i32 %s, %hi
  %second_ok = and i1 %second_low, %second_high
  br i1 %second_ok, label %tail, label %invalid
tail:
  %k = phi i64 [ 2, %second ], [ %next_k, %tail_byte ]
  %tail_done = icmp ugt i64 %k, %need
  br i1 %tail_done, label %scalar, label %tail_byte
tail_byte:
  %tail_at = add nuw i64 %i, %k
  %tail_ptr = getelementptr inbounds i8, ptr %data, i64 %tail_at
  %tail_value = load i8, ptr %tail_ptr
  %tail_top = and i8 %tail_value, -64
  %tail_ok = icmp eq i8 %tail_top, -128
  %next_k = add nuw i64 %k, 1
  br i1 %tail_ok, label %tail, label %invalid
scalar:
  %scalar_end = add nuw i64 %i, %need
  %after_scalar = add nuw i64 %scalar_end, 1
  br label %head
valid:
  ret i1 true
invalid:
  ret i1 false
}
`
