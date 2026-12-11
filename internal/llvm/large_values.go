package llvm

import (
	"fmt"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/types"
)

// I7: semantic IR still carries the value's Pert type. LLVM carries the
// address of its snapshot when the aggregate is too large for SSA.
func (e *emitter) valueType(t types.Type) string {
	if check.LargeArray(t) {
		return "ptr"
	}
	return e.storageType(t)
}

func (e *emitter) largeResult(t types.Type) string {
	return "ptr sret(" + e.storageType(t) + ")"
}

func (e *emitter) valueStorage(name string, t types.Type) {
	fmt.Fprintf(&e.allocas, "  %s = alloca %s\n", name, e.storageType(t))
}

// I5: a read of a mutable place snapshots its value at the point of
// evaluation. The copy's size is the allocation size of the LLVM type.
func (e *emitter) loadValue(name string, t types.Type, src string) {
	if check.LargeArray(t) {
		e.valueStorage(name, t)
		e.copyStorage(t, name, src)
		return
	}
	e.emitValue(name, "load %s, ptr %s", e.storageType(t), src)
}

func (e *emitter) storeValue(t types.Type, value, dst string) {
	if check.LargeArray(t) {
		e.copyStorage(t, dst, value)
		return
	}
	e.line("store %s %s, ptr %s", e.storageType(t), value, dst)
}

func (e *emitter) copyStorage(t types.Type, dst, src string) {
	const name = "llvm.memcpy.p0.p0.i64"
	e.intrinsics[name] = "declare void @" + name + "(ptr, ptr, i64, i1)\n"
	e.line("call void @%s(ptr %s, ptr %s, i64 ptrtoint (ptr getelementptr (%s, ptr null, i64 1) to i64), i1 false)",
		name, dst, src, e.storageType(t))
}

func (e *emitter) memberAddress(aggregate types.Type, base string, fields []int) string {
	var indices strings.Builder
	for _, f := range fields {
		indices.WriteString(", i32 ")
		indices.WriteString(strconv.Itoa(f))
	}
	return e.temp("getelementptr inbounds %s, ptr %s, i32 0%s", e.storageType(aggregate), base, indices.String())
}

// T13, T15, T20: a projection of an immutable snapshot can reference
// its storage directly when the projected value is itself large.
func (e *emitter) project(result string, t types.Type, value string, member types.Type, fields ...int) string {
	if result == "" {
		e.temps++
		result = "%t" + strconv.Itoa(e.temps)
	}
	switch {
	case !check.LargeArray(t):
		e.emitValue(result, "extractvalue %s %s, %s", e.storageType(t), value, fieldIndices(fields))
	case check.LargeArray(member):
		ptr := e.memberAddress(t, value, fields)
		e.emitValue(result, "getelementptr inbounds %s, ptr %s, i32 0", e.storageType(member), ptr)
	default:
		ptr := e.memberAddress(t, value, fields)
		e.emitValue(result, "load %s, ptr %s", e.storageType(member), ptr)
	}
	return result
}
