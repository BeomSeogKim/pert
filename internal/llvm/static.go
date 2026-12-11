package llvm

import (
	"fmt"
	"strconv"
	"strings"

	"pert/internal/ir"
	"pert/internal/types"
)

// B1, T35: a constant kept in static storage is one private, read-only
// global per declaration, shared by every function that names it.
func staticName(s *ir.Slot) string {
	return "@" + strconv.Quote("pert.const."+s.Name)
}

func (e *emitter) static(s *ir.Slot) {
	name := staticName(s)
	if _, done := e.intrinsics[name]; done {
		return
	}
	e.intrinsics[name] = fmt.Sprintf("%s = private unnamed_addr constant %s\n", name, e.constInit(s.Static))
}

// constInit renders a typed LLVM constant: the storage type, then the value.
func (e *emitter) constInit(c *ir.StaticValue) string {
	typ := e.storageType(c.Type)
	if v, ok := c.Type.(*types.View); ok && v.Seq == types.Typ[types.Text] {
		// T14, B1: use the same literal storage as text operands in code.
		name, length := e.textStorage(c.Lit)
		return fmt.Sprintf("%s { ptr @%s, i64 %d }", typ, name, length)
	}
	switch {
	case unit(c.Type), c.Zero && (isAggregate(c.Type) || payloadVariant(c.Type)):
		return typ + " zeroinitializer"
	case payloadVariant(c.Type):
		return typ + " " + e.variantInit(c)
	case isFloat(c.Type):
		bits, ok := floatBits(c.Lit)
		if !ok {
			e.fail("invalid float constant %q", c.Lit)
		}
		return typ + " " + bits
	case c.Repeat != 0:
		// T9: check bounded the elements written out (CONST.0004).
		elem := e.constInit(c.Elems[0])
		parts := make([]string, c.Repeat)
		for i := range parts {
			parts[i] = elem
		}
		return typ + " [" + strings.Join(parts, ", ") + "]"
	case c.Elems != nil || isAggregate(c.Type):
		if len(c.Elems) == 0 {
			return typ + " zeroinitializer"
		}
		parts := make([]string, len(c.Elems))
		for i, elem := range c.Elems {
			parts[i] = e.constInit(elem)
		}
		if _, array := c.Type.(*types.Array); array {
			return typ + " [" + strings.Join(parts, ", ") + "]"
		}
		return typ + " { " + strings.Join(parts, ", ") + " }"
	}
	return typ + " " + c.Lit
}

func isAggregate(t types.Type) bool {
	switch t := t.(type) {
	case *types.Array:
		return true
	case *types.Named:
		return t.Obj.Kind == types.StructType
	}
	return false
}

// payloadVariant reports a variant type stored as a tag and payloads:
// Option, Result, or an enum with payloads (T19, T20, T22).
func payloadVariant(t types.Type) bool {
	switch t := t.(type) {
	case *types.Option, *types.Result:
		return true
	case *types.Named:
		return t.Obj.Kind == types.EnumType && !fieldlessVariant(t)
	}
	return false
}

// variantInit renders the storage of a variant constant: the tag, the
// active variant's payloads at their fields, and zero in every other field.
func (e *emitter) variantInit(c *ir.StaticValue) string {
	var members []types.Type
	switch t := c.Type.(type) {
	case *types.Option:
		members = []types.Type{types.Typ[types.U8], t.Elem}
	case *types.Result:
		members = []types.Type{types.Typ[types.U8], t.Ok, t.Err}
	case *types.Named:
		members = []types.Type{types.Typ[types.U8]}
		for _, v := range t.Obj.Variants {
			members = append(members, v.Payloads...)
		}
	}
	tag, err := strconv.Atoi(c.Lit)
	if err != nil {
		e.fail("invalid variant constant %q", c.Lit)
		return ""
	}
	parts := make([]string, len(members))
	parts[0] = "i8 " + c.Lit
	for i := 1; i < len(members); i++ {
		parts[i] = e.storageType(members[i]) + " zeroinitializer"
	}
	for j, payload := range c.Elems {
		parts[payloadField(c.Type, tag, j)] = e.constInit(payload)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}
