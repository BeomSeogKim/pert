// Package llvm lowers the typed IR to textual LLVM IR.
package llvm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/types"
)

const llvmUsed = "llvm.used"

// Emit prints m as LLVM IR text for target (a G1 target ID) with the
// deployment floor minOS (e.g. "13.0").
func Emit(m *ir.Module, target, minOS string) (string, error) {
	return emitModule(m, target, minOS, false)
}

// EmitWithAllocationCounters instruments allocator callbacks (C23, C24).
func EmitWithAllocationCounters(m *ir.Module, target, minOS string) (string, error) {
	return emitModule(m, target, minOS, true)
}

func emitModule(m *ir.Module, target, minOS string, countAllocations bool) (string, error) {
	if target != "aarch64-apple-darwin" {
		return "", fmt.Errorf("unsupported LLVM target %q", target)
	}
	major, minor, ok := strings.Cut(minOS, ".")
	if !ok || !decimal(major) || !decimal(minor) {
		return "", fmt.Errorf("invalid macOS deployment floor %q", minOS)
	}

	var out strings.Builder
	fmt.Fprintf(&out, "target triple = \"arm64-apple-macosx%s.0\"\n", minOS)
	funcs := make(map[string]*ir.Func, len(m.Funcs))
	var privateDefinitions []string
	for _, fn := range m.Funcs {
		funcs[fn.Name] = fn
		if fn.PrivateSymbol != "" {
			privateDefinitions = append(privateDefinitions, "ptr "+symbol(fn))
		}
	}
	retention := llvmUsed
	if len(privateDefinitions) != 0 {
		retention = privateRetentionName(m.Funcs)
	}
	intrinsics := map[string]string{}
	traps := map[string]string{}
	texts := map[string]string{}
	declared := map[string]string{}
	// G23: visit the source order and order synthesized declarations by name.
	for _, fn := range m.Funcs {
		e := emitter{fn: fn, funcs: funcs, intrinsics: intrinsics, traps: traps, texts: texts,
			retainInSection: retention != llvmUsed,
			declared:        declared, countAllocations: countAllocations, incoming: map[*ir.Block][]edge{}}
		var text strings.Builder
		e.function(&text)
		if e.err != nil {
			return "", fmt.Errorf("%s: %w", fn.Name, e.err)
		}
		if text.Len() > 0 {
			out.WriteByte('\n')
			out.WriteString(text.String())
		}
	}
	// J43, A18: changing external visibility preserves the definition
	// and its native references in the emitted module closure.
	if len(privateDefinitions) != 0 {
		fmt.Fprintf(&out, "\n@%s = appending global [%d x ptr] [%s], section \"llvm.metadata\"\n",
			retention, len(privateDefinitions), strings.Join(privateDefinitions, ", "))
	}
	if len(intrinsics) > 0 {
		out.WriteByte('\n')
	}
	names := make([]string, 0, len(intrinsics))
	for name := range intrinsics {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		out.WriteString(intrinsics[name])
	}
	return out.String(), nil
}

// J43, A18: preserve the user's declaration and its C name. A named
// appending global keeps the definitions live through optimization, and
// LLVM omits the llvm.metadata global from the native object.
func privateRetentionName(funcs []*ir.Func) string {
	if !slices.ContainsFunc(funcs, func(fn *ir.Func) bool {
		return fn.Extern && fn.ExternSymbol == llvmUsed
	}) {
		return llvmUsed
	}
	occupied := make(map[string]bool)
	for _, fn := range funcs {
		occupied[fn.Name] = true
		occupied[fn.ExternSymbol] = true
		occupied[fn.Exported] = true
		occupied[fn.PrivateSymbol] = true
	}
	for i := 0; ; i++ {
		name := ".pert.retained." + strconv.Itoa(i)
		if !occupied[name] {
			return name
		}
	}
}

