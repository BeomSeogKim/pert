package interp

import (
	"fmt"
	"slices"

	"pert/internal/types"
)

// Value holds the typed observations of I22. Type selects the active fields:
// Bits for integers and bool, Bytes for byte arrays, Tag and Payload for
// variants, Address for pointers, and Address and Length for byte views.
type Value struct {
	Type    types.Type
	Bits    uint64
	Bytes   []byte
	Tag     int
	Payload *Value
	Address Address
	Length  uint64
}

func supported(t types.Type) bool {
	switch t := t.(type) {
	case *types.Basic:
		return types.IsInteger(t) || t == unit || t == boolType
	case *types.Array:
		return t.Elem == u8
	case *types.Slice, *types.View:
		return byteView(t)
	case *types.RawPtr:
		switch elem := t.Elem.(type) {
		case *types.RawPtr:
			return elem.Elem == u8
		default:
			return elem == u8 || elem == size
		}
	case *types.Option:
		return supported(t.Elem)
	case *types.Result:
		return supported(t.Ok) && supported(t.Err)
	case *types.Named:
		return t.Obj.Kind == types.EnumType && !slices.ContainsFunc(t.Obj.Variants, func(v *types.Variant) bool {
			return v.Payload != nil
		})
	}
	return false
}

// A read Bytes parameter and its view use the same reference representation.
func conforms(v Value, t types.Type) bool {
	if !supported(t) || !compatible(v.Type, t) {
		return false
	}
	switch t := t.(type) {
	case *types.Basic:
		if width := integerWidth(t); width != 0 {
			return v.Bits&bitMask(width) == v.Bits
		}
		return t == unit || v.Bits <= 1
	case *types.Array:
		return uint64(len(v.Bytes)) == t.Len
	case *types.Slice, *types.View:
		if view, ok := v.Type.(*types.View); ok {
			if array, ok := view.Seq.(*types.Array); ok && v.Length != array.Len {
				return false
			}
		}
		_, err := v.Address.bytesAt(0, v.Length)
		return err == nil
	case *types.Named, *types.Option, *types.Result:
		payload, ok := variantType(t, v.Tag)
		if payload == nil {
			return ok && v.Payload == nil
		}
		return ok && v.Payload != nil && conforms(*v.Payload, payload)
	case *types.RawPtr:
		p := v.Address
		return p == (Address{}) || p.Region != nil && !p.Region.dead && p.Offset <= uint64(len(p.Region.bytes))
	}
	return true
}

// Lowering may substitute a view origin at a call site, including in a result.
func compatible(a, b types.Type) bool {
	if types.Identical(a, b) || byteView(a) && byteView(b) {
		return true
	}
	switch a := a.(type) {
	case *types.Option:
		x, ok := b.(*types.Option)
		return ok && compatible(a.Elem, x.Elem)
	case *types.Result:
		x, ok := b.(*types.Result)
		return ok && compatible(a.Ok, x.Ok) && compatible(a.Err, x.Err)
	}
	return false
}

func variantType(t types.Type, tag int) (types.Type, bool) {
	switch t := t.(type) {
	case *types.Option:
		switch tag {
		case 0:
			return nil, true
		case 1:
			return t.Elem, true
		}
	case *types.Result:
		switch tag {
		case 0:
			return t.Ok, true
		case 1:
			return t.Err, true
		}
	case *types.Named:
		if t.Obj.Kind == types.EnumType && tag >= 0 && tag < len(t.Obj.Variants) {
			return t.Obj.Variants[tag].Payload, true
		}
	}
	return nil, false
}

func variant(t types.Type, tag int, args ...Value) (Value, error) {
	value := Value{Type: t, Tag: tag}
	payload, ok := variantType(t, tag)
	switch {
	case ok && payload == nil && len(args) == 0:
		return value, nil
	case ok && payload != nil && len(args) == 1 && conforms(args[0], payload):
		arg := args[0]
		arg.Type = payload
		value.Payload = &arg
		return value, nil
	default:
		return Value{}, fmt.Errorf("unsupported variant %d of %s", tag, t)
	}
}
