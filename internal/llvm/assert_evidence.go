package llvm

import (
	"fmt"
	"strings"

	"pert/internal/ir"
	"pert/internal/types"
)

const (
	// AssertOperandsMarker ends the build-linked prefix of an X6 trap.
	AssertOperandsMarker = `,"operands":[`
	// AssertOperandMaxBytes bounds the rendering of one operand.
	// At depth three with four children per node, at most 21 nodes
	// contribute up to 160 bytes each and 64 children are elided.
	AssertOperandMaxBytes = 4096
	assertPartsLimit      = 4
	assertNameLimit       = 24
	assertRenderDepth     = 3
)

// X6, E11, C1: report both already evaluated values in a single record.
// The kind and span prefix is build-linked. Rendering uses bounded stack
// storage only, and only along the failure path.
func (e *emitter) assertionTrap(op *ir.Op) {
	name, record := e.linkTrapRecord("assert_failed", op.Site, AssertOperandsMarker)
	const end = "\"]}\n"
	buffer := e.temp("alloca i8, i64 %d, align 1", len(record)+2*AssertOperandMaxBytes+len(`"","`)+len(end))
	const memcpy = "llvm.memcpy.p0.p0.i64"
	e.intrinsics[memcpy] = "declare void @" + memcpy + "(ptr, ptr, i64, i1)\n"
	e.line("call void @%s(ptr %s, ptr @%s, i64 %d, i1 false)", memcpy, buffer, name, len(record))
	out := e.assertAdvance(buffer, len(record))
	for i, arg := range op.Args[:2] {
		sep := `"`
		if i == 1 {
			sep = `","`
		}
		out = e.assertValue(e.assertText(out, sep), arg.Type, valueName(arg), assertRenderDepth)
	}
	out = e.assertText(out, end)
	startAddress := e.temp("ptrtoint ptr %s to i64", buffer)
	endAddress := e.temp("ptrtoint ptr %s to i64", out)
	length := e.temp("sub i64 %s, %s", endAddress, startAddress)
	e.endTrap(buffer, length)
}

func (e *emitter) assertText(out, text string) string {
	e.line("store [%d x i8] c\"%s\", ptr %s, align 1", len(text), llvmBytes(text), out)
	return e.assertAdvance(out, len(text))
}

func (e *emitter) assertAdvance(out string, length int) string {
	return e.temp("getelementptr inbounds i8, ptr %s, i64 %d", out, length)
}

func (e *emitter) assertValue(out string, t types.Type, v string, depth int) string {
	if depth == 0 {
		return e.assertText(out, "...")
	}
	if width := integerWidth(t); width > 0 {
		v = e.assertExtend(v, width, types.IsSigned(t))
		if types.IsSigned(t) {
			negative := e.temp("icmp slt i64 %s, 0", v)
			magnitude := e.temp("sub i64 0, %s", v)
			v = e.temp("select i1 %s, i64 %s, i64 %s", negative, magnitude, v)
			e.line("store i8 45, ptr %s", out)
			width := e.temp("zext i1 %s to i64", negative)
			out = e.temp("getelementptr inbounds i8, ptr %s, i64 %s", out, width)
		}
		return e.assertNumber(out, v, 10)
	}
	if isFloat(t) {
		width := 64
		if t == types.Typ[types.F32] {
			width = 32
		}
		bits := e.temp("bitcast %s %s to i%d", e.storageType(t), v, width)
		bits = e.assertExtend(bits, width, false)
		out = e.assertText(out, t.String()+"(0x")
		return e.assertText(e.assertNumber(out, bits, 16), ")")
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind {
		case types.Bool:
			return e.assertBool(out, v)
		case types.Char:
			return e.assertNumber(e.assertText(out, "U+"), e.assertExtend(v, 32, false), 16)
		case types.Unit:
			return e.assertText(out, "()")
		}
	case *types.Array:
		return e.assertFields(out, t, v, "[", "]", t.Len, depth, func(i int) (types.Type, string, int) {
			return t.Elem, "", i
		})
	case *types.Named:
		name := boundedAssertName(t.Obj.Name)
		if t.Obj.Kind == types.EnumType {
			return e.assertVariant(out, t, v, name, t.Obj.Variants, depth)
		}
		return e.assertFields(out, t, v, name+"{", "}", uint64(len(t.Obj.Fields)), depth, func(i int) (types.Type, string, int) {
			field := t.Obj.Fields[i]
			return field.Type, boundedAssertName(field.Name) + ": ", i
		})
	case *types.Option:
		return e.assertVariant(out, t, v, "", []*types.Variant{{Name: "None"}, {Name: "Some", Payloads: []types.Type{t.Elem}}}, depth)
	case *types.Result:
		return e.assertVariant(out, t, v, "", []*types.Variant{{Name: "Ok", Payloads: []types.Type{t.Ok}}, {Name: "Err", Payloads: []types.Type{t.Err}}}, depth)
	}
	e.fail("unsupported assert_eq rendering for %s", t)
	return out
}

func (e *emitter) assertExtend(v string, width int, signed bool) string {
	if width == 64 {
		return v
	}
	extend := "zext"
	if signed {
		extend = "sext"
	}
	return e.temp("%s i%d %s to i64", extend, width, v)
}

