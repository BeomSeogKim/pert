package llvm

import (
	"fmt"
	"strings"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/types"
)

// cPass is how a @repr(C) struct crosses the C ABI of aarch64-apple-darwin
// (T16, A19): the AAPCS64 rules as the Darwin variant applies them, the
// classification clang uses for the same C type.
type cPass int

const (
	cDirect   cPass = iota // a scalar or pointer in its own type
	cHFA                   // 1-4 members of one float type, as [N x float|double]
	cCoerced               // at most 16 bytes, in one or two general registers
	cIndirect              // through a pointer to a copy; a result through sret
)

// cClass classifies t for the C ABI and gives its LLVM ABI type: the
// storage type for cDirect, the array or integer type for cHFA and
// cCoerced, and ptr (an argument) or void (a result) for cIndirect.
func (e *emitter) cClass(t types.Type, result bool) (cPass, string) {
	named, ok := t.(*types.Named)
	if !ok || named.Obj.Kind != types.StructType {
		return cDirect, e.storageType(t)
	}
	if base, n := hfa(t); n >= 1 && n <= 4 {
		return cHFA, fmt.Sprintf("[%d x %s]", n, e.storageType(base))
	}
	size, _, state := check.Layout(t, 64)
	switch {
	case state != check.Sized:
		e.fail("C ABI type %v has no layout", t)
	case size == 0:
		e.fail("empty struct %v has no C ABI representation", t)
	case size <= 8:
		return cCoerced, "i64"
	case size <= 16:
		return cCoerced, "[2 x i64]"
	case result:
		return cIndirect, "void"
	}
	return cIndirect, "ptr"
}

// hfa gives the common float member type of t and the number of its
// members when every scalar leaf of t is that one float type, else n 0.
func hfa(t types.Type) (base types.Type, n int) {
	switch t := t.(type) {
	case *types.Basic:
		if t.Kind == types.F32 || t.Kind == types.F64 {
			return t, 1
		}
	case *types.Array:
		if b, k := hfa(t.Elem); k > 0 {
			return b, k * int(min(t.Len, 5))
		}
	case *types.Named:
		if t.Obj.Kind != types.StructType {
			return nil, 0
		}
		for _, f := range t.Obj.Fields {
			b, k := hfa(f.Type)
			if k == 0 || base != nil && b != base {
				return nil, 0
			}
			base, n = b, n+k
		}
		return base, n
	}
	return nil, 0
}

// entryAlloca reserves storage in the entry block, so that a call in a
// loop does not grow the stack.
func (e *emitter) entryAlloca(typ string) string {
	e.temps++
	name := "%t" + fmt.Sprint(e.temps)
	fmt.Fprintf(&e.allocas, "  %s = alloca %s, align 8\n", name, typ)
	return name
}

// toC converts the Pert value v of type t to its C ABI form.
func (e *emitter) toC(v string, t types.Type, pass cPass, abi string) string {
	typ := e.storageType(t)
	switch pass {
	case cHFA, cCoerced:
		mem := e.entryAlloca(abi)
		e.line("store %s zeroinitializer, ptr %s, align 8", abi, mem)
		e.line("store %s %s, ptr %s", typ, v, mem)
		return e.temp("load %s, ptr %s, align 8", abi, mem)
	case cIndirect:
		mem := e.entryAlloca(typ)
		e.line("store %s %s, ptr %s", typ, v, mem)
		return mem
	}
	return v
}

// fromC converts the C ABI form v to the Pert value of type t named dst.
func (e *emitter) fromC(dst, v string, t types.Type, pass cPass, abi string) {
	typ := e.storageType(t)
	switch pass {
	case cHFA, cCoerced:
		mem := e.entryAlloca(abi)
		e.line("store %s %s, ptr %s, align 8", abi, v, mem)
		e.emitValue(dst, "load %s, ptr %s", typ, mem)
	case cIndirect:
		e.emitValue(dst, "load %s, ptr %s", typ, v)
	}
}

// cResult gives the LLVM result type and the leading sret parameter
// type, if any, of a C ABI function with result type t.
func (e *emitter) cResult(t types.Type) (resultType, sret string) {
	if t == nil || unit(t) {
		return "void", ""
	}
	pass, abi := e.cClass(t, true)
	if pass == cIndirect {
		_, align, _ := check.Layout(t, 64)
		return "void", fmt.Sprintf("ptr sret(%s) align %d", e.storageType(t), align)
	}
	if pass == cDirect {
		if attr := e.cAttr(t); attr != "" {
			return attr + " " + abi, ""
		}
	}
	return abi, ""
}

// cParam gives the LLVM parameter type of a C ABI parameter of type t.
func (e *emitter) cParam(t types.Type) string {
	pass, abi := e.cClass(t, false)
	if pass == cDirect {
		if attr := e.cAttr(t); attr != "" {
			return abi + " " + attr
		}
	}
	return abi
}

// cCall calls target, a C ABI function of type params -> result, with
// args, and binds the Pert result to the name result when it is not "".
func (e *emitter) cCall(target string, params []types.Type, resultT types.Type, args []*ir.Value, result string) {
	resultType, sret := e.cResult(resultT)
	var list []string
	var out string
	if sret != "" {
		out = e.entryAlloca(e.storageType(resultT))
		list = append(list, sret+" "+out)
	}
	for i, arg := range args {
		if !hasValue(arg) {
			continue
		}
		pass, abi := e.cClass(params[i], false)
		list = append(list, e.cParam(params[i])+" "+e.toC(valueName(arg), params[i], pass, abi))
	}
	call := fmt.Sprintf("call %s %s(%s)", resultType, target, strings.Join(list, ", "))
	switch {
	case resultType == "void":
		e.line("%s", call)
		if result != "" && sret != "" {
			e.emitValue(result, "load %s, ptr %s", e.storageType(resultT), out)
		}
	case result == "":
		e.line("%s", call)
	default:
		pass, abi := e.cClass(resultT, true)
		if pass == cDirect {
			e.emitValue(result, "%s", call)
			return
		}
		e.fromC(result, e.temp("%s", call), resultT, pass, abi)
	}
}

// callIndirect lowers a call through a C callback pointer (A23, Y11).
func (e *emitter) callIndirect(op *ir.Op, result string) {
	f, ok := op.Args[0].Type.(*types.Func)
	if !ok || !f.C {
		e.fail("indirect call through %v", op.Args[0].Type)
		return
	}
	params := make([]types.Type, len(f.Params))
	for i, p := range f.Params {
		params[i] = p.Type
	}
	e.cCall(valueName(op.Args[0]), params, f.Result, op.Args[1:], result)
}
