package llvm

import (
	"pert/internal/ir"
)

// G19: the borrowed grant points to the allocator identity and paired
// callbacks. The byte storage request always has alignment one.
const allocatorType = "{ ptr, ptr, ptr }"

func (e *emitter) bufferBytes(op *ir.Op, result string) {
	buffer := valueName(op.Args[0])
	data := e.temp("extractvalue %s %s, 0", bufferType, buffer)
	length := e.temp("extractvalue %s %s, 1", bufferType, buffer)
	base := e.temp("insertvalue %s undef, ptr %s, 0", viewType, data)
	e.emitValue(result, "insertvalue %s %s, i64 %s, 1", viewType, base, length)
}

// O27–O30, K10: an empty buffer never calls the allocator. The positive
// path retains the release callback and identity only after allocation succeeds.
func (e *emitter) allocateBuffer(op *ir.Op, result, typ string) {
	allocator := valueName(op.Args[0])
	source := valueName(op.Args[1])
	length := source
	if op.Callee == "copy_bytes" {
		length = e.temp("extractvalue %s %s, 1", viewType, source)
	}
	emptyResult := e.temp("insertvalue %s undef, %s zeroinitializer, 1", typ, bufferType)
	emptyResult = e.temp("insertvalue %s %s, i8 0, 0", typ, emptyResult)
	empty := e.temp("icmp eq i64 %s, 0", length)
	entry := e.label
	allocate, fill, failed, done := e.freshLabel("allocate"), e.freshLabel("initialize"), e.freshLabel("alloc_failed"), e.freshLabel("allocated")
	e.line("br i1 %s, label %%%s, label %%%s", empty, done, allocate)
	e.start(allocate)
	grant := e.temp("load %s, ptr %s", allocatorType, allocator)
	identity := e.temp("extractvalue %s %s, 0", allocatorType, grant)
	acquire := e.temp("extractvalue %s %s, 1", allocatorType, grant)
	data := e.temp("call ptr %s(ptr %s, i64 %s)", acquire, identity, length)
	isNull := e.temp("icmp eq ptr %s, null", data)
	if e.countAllocations {
		const counter = "__pert_count_allocation"
		e.intrinsics[counter] = "declare void @" + counter + "(i64, i32)\n"
		success := e.temp("zext i1 %s to i32", e.temp("xor i1 %s, true", isNull))
		e.line("call void @%s(i64 %s, i32 %s)", counter, length, success)
	}
	e.line("br i1 %s, label %%%s, label %%%s", isNull, failed, fill)
	e.start(fill)
	if op.Callee == "copy_bytes" {
		const name = "llvm.memcpy.p0.p0.i64"
		e.intrinsics[name] = "declare void @" + name + "(ptr, ptr, i64, i1)"
		src := e.temp("extractvalue %s %s, 0", viewType, source)
		e.line("call void @%s(ptr %s, ptr %s, i64 %s, i1 false)", name, data, src, length)
	} else {
		const name = "llvm.memset.p0.i64"
		e.intrinsics[name] = "declare void @" + name + "(ptr, i8, i64, i1)"
		e.line("call void @%s(ptr %s, i8 %s, i64 %s, i1 false)", name, data, valueName(op.Args[2]), length)
	}
	release := e.temp("extractvalue %s %s, 2", allocatorType, grant)
	buffer := e.temp("insertvalue %s undef, ptr %s, 0", bufferType, data)
	buffer = e.temp("insertvalue %s %s, i64 %s, 1", bufferType, buffer, length)
	buffer = e.temp("insertvalue %s %s, ptr %s, 2", bufferType, buffer, identity)
	buffer = e.temp("insertvalue %s %s, ptr %s, 3", bufferType, buffer, release)
	ok := e.temp("insertvalue %s undef, %s %s, 1", typ, bufferType, buffer)
	ok = e.temp("insertvalue %s %s, i8 0, 0", typ, ok)
	e.line("br label %%%s", done)
	e.start(failed)
	// B11, K10: AllocError::Unavailable is the only variant.
	err := e.temp("insertvalue %s undef, i8 0, 2", typ)
	err = e.temp("insertvalue %s %s, i8 1, 0", typ, err)
	e.line("br label %%%s", done)
	e.start(done)
	e.emitValue(result, "phi %s [ %s, %%%s ], [ %s, %%%s ], [ %s, %%%s ]", typ, emptyResult, entry, ok, fill, err, failed)
}