func (e *emitter) assertBool(out, value string) string {
	yes, no, done := e.freshLabel("render"), e.freshLabel("render"), e.freshLabel("rendered")
	e.line("br i1 %s, label %%%s, label %%%s", value, yes, no)
	e.start(yes)
	trueEnd := e.assertText(out, "true")
	e.line("br label %%%s", done)
	e.start(no)
	falseEnd := e.assertText(out, "false")
	e.line("br label %%%s", done)
	e.start(done)
	return e.temp("phi ptr [ %s, %%%s ], [ %s, %%%s ]", trueEnd, yes, falseEnd, no)
}

func boundedAssertName(name string) string {
	if len(name) > assertNameLimit {
		return name[:assertNameLimit] + "..."
	}
	return name
}

func (e *emitter) assertFields(out string, t types.Type, v, open, close string, count uint64, depth int, field func(int) (types.Type, string, int)) string {
	out = e.assertText(out, open)
	layout := e.storageType(t)
	for i := 0; i < int(min(count, assertPartsLimit)); i++ {
		if i != 0 {
			out = e.assertText(out, ", ")
		}
		typ, name, index := field(i)
		if name != "" {
			out = e.assertText(out, name)
		}
		member := ""
		if depth > 1 && !unit(typ) {
			member = e.temp("extractvalue %s %s, %d", layout, v, index)
		}
		out = e.assertValue(out, typ, member, depth-1)
	}
	if count > assertPartsLimit {
		out = e.assertText(out, ", ...")
	}
	return e.assertText(out, close)
}

func (e *emitter) assertVariant(out string, t types.Type, v, name string, variants []*types.Variant, depth int) string {
	if len(variants) == 0 {
		// An empty enum has no value that can reach this path.
		return e.assertText(out, name+"(...)")
	}
	tag := v
	if !fieldlessVariant(t) {
		tag = e.temp("extractvalue %s %s, 0", e.storageType(t), v)
	}
	if len(variants) > assertPartsLimit {
		out = e.assertText(out, name+"#")
		out = e.assertNumber(out, e.assertExtend(tag, 8, false), 10)
		return e.assertText(out, "(...)")
	}
	prefix := ""
	if name != "" {
		prefix = name + "::"
	}
	done, invalid := e.freshLabel("rendered"), e.freshLabel("invalid_tag")
	labels := make([]string, len(variants))
	e.line("switch i8 %s, label %%%s [", tag, invalid)
	for i := range labels {
		labels[i] = e.freshLabel("render_variant")
		e.line("  i8 %d, label %%%s", i, labels[i])
	}
	e.line("]")
	e.start(invalid)
	e.line("unreachable")

	var incoming []string
	for i, variant := range variants {
		e.start(labels[i])
		start := prefix + boundedAssertName(variant.Name)
		end := ""
		if len(variant.Payloads) == 0 {
			end = e.assertText(out, start)
		} else {
			end = e.assertFields(out, t, v, start+"(", ")", uint64(len(variant.Payloads)), depth, func(j int) (types.Type, string, int) {
				return variant.Payloads[j], "", payloadField(t, i, j)
			})
		}
		incoming = append(incoming, fmt.Sprintf("[ %s, %%%s ]", end, e.label))
		e.line("br label %%%s", done)
	}
	e.start(done)
	return e.temp("phi ptr %s", strings.Join(incoming, ", "))
}

func (e *emitter) assertNumber(out, value string, radix int) string {
	const name = "pert.assert.number"
	e.intrinsics[name] = assertNumberHelper
	return e.temp("call ptr @%s(ptr %s, i64 %s, i64 %d)", name, out, value, radix)
}

// Count the digits, then fill them in reverse order and return the new
// cursor. The radix is 10 or 16, so at most 20 bytes are written.
const assertNumberHelper = `define internal ptr @pert.assert.number(ptr %out, i64 %value, i64 %radix) cold nounwind {
entry:
  br label %width
width:
  %probe = phi i64 [ %value, %entry ], [ %quotient, %width ]
  %count = phi i64 [ 0, %entry ], [ %length, %width ]
  %quotient = udiv i64 %probe, %radix
  %length = add i64 %count, 1
  %more = icmp ne i64 %quotient, 0
  br i1 %more, label %width, label %digits
digits:
  %remaining = phi i64 [ %value, %width ], [ %next, %digits ]
  %cursor = phi i64 [ %length, %width ], [ %offset, %digits ]
  %offset = sub i64 %cursor, 1
  %digit = urem i64 %remaining, %radix
  %byte = trunc i64 %digit to i8
  %decimal = icmp ult i8 %byte, 10
  %numeric = add i8 %byte, 48
  %alphabetic = add i8 %byte, 87
  %ascii = select i1 %decimal, i8 %numeric, i8 %alphabetic
  %address = getelementptr inbounds i8, ptr %out, i64 %offset
  store i8 %ascii, ptr %address
  %next = udiv i64 %remaining, %radix
  %done = icmp eq i64 %offset, 0
  br i1 %done, label %return, label %digits
return:
  %end = getelementptr inbounds i8, ptr %out, i64 %length
  ret ptr %end
}
`