func decimal(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

type edge struct {
	from string
	args []*ir.Value
}

type emitter struct {
	countAllocations bool
	retainInSection  bool
	fn               *ir.Func
	funcs            map[string]*ir.Func
	intrinsics       map[string]string
	traps            map[string]string // trap record text -> global name
	texts            map[string]string // text literal bytes -> global name
	declared         map[string]string // extern symbol -> its LLVM signature
	incoming         map[*ir.Block][]edge
	code             *strings.Builder
	label            string
	temps            int
	labels           int
	aggregates       map[*types.TypeName]bool // nominal aggregates whose layout is being printed
	allocas          strings.Builder          // C ABI temporaries, at the top of the entry block
	sret             string                   // the sret parameter of an indirect return, or ""
	err              error
}

func (e *emitter) fail(format string, args ...any) {
	if e.err == nil {
		e.err = fmt.Errorf(format, args...)
	}
}

func (e *emitter) line(format string, args ...any) {
	e.code.WriteString("  ")
	fmt.Fprintf(e.code, format, args...)
	e.code.WriteByte('\n')
}

func (e *emitter) start(label string) {
	e.label = label
	fmt.Fprintf(e.code, "%s:\n", label)
}

func (e *emitter) freshLabel(prefix string) string {
	e.labels++
	return prefix + strconv.Itoa(e.labels)
}

func (e *emitter) temp(format string, args ...any) string {
	e.temps++
	name := "%t" + strconv.Itoa(e.temps)
	e.emitValue(name, format, args...)
	return name
}

func (e *emitter) emitValue(name, format string, args ...any) {
	e.code.WriteString("  " + name + " = ")
	fmt.Fprintf(e.code, format, args...)
	e.code.WriteByte('\n')
}

func valueName(v *ir.Value) string { return "%v" + strconv.Itoa(v.ID) }
func blockName(b *ir.Block) string { return "b" + strconv.Itoa(b.ID) }

// O8, O10: a slot lent through a write parameter is reached through that
// parameter's pointer.
func slotName(s *ir.Slot) string {
	if s.Ref != nil {
		return valueName(s.Ref)
	}
	if s.Static != nil {
		return staticName(s)
	}
	return "%slot" + strconv.Itoa(s.ID)
}

func unit(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind == types.Unit
}

func hasValue(v *ir.Value) bool { return v != nil && !unit(v.Type) }

func integerWidth(t types.Type) int {
	if !types.IsInteger(t) {
		return 0
	}
	switch t.(*types.Basic).Kind {
	case types.I8, types.U8:
		return 8
	case types.I16, types.U16:
		return 16
	case types.I32, types.U32:
		return 32
	default:
		return 64
	}
}

const viewType = "{ ptr, i64 }"

func (e *emitter) storageType(t types.Type) string {
	if width := integerWidth(t); width != 0 {
		return "i" + strconv.Itoa(width)
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind {
		case types.Bool:
			return "i1"
		case types.Char:
			return "i32" // T1: a Unicode scalar value
		case types.F32:
			return "float"
		case types.F64:
			return "double"
		case types.Unit:
			// Unit has no SSA value. Keep a zero-sized field in aggregates.
			return "[0 x i8]"
		}
	case *types.RawPtr:
		return "ptr"
	case *types.Func:
		return "ptr" // T25, A19, Y11: the function type selects its call ABI.
	case *types.Array:
		return fmt.Sprintf("[%d x %s]", t.Len, e.storageType(t.Elem))
	case *types.View, *types.Slice:
		return viewType
	case *types.Option:
		return fmt.Sprintf("{ i8, %s }", e.storageType(t.Elem))
	case *types.Result:
		return fmt.Sprintf("{ i8, %s, %s }", e.storageType(t.Ok), e.storageType(t.Err))
	case *types.Named:
		if check.IsBuffer(t) {
			return bufferType
		}
		if check.IsAllocator(t) {
			return "ptr"
		}
		if check.IsAtomic(t) {
			return "i32" // H14: the u32 representation
		}
		if t.Obj.Kind == types.StructType {
			fields := make([]types.Type, len(t.Obj.Fields))
			for i, f := range t.Obj.Fields {
				fields[i] = f.Type
			}
			return e.aggregateType(t, fields)
		}
		if t.Obj.Kind == types.EnumType {
			if len(t.Obj.Variants) > 256 {
				e.fail("enum %s has more than 256 variants", t)
				return ""
			}
			if fieldlessVariant(t) {
				return "i8"
			}
			// T20: an internal tag followed by every payload of every
			// variant in declared order, the encoding check.Layout reports.
			// Only the active variant's payloads have values. This encoding
			// has no C ABI.
			fields := []types.Type{types.Typ[types.U8]}
			for _, v := range t.Obj.Variants {
				fields = append(fields, v.Payloads...)
			}
			return e.aggregateType(t, fields)
		}
	}
	e.fail("unsupported LLVM type %v", t)
	return ""
}

// T15: a struct is an LLVM literal struct of its fields in declaration
// order; the target data layout places each field at its natural
// alignment and rounds the size to the largest one, and an empty struct
// has size zero and alignment one.
func (e *emitter) aggregateType(t *types.Named, members []types.Type) string {
	if e.aggregates[t.Obj] {
		e.fail("type %s contains itself by value", t)
		return ""
	}
	if e.aggregates == nil {
		e.aggregates = map[*types.TypeName]bool{}
	}
	e.aggregates[t.Obj] = true
	defer delete(e.aggregates, t.Obj)
	fields := make([]string, len(members))
	for i, t := range members {
		fields[i] = e.storageType(t)
	}
	if len(fields) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(fields, ", ") + " }"
}

func cABI(fn *ir.Func) bool { return fn.CABI || fn.Extern || fn.Exported != "" }

// I17, A18-A20: cAttr gives the extension attribute of a scalar or
// pointer C ABI type; cClass says how a @repr(C) struct crosses (T16).
// The card's bool lowering uses the same extension attribute as Darwin C
// _Bool.
func (e *emitter) cAttr(t types.Type) string {
	if width := integerWidth(t); width != 0 {
		if width < 32 {
			if types.IsSigned(t) {
				return "signext"
			}
			return "zeroext"
		}
		return ""
	}
	if check.IsAllocator(t) {
		return "" // A9: only the synthetic test bridge can use this with C.
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind {
		case types.Bool:
			return "zeroext"
		case types.F32, types.F64:
			return ""
		}
	case *types.RawPtr:
		return ""
	case *types.Func:
		if t.C {
			return ""
		}
	}
	e.fail("unsupported C ABI type %v", t)
	return ""
}

func (e *emitter) resultType(fn *ir.Func) string {
	if cABI(fn) {
		typ, _ := e.cResult(fn.Result)
		return typ
	}
	if fn.Result == nil || unit(fn.Result) || fn.Result == types.Typ[types.Never] || check.LargeArray(fn.Result) {
		return "void" // T24: a never function returns no value
	}
	return e.storageType(fn.Result)
}

func (e *emitter) parameterType(t types.Type, fn *ir.Func) string {
	if cABI(fn) {
		return e.cParam(t)
	}
	return e.valueType(t)
}

func symbol(fn *ir.Func) string {
	name := fn.Name
	switch {
	case fn.Extern:
		name = fn.ExternSymbol
	case fn.Exported != "":
		name = fn.Exported
	case fn.PrivateSymbol != "":
		return "@" + fn.PrivateSymbol
	default:
		return quoteSymbol(name)
	}
	for i, b := range []byte(name) {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ-$._", rune(b)) &&
			!(i > 0 && b >= '0' && b <= '9') {
			return quoteSymbol(name)
		}
	}
	return "@" + name
}

func quoteSymbol(name string) string { return `@"` + llvmBytes(name) + `"` }

// I7-I8: the input has SSA definitions and well-typed control-flow edges.
func (e *emitter) function(out *strings.Builder) {
	fn := e.fn
	var params []string
	var prologue strings.Builder
	e.code = &prologue
	var sret string
	if cABI(fn) {
		_, sret = e.cResult(fn.Result)
	} else if check.LargeArray(fn.Result) {
		sret = e.largeResult(fn.Result)
	}
	if sret != "" {
		e.sret = "%sret"
		if !fn.Extern {
			sret += " " + e.sret
		}
		params = append(params, sret)
	}
	for _, param := range fn.Params {
		if !hasValue(param) {
			if cABI(fn) {
				e.fail("unit parameter in C ABI function")
			}
			continue
		}
		decl := e.parameterType(param.Type, fn)
		if !fn.Extern {
			name := valueName(param)
			if cABI(fn) {
				if pass, abi := e.cClass(param.Type, false); pass != cDirect {
					// T16: rebuild the struct value from its C ABI form.
					raw := name + ".c"
					e.fromC(name, raw, param.Type, pass, abi)
					name = raw
				}
			}
			decl += " " + name
		}
		params = append(params, decl)
	}
	signature := fmt.Sprintf("%s %s(%s)", e.resultType(fn), symbol(fn), strings.Join(params, ", "))
	if fn.Extern {
		// A13, A18, G11: compatible declarations of one C symbol share one
		// LLVM declaration; the checker rejects incompatible ones.
		sym := symbol(fn)
		if prev, ok := e.declared[sym]; ok {
			if prev != signature {
				e.fail("conflicting declarations of the C symbol %s", sym)
			}
			return
		}
		e.declared[sym] = signature
		fmt.Fprintf(out, "declare %s\n", signature)
		return
	}
	if len(fn.Blocks) == 0 {
		e.fail("function has no entry block")
		return
	}
	linkage, section := "", ""
	if fn.PrivateSymbol != "" {
		linkage = "private "
		if e.retainInSection {
			// J43: retain these definitions at link time as llvm.used does.
			section = ` section "__TEXT,__pert_retain,regular,pure_instructions+no_dead_strip"`
		}
	} else if fn.Exported == "" {
		linkage = "internal "
	}
	fmt.Fprintf(out, "define %s%s%s {\n", linkage, signature, section)

	// Emit bodies first to learn the actual predecessor labels after checks.
	bodies := make([]strings.Builder, len(fn.Blocks))
	for i, b := range fn.Blocks {
		e.code = &bodies[i]
		e.label = blockName(b)
		if i == 0 {
			for _, slot := range fn.Slots {
				switch {
				case slot.Static != nil:
					e.static(slot)
				case slot.Ref == nil:
					e.emitValue(slotName(slot), "alloca %s", e.storageType(slot.Type))
				}
			}
		}
		for _, op := range b.Ops {
			e.operation(op)
			if e.err != nil {
				return
			}
		}
		e.terminator(b.Term)
		if e.err != nil {
			return
		}
	}
	for i, b := range fn.Blocks {
		fmt.Fprintf(out, "%s:\n", blockName(b))
		if i > 0 {
			e.phis(out, b)
		} else {
			out.WriteString(e.allocas.String())
			out.WriteString(prologue.String())
		}
		out.WriteString(bodies[i].String())
	}
	out.WriteString("}\n")
}

func (e *emitter) phis(out *strings.Builder, b *ir.Block) {
	for i, p := range b.Params {
		if !hasValue(p) {
			continue
		}
		typ := e.valueType(p.Type)
		var incoming []string
		for _, edge := range e.incoming[b] {
			incoming = append(incoming, fmt.Sprintf("[ %s, %%%s ]", valueName(edge.args[i]), edge.from))
		}
		if len(incoming) == 0 {
			// LLVM has no empty phi. This block has no path from entry.
			fmt.Fprintf(out, "  %s = freeze %s poison\n", valueName(p), typ)
			continue
		}
		fmt.Fprintf(out, "  %s = phi %s %s\n", valueName(p), typ, strings.Join(incoming, ", "))
	}
}

func (e *emitter) addEdge(from string, to *ir.Block, args []*ir.Value) {
	if len(args) != len(to.Params) {
		e.fail("edge to %s has %d arguments for %d parameters", blockName(to), len(args), len(to.Params))
		return
	}
	if len(args) > 0 {
		e.incoming[to] = append(e.incoming[to], edge{from, args})
	}
}

func (e *emitter) terminator(term ir.Term) {
	switch t := term.(type) {
	case *ir.Jump:
		e.addEdge(e.label, t.To, t.Args)
		e.line("br label %%%s", blockName(t.To))
	case *ir.Branch:
		from := e.label
		elseLabel := blockName(t.Else)
		if t.Then == t.Else && len(t.Else.Params) > 0 {
			// Two edges from one LLVM predecessor cannot pass distinct values.
			elseLabel = e.freshLabel("edge")
		}
		e.line("br i1 %s, label %%%s, label %%%s", valueName(t.Cond), blockName(t.Then), elseLabel)
		e.addEdge(from, t.Then, t.ThenArgs)
		if elseLabel != blockName(t.Else) {
			e.start(elseLabel)
			e.line("br label %%%s", blockName(t.Else))
		}
		e.addEdge(e.label, t.Else, t.ElseArgs)
	case *ir.Switch:
		e.switchTerm(t)
	case *ir.Return:
		switch {
		case !hasValue(t.Value):
			e.line("ret void")
		case e.sret != "":
			e.storeValue(t.Value.Type, valueName(t.Value), e.sret)
			e.line("ret void")
		case !cABI(e.fn):
			e.line("ret %s %s", e.storageType(t.Value.Type), valueName(t.Value))
		default:
			typ := t.Value.Type
			pass, abi := e.cClass(typ, true)
			switch pass {
			case cDirect:
				e.line("ret %s %s", e.storageType(typ), valueName(t.Value))
			default:
				e.line("ret %s %s", abi, e.toC(valueName(t.Value), typ, pass, abi))
			}
		}
	case *ir.Trap:
		e.trap(t.Kind, t.Site)
	default:
		e.fail("missing or unsupported terminator %T", term)
	}
}

func (e *emitter) switchTerm(t *ir.Switch) {
	if len(t.Values) != len(t.Cases) {
		e.fail("switch case values and targets differ in count")
		return
	}
	var fallback string
	if t.Default == nil {
		fallback = e.freshLabel("exhaustive")
	} else {
		fallback = blockName(t.Default)
		e.addEdge(e.label, t.Default, nil)
	}
	typ := e.storageType(t.Value.Type)
	e.line("switch %s %s, label %%%s [", typ, valueName(t.Value), fallback)
	for i, target := range t.Cases {
		e.addEdge(e.label, target, nil)
		e.line("  %s %d, label %%%s", typ, t.Values[i], blockName(target))
	}
	e.line("]")
	if t.Default == nil {
		e.start(fallback)
		e.line("unreachable")
	}
}

// I14-I16: keep each check and its own trap site in execution order.
// E11, B10: the site's kind and span are a constant record linked into the
// build, so they survive optimization; E12, C1: the trap helper writes that
// record to standard error and then aborts, without allocating.
func (e *emitter) trap(kind string, site source.Span) {
	name, record := e.linkTrapRecord(kind, site, "")
	e.endTrap("@"+name, strconv.Itoa(len(record)))
}

func (e *emitter) linkTrapRecord(kind string, site source.Span, suffix string) (string, string) {
	path := ""
	if site.File != nil {
		path = site.File.Path
	}
	comment := fmt.Sprintf("%s %s:%d-%d", kind, path, site.Start, site.End)
	comment = strings.ReplaceAll(strings.ReplaceAll(comment, "\n", `\n`), "\r", `\r`)
	record := trapRecord(kind, path, site)
	if suffix != "" {
		record = strings.TrimSuffix(record, "}\n") + suffix
	}
	name, ok := e.traps[record]
	if !ok {
		name = "pert.trap." + strconv.Itoa(len(e.traps)+1)
		e.traps[record] = name
		e.intrinsics[name] = fmt.Sprintf("@%s = private unnamed_addr constant [%d x i8] c\"%s\"\n", name, len(record), llvmBytes(record))
	}
	e.line("; trap %s", comment)
	return name, record
}

func (e *emitter) endTrap(record, length string) {
	e.line("call void @pert.trap(ptr %s, i64 %s)", record, length)
	e.line("unreachable")
	e.intrinsics["pert.trap"] = trapHelper
	e.intrinsics["write"] = "declare i64 @write(i32, ptr, i64)\n"
	e.intrinsics["abort"] = "declare void @abort() cold noreturn nounwind\n"
}

// trapHelper reports one trap record on file descriptor 2 and terminates
// through abort, which raises SIGABRT on macOS (E12). It needs only the
// system's write and abort.
const trapHelper = `define internal void @pert.trap(ptr %record, i64 %length) cold noinline noreturn nounwind {
  %written = call i64 @write(i32 2, ptr %record, i64 %length)
  call void @abort()
  unreachable
}
`

// trapRecord is the evidence line of one trap site: the prefix "pert-trap ",
// then the kind (B10) and the span (D3) as the JSON object of the V20 trap
// without its termination, then a newline.
func trapRecord(kind, path string, site source.Span) string {
	var out bytes.Buffer
	out.WriteString("pert-trap ")
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(struct {
		Kind string `json:"kind"`
		Span []any  `json:"span"`
	}{kind, []any{path, site.Start, site.End}})
	return out.String()
}

func llvmBytes(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < ' ' || b > '~' || b == '"' || b == '\\' {
			fmt.Fprintf(&out, `\%02X`, b)
		} else {
			out.WriteByte(b)
		}
	}
	return out.String()
}

func (e *emitter) check(failed, kind string, site source.Span) {
	e.checkTrap(failed, func() { e.trap(kind, site) })
}

func (e *emitter) checkTrap(failed string, report func()) {
	trap := e.freshLabel("trap")
	next := e.freshLabel("check")
	e.line("br i1 %s, label %%%s, label %%%s", failed, trap, next)
	e.start(trap)
	report()
	e.start(next)
}
