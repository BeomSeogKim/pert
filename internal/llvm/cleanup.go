package llvm

import (
	"slices"

	"pert/internal/check"
	"pert/internal/types"
)

// O28, G19: data, byte count, allocator identity, and that allocator's
// paired release function. Empty values require no allocator operation.
const bufferType = "{ ptr, i64, ptr, ptr }"

// O23, I14: preserve release order and read only active enum payloads.
func (e *emitter) release(t types.Type, value string) {
	typ := e.storageType(t)
	if check.IsBuffer(t) {
		e.releaseBuffer(value)
		return
	}
	switch t := t.(type) {
	case *types.Array:
		e.releaseArray(t, typ, value)
	case *types.Option:
		e.releaseVariant(t, value, [][]types.Type{nil, {t.Elem}})
	case *types.Result:
		e.releaseVariant(t, value, [][]types.Type{{t.Ok}, {t.Err}})
	case *types.Named:
		if t.Obj.Kind == types.EnumType {
			payloads := make([][]types.Type, len(t.Obj.Variants))
			for _, v := range t.Obj.Variants {
				payloads[v.Index] = v.Payloads
			}
			e.releaseVariant(t, value, payloads)
			return
		}
		for i := len(t.Obj.Fields) - 1; i >= 0; i-- {
			field := t.Obj.Fields[i].Type
			if check.HasCleanup(field) {
				member := e.project("", t, value, field, i)
				e.release(field, member)
			}
		}
	}
}

func (e *emitter) releaseBuffer(value string) {
	length := e.temp("extractvalue %s %s, 1", bufferType, value)
	nonempty := e.temp("icmp ne i64 %s, 0", length)
	release, done := e.freshLabel("release"), e.freshLabel("released")
	e.line("br i1 %s, label %%%s, label %%%s", nonempty, release, done)
	e.start(release)
	data := e.temp("extractvalue %s %s, 0", bufferType, value)
	identity := e.temp("extractvalue %s %s, 2", bufferType, value)
	callback := e.temp("extractvalue %s %s, 3", bufferType, value)
	e.line("call void %s(ptr %s, ptr %s, i64 %s)", callback, identity, data, length)
	e.line("br label %%%s", done)
	e.start(done)
}

func (e *emitter) releaseArray(array *types.Array, typ, value string) {
	storage := value
	if !check.LargeArray(array) {
		storage = e.entryAlloca(typ)
		e.storeValue(array, value, storage)
	}
	enter := e.label
	body, next, done := e.freshLabel("release_element"), e.freshLabel("release_next"), e.freshLabel("released")
	index := "%" + next + ".index"
	e.line("br label %%%s", body)
	e.start(body)
	remaining := e.temp("phi i64 [ %d, %%%s ], [ %s, %%%s ]", array.Len, enter, index, next)
	e.emitValue(index, "sub i64 %s, 1", remaining)
	ptr := e.temp("getelementptr inbounds %s, ptr %s, i64 0, i64 %s", typ, storage, index)
	elem := ptr
	if !check.LargeArray(array.Elem) {
		elem = e.temp("load %s, ptr %s", e.storageType(array.Elem), ptr)
	}
	e.release(array.Elem, elem)
	e.line("br label %%%s", next)
	e.start(next)
	more := e.temp("icmp ne i64 %s, 0", index)
	e.line("br i1 %s, label %%%s, label %%%s", more, body, done)
	e.start(done)
}

func (e *emitter) releaseVariant(t types.Type, value string, payloads [][]types.Type) {
	done := e.freshLabel("released")
	labels := make([]string, len(payloads))
	tag := e.project("", t, value, types.Typ[types.U8], 0)
	e.line("switch i8 %s, label %%%s [", tag, done)
	for i, p := range payloads {
		if slices.ContainsFunc(p, check.HasCleanup) {
			labels[i] = e.freshLabel("release_variant")
			e.line("  i8 %d, label %%%s", i, labels[i])
		}
	}
	e.line("]")
	for i, label := range labels {
		if label == "" {
			continue
		}
		e.start(label)
		for j, member := range slices.Backward(payloads[i]) {
			if check.HasCleanup(member) {
				payload := e.project("", t, value, member, payloadField(t, i, j))
				e.release(member, payload)
			}
		}
		e.line("br label %%%s", done)
	}
	e.start(done)
}
