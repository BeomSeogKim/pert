package llvm

import (
	"fmt"
	"strings"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/types"
)

// O15: the preceding bounds branch proves this range. A non-inbounds
// address calculation also permits an empty slice whose data pointer is null.
func (e *emitter) splitPart(op *ir.Op, result string) {
	seq, start, count := op.Args[0], valueName(op.Args[1]), valueName(op.Args[2])
	elem := e.storageType(viewElement(seq.Type))
	data := e.temp("extractvalue %s %s, 0", viewType, valueName(seq))
	ptr := e.temp("getelementptr %s, ptr %s, i64 %s", elem, data, start)
	view := e.temp("insertvalue %s poison, ptr %s, 0", viewType, ptr)
	e.emitValue(result, "insertvalue %s %s, i64 %s, 1", viewType, view, count)
}

const threadHeader = "{ ptr, ptr, i1 }"

type threadLayout struct {
	typ    string
	params []int
	result int
}

func (e *emitter) threadLayout(worker *ir.Func) threadLayout {
	fields := []string{"ptr", "ptr", "i1"} // pthread, dispatch gate, dispatch flag
	layout := threadLayout{params: make([]int, len(worker.Params))}
	for i, param := range worker.Params {
		if hasValue(param) {
			layout.params[i] = len(fields)
			fields = append(fields, e.storageType(param.Type))
		}
	}
	// T24, H3: a never worker has no result to publish.
	if !unit(worker.Result) && worker.Result != types.Typ[types.Never] {
		layout.result = len(fields)
		fields = append(fields, e.storageType(worker.Result))
	}
	layout.typ = "{ " + strings.Join(fields, ", ") + " }"
	return layout
}

func (e *emitter) threadField(layout, context string, index int) string {
	return e.temp("getelementptr inbounds %s, ptr %s, i32 0, i32 %d", layout, context, index)
}

// H1-H5, H17, H19: a reservation creates a native waiter. Dispatch
// publishes the arguments before signaling it. Joining waits for the
// trampoline to publish its return value and release all lent storage.
func (e *emitter) thread(op *ir.Op, result string) {
	if op.Kind == ir.ThreadReady {
		tid := e.temp("load ptr, ptr %s", valueName(op.Args[0]))
		e.emitValue(result, "icmp ne ptr %s, null", tid)
		return
	}

	worker := e.funcs[op.Callee]
	if worker == nil || worker.Extern {
		e.fail("invalid scoped worker %q", op.Callee)
		return
	}
	layout := e.threadLayout(worker)
	switch op.Kind {
	case ir.ThreadReserve:
		e.intrinsics["@__pert_thread_runtime"] = darwinThreadRuntime
		rawName := e.fn.Name + ".pert.thread." + fmt.Sprint(op.Result.ID)
		name := quoteSymbol(rawName)
		e.intrinsics[name] = e.threadTrampoline(name, worker, layout)
		context := "%thread" + fmt.Sprint(op.Result.ID)
		fmt.Fprintf(&e.allocas, "  %s = alloca %s\n", context, layout.typ)
		e.emitValue(result, "getelementptr inbounds %s, ptr %s, i32 0", layout.typ, context)
		e.line("call void @__pert_thread_reserve(ptr %s, ptr %s)", result, name)
	case ir.ThreadStart:
		context := valueName(op.Args[0])
		for i, arg := range op.Args[1:] {
			if hasValue(arg) {
				field := e.threadField(layout.typ, context, layout.params[i])
				e.storeValue(arg.Type, valueName(arg), field)
			}
		}
		flag := e.threadField(threadHeader, context, 2)
		e.line("store i1 true, ptr %s", flag)
		e.line("call void @__pert_thread_signal(ptr %s)", context)
	case ir.ThreadJoin:
		context := valueName(op.Args[0])
		e.line("call void @__pert_thread_finish(ptr %s)", context)
		if result != "" {
			field := e.threadField(layout.typ, context, layout.result)
			e.loadValue(result, op.Result.Type, field)
		}
	}
}

