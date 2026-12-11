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
	switch {
	case unit(c.Type), c.Zero && isAggregate(c.Type):
		return typ + " zeroinitializer"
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
