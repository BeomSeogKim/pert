package check

import (
	"fmt"
	"math/bits"

	"pert/internal/syntax"
	"pert/internal/types"
)

// prepareLayout completes the by-value declarations that a query needs.
// Layout itself diagnoses by-value cycles (T32). Re-entering a shape
// during its elaboration is a cycle in required constant evaluation (I19).
func (c *typeChecker) prepareLayout(t types.Type, seen map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Array:
		return c.prepareLayout(t.Elem, seen)
	case *types.Option:
		return c.prepareLayout(t.Elem, seen)
	case *types.Result:
		return c.prepareLayout(t.Ok, seen) && c.prepareLayout(t.Err, seen)
	case *types.Named:
		if seen[t.Obj] || t.Obj.Decl == nil {
			return true
		}
		seen[t.Obj] = true
		switch d := t.Obj.Decl.(type) {
		case *syntax.StructDecl:
			if !c.shape(c.info.Defs[d.Name].(*TypeObj)) {
				return false
			}
		case *syntax.EnumDecl:
			if !c.shape(c.info.Defs[d.Name].(*TypeObj)) {
				return false
			}
		}
		for _, field := range t.Obj.Fields {
			if !c.prepareLayout(field.Type, seen) {
				return false
			}
		}
		for _, variant := range t.Obj.Variants {
			for _, payload := range variant.Payloads {
				if !c.prepareLayout(payload, seen) {
					return false
				}
			}
		}
	}
	return true
}

// LayoutState classifies the result of a layout query (T17, T32).
type LayoutState int

const (
	Sized       LayoutState = iota
	Unsized                 // T32: bare Slice or Text, a by-value cycle, or no usize fit
	Unknown                 // a type left invalid by an earlier diagnostic
	Unsupported             // a layout stage 0 does not define
)

// Layout gives the size and alignment of t on a v0 target whose pointers
// and usize have ptrBits bits. T15 places struct fields in order at their
// alignment and rounds the size to the largest one; on every v0 target
// this is the C layout T16 requires of a @repr(C) struct, whose permitted
// fields have their C size and alignment. Option, Result and an enum with
// payloads use the native encoding of the LLVM backend: a u8 tag followed
// by the payloads (T20).
func Layout(t types.Type, ptrBits int) (size, align uint64, state LayoutState) {
	return newLayouts(ptrBits).of(t)
}

func newLayouts(ptrBits int) layouts {
	return layouts{ptr: uint64(ptrBits / 8), max: ^uint64(0) >> (64 - ptrBits), active: map[*types.TypeName]bool{}}
}

// FieldOffset gives the offset of the field with index i of the struct n
// under Layout.
func FieldOffset(n *types.Named, i, ptrBits int) (offset uint64, state LayoutState) {
	if _, _, state := Layout(n, ptrBits); state != Sized {
		return 0, state
	}
	l := newLayouts(ptrBits)
	fields := make([]types.Type, i+1)
	for j := range fields {
		fields[j] = n.Obj.Fields[j].Type
	}
	_, _, offsets, state := l.record(fields)
	return offsets[i], state
}

type layouts struct {
	ptr    uint64
	max    uint64 // the largest usize (T32)
	active map[*types.TypeName]bool
}

func (l layouts) of(t types.Type) (size, align uint64, state LayoutState) {
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind {
		case types.Invalid:
			return 0, 0, Unknown
		case types.I8, types.U8, types.Bool:
			return 1, 1, Sized
		case types.I16, types.U16:
			return 2, 2, Sized
		case types.I32, types.U32, types.F32, types.Char:
			return 4, 4, Sized
		case types.I64, types.U64, types.F64:
			return 8, 8, Sized
		case types.Isize, types.Usize:
			return l.ptr, l.ptr, Sized
		case types.Unit, types.Never:
			return 0, 1, Sized
		case types.Text:
			return 0, 0, Unsized
		}
	case *types.Slice:
		return 0, 0, Unsized
	case *types.RawPtr, *types.Func:
		return l.ptr, l.ptr, Sized
	case *types.View:
		return 2 * l.ptr, l.ptr, Sized // a start pointer and a usize length
	case *types.Array:
		size, align, state := l.of(t.Elem)
		if state != Sized {
			return 0, 0, state
		}
		hi, total := bits.Mul64(size, t.Len)
		if hi != 0 || total > l.max {
			return 0, 0, Unsized
		}
		return total, align, Sized
	case *types.Option:
		size, align, _, state := l.record([]types.Type{types.Typ[types.U8], t.Elem})
		return size, align, state
	case *types.Result:
		size, align, _, state := l.record([]types.Type{types.Typ[types.U8], t.Ok, t.Err})
		return size, align, state
	case *types.Named:
		return l.named(t)
	}
	return 0, 0, Unsupported
}