func (e *emitter) threadTrampoline(name string, worker *ir.Func, layout threadLayout) string {
	var out, body strings.Builder
	trampoline := emitter{code: &body, funcs: e.funcs, intrinsics: e.intrinsics}
	e.intrinsics["@llvm.trap"] = "declare void @llvm.trap()\n"
	fmt.Fprintf(&out, "define internal ptr %s(ptr %%context) {\nentry:\n", name)
	out.WriteString(`  %gate.addr = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 1
  %gate = load ptr, ptr %gate.addr
  call i64 @dispatch_semaphore_wait(ptr %gate, i64 -1)
  %flag = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 2
  %dispatch = load i1, ptr %flag
  br i1 %dispatch, label %run, label %done
run:
`)
	for i, param := range worker.Params {
		if hasValue(param) {
			field := trampoline.threadField(layout.typ, "%context", layout.params[i])
			if check.LargeArray(param.Type) {
				trampoline.emitValue(valueName(param), "getelementptr inbounds %s, ptr %s, i32 0", trampoline.storageType(param.Type), field)
			} else {
				trampoline.loadValue(valueName(param), param.Type, field)
			}
		}
	}
	var result string
	if layout.result != 0 {
		result = "%thread.result"
	}
	trampoline.call(&ir.Op{Callee: worker.Name, Args: worker.Params}, result)
	if result != "" {
		field := trampoline.threadField(layout.typ, "%context", layout.result)
		trampoline.storeValue(worker.Result, result, field)
	}
	if trampoline.err != nil {
		e.fail("scoped worker %s: %v", worker.Name, trampoline.err)
	}
	out.WriteString(trampoline.allocas.String())
	out.WriteString(body.String())
	if worker.Result == types.Typ[types.Never] {
		// T24, H2: only the undispatched reservation reaches done.
		out.WriteString("  unreachable\n")
	} else {
		out.WriteString("  br label %done\n")
	}
	out.WriteString("done:\n  ret ptr null\n}\n")
	return out.String()
}

// H19: the Darwin semaphore gates a real POSIX thread without requiring
// an ABI-dependent pthread mutex or condition variable layout in LLVM IR.
const darwinThreadRuntime = `
declare i32 @pthread_create(ptr, ptr, ptr, ptr)
declare i32 @pthread_join(ptr, ptr)
declare ptr @dispatch_semaphore_create(i64)
declare i64 @dispatch_semaphore_wait(ptr, i64)
declare i64 @dispatch_semaphore_signal(ptr)
declare void @dispatch_release(ptr)

define internal void @__pert_thread_reserve(ptr %context, ptr %worker) {
entry:
  store ptr null, ptr %context
  %gate = call ptr @dispatch_semaphore_create(i64 0)
  %available = icmp ne ptr %gate, null
  br i1 %available, label %create, label %done
create:
  %gate.addr = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 1
  store ptr %gate, ptr %gate.addr
  %flag = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 2
  store i1 false, ptr %flag
  %status = call i32 @pthread_create(ptr %context, ptr null, ptr %worker, ptr %context)
  %created = icmp eq i32 %status, 0
  br i1 %created, label %done, label %release
release:
  call void @dispatch_release(ptr %gate)
  store ptr null, ptr %context
  br label %done
done:
  ret void
}

define internal void @__pert_thread_signal(ptr %context) {
entry:
  %gate.addr = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 1
  %gate = load ptr, ptr %gate.addr
  call i64 @dispatch_semaphore_signal(ptr %gate)
  ret void
}

define internal void @__pert_thread_finish(ptr %context) {
entry:
  %tid = load ptr, ptr %context
  %pending = icmp ne ptr %tid, null
  br i1 %pending, label %check, label %done
check:
  %flag = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 2
  %dispatched = load i1, ptr %flag
  br i1 %dispatched, label %join, label %cancel
cancel:
  call void @__pert_thread_signal(ptr %context)
  br label %join
join:
  %status = call i32 @pthread_join(ptr %tid, ptr null)
  %joined = icmp eq i32 %status, 0
  br i1 %joined, label %release, label %fatal
release:
  %gate.addr = getelementptr inbounds { ptr, ptr, i1 }, ptr %context, i32 0, i32 1
  %gate = load ptr, ptr %gate.addr
  call void @dispatch_release(ptr %gate)
  store ptr null, ptr %context
  br label %done
fatal:
  call void @llvm.trap()
  unreachable
done:
  ret void
}
`