func (l layouts) named(t *types.Named) (size, align uint64, state LayoutState) {
	if IsBuffer(t) {
		return 4 * l.ptr, l.ptr, Sized
	}
	if IsAllocator(t) {
		return l.ptr, l.ptr, Sized
	}
	if IsAtomic(t) {
		return 4, 4, Sized // H14: the u32 representation
	}
	obj := t.Obj
	if obj.Kind == types.EnumType {
		// T20: the native encoding of an enum with payloads is a u8 tag
		// followed by every payload of every variant in declared order,
		// as the LLVM backend stores it; it carries no C guarantee.
		fields := []types.Type{types.Typ[types.U8]}
		for _, v := range obj.Variants {
			fields = append(fields, v.Payloads...)
		}
		if len(fields) > 1 {
			if l.active[obj] {
				return 0, 0, Unsized // T32: a by-value recursion cycle
			}
			l.active[obj] = true
			defer delete(l.active, obj)
			size, align, _, state = l.record(fields)
			return size, align, state
		}
		// T21: a @repr enum has the layout of its backing type.
		if d, ok := obj.Decl.(*syntax.EnumDecl); ok {
			if a := findAttr(d.Attrs, "repr"); a != nil && reprForm(a) == 'U' {
				name, _ := bare(a.Args[0])
				return l.of(types.ByName[name])
			}
		}
		// T20, G27: the backend uses a byte tag for fieldless enums
		// without an explicit representation, including built-in enums.
		return 1, 1, Sized
	}
	if obj.Decl == nil {
		return 0, 0, Unsupported // A1, A3, A27: opaque grants without a defined layout
	}
	if l.active[obj] {
		return 0, 0, Unsized // T32: a by-value recursion cycle
	}
	l.active[obj] = true
	defer delete(l.active, obj)
	fields := make([]types.Type, len(obj.Fields))
	for i, f := range obj.Fields {
		fields[i] = f.Type
	}
	size, align, _, state = l.record(fields)
	return size, align, state
}

// record lays out fields under T15, with the offset of each.
func (l layouts) record(fields []types.Type) (size, align uint64, offsets []uint64, state LayoutState) {
	align = 1
	offsets = make([]uint64, len(fields))
	for i, f := range fields {
		fs, fa, st := l.of(f)
		if st != Sized {
			return 0, 0, nil, st
		}
		start, ok := l.roundUp(size, fa)
		end, carry := bits.Add64(start, fs, 0)
		if !ok || carry != 0 || end > l.max {
			return 0, 0, nil, Unsized
		}
		offsets[i], size = start, end
		align = max(align, fa)
	}
	size, ok := l.roundUp(size, align)
	if !ok {
		return 0, 0, nil, Unsized
	}
	return size, align, offsets, Sized
}

// roundUp rounds n up to a multiple of align, a power of two, within max.
func (l layouts) roundUp(n, align uint64) (uint64, bool) {
	r, carry := bits.Add64(n, align-1, 0)
	r &^= align - 1
	return r, carry == 0 && r <= l.max
}

// T17, T32, K12: a layout query consumes a type, and for offsetof a field
// name, and evaluates no operand; its value is a target-specific usize.
func (c *bodyChecker) layoutExpr(e *syntax.LayoutExpr) types.Type {
	t := c.annotation(e.Type)
	if c.decl && c.target.ID != "" && !c.prepareLayout(t, make(map[*types.TypeName]bool)) {
		c.layoutCycle(e) // I19: a required query re-entered a declaration type.
		return invalid
	}
	_, _, state := Layout(t, c.ptrBits)
	switch state {
	case Unknown:
		return invalid
	case Unsized:
		c.report("TYPE.0012", e.Sp, fmt.Sprintf("%s requires a sized type, found %s", e.Op, t))
		return invalid
	}
	if e.Op == "offsetof" {
		named, ok := t.(*types.Named)
		if !ok || named.Obj.Kind != types.StructType {
			c.report("TYPE.0012", e.Sp, fmt.Sprintf("offsetof requires a struct type, found %s", t))
			return invalid
		}
		field := structField(t, e.Field.Name)
		if field == nil {
			c.report("TYPE.0012", e.Field.Sp, fmt.Sprintf("%s has no field %s", t, e.Field.Name))
			return invalid
		}
		if !c.fieldAccessible(c.structModule(named), field) {
			c.report("NAME.0003", e.Field.Sp, fmt.Sprintf("field %s of %s is inaccessible", field.Name, t))
			return invalid
		}
	}
	if state == Unsupported {
		return c.unsupported(e.Sp, fmt.Sprintf("%s of %s", e.Op, t))
	}
	return bodySize
}

// LayoutValue gives the value of the layout query e, which Bodies has
// accepted, on a v0 target whose usize has ptrBits bits.
func LayoutValue(info *Info, e *syntax.LayoutExpr, ptrBits int) uint64 {
	t := info.TypeOf[e.Type]
	switch e.Op {
	case "sizeof":
		size, _, _ := Layout(t, ptrBits)
		return size
	case "alignof":
		_, align, _ := Layout(t, ptrBits)
		return align
	}
	named := t.(*types.Named)
	for i, f := range named.Obj.Fields {
		if f.Name == e.Field.Name {
			offset, _ := FieldOffset(named, i, ptrBits)
			return offset
		}
	}
	return 0
}
