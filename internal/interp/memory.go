package interp

import (
	"encoding/binary"
	"fmt"
	"slices"

	"pert/internal/types"
)

// Region is one byte allocation. Pointer stores retain their provenance
// separately from the byte representation, which the subset cannot inspect.
type Region struct {
	bytes    []byte
	pointers map[uint64]Address
	dead     bool
}

// NewRegion copies explicit input bytes into a live region.
func NewRegion(data []byte) *Region {
	return &Region{bytes: slices.Clone(data)}
}

// NewPointerCell creates the initialized eight-byte storage of a pointer.
func NewPointerCell(value Address) *Region {
	return &Region{bytes: make([]byte, 8), pointers: map[uint64]Address{0: value}}
}

// Bytes returns a copy of the region's scalar bytes.
func (r *Region) Bytes() []byte { return slices.Clone(r.bytes) }

// PointerAt returns the pointer stored in an output cell, if any.
func (r *Region) PointerAt(offset uint64) (Address, bool) {
	p, ok := r.pointers[offset]
	return p, ok
}

// Address represents a region and byte offset, or null when both are zero
// (I22, I23). A one-past address is allowed for an empty view.
type Address struct {
	Region *Region
	Offset uint64
}

func byteView(t types.Type) bool {
	switch t := t.(type) {
	case *types.Slice:
		return t.Elem == u8
	case *types.View:
		if array, ok := t.Seq.(*types.Array); ok {
			return array.Elem == u8
		}
		return byteView(t.Seq)
	}
	return false
}

func length(v Value) (Value, error) {
	if array, ok := v.Type.(*types.Array); ok && array.Elem == u8 {
		return Value{Type: size, Bits: array.Len}, nil
	}
	if byteView(v.Type) {
		return Value{Type: size, Bits: v.Length}, nil
	}
	return Value{}, fmt.Errorf("unsupported length operand %s", v.Type)
}

// I10, A28-A30, B9: invalid trusted accesses make a fixture unavailable.
func (p Address) bytesAt(start, count uint64) ([]byte, error) {
	if p == (Address{}) && start == 0 && count == 0 {
		return nil, nil
	}
	if p.Region != nil && !p.Region.dead {
		n := uint64(len(p.Region.bytes))
		if p.Offset <= n && start <= n-p.Offset && count <= n-p.Offset-start {
			lo := p.Offset + start
			for off := range p.Region.pointers {
				if count != 0 && lo < off+8 && off < lo+count {
					return nil, fmt.Errorf("byte access overlaps a pointer cell")
				}
			}
			return p.Region.bytes[lo : lo+count], nil
		}
	}
	return nil, fmt.Errorf("invalid memory range at byte offset %d (+%d, length %d)", p.Offset, start, count)
}

func rawStore(dst, value Value) (Value, error) {
	ptr, ok := dst.Type.(*types.RawPtr)
	if !ok || !conforms(value, ptr.Elem) || dst.Address.Offset%8 != 0 {
		return Value{}, fmt.Errorf("invalid raw_store destination or value")
	}
	p := dst.Address
	if p.Region == nil || p.Region.dead || p.Offset > uint64(len(p.Region.bytes)) ||
		uint64(len(p.Region.bytes))-p.Offset < 8 {
		return Value{}, fmt.Errorf("invalid raw_store range")
	}
	switch t := value.Type.(type) {
	case *types.RawPtr:
		if t.Elem != u8 {
			return Value{}, fmt.Errorf("unsupported raw_store type %s", t)
		}
		if p.Region.pointers == nil {
			p.Region.pointers = make(map[uint64]Address)
		}
		p.Region.pointers[p.Offset] = value.Address
	default:
		if t != size {
			return Value{}, fmt.Errorf("unsupported raw_store type %s", t)
		}
		delete(p.Region.pointers, p.Offset)
		binary.LittleEndian.PutUint64(p.Region.bytes[p.Offset:p.Offset+8], value.Bits)
	}
	return Value{Type: unit}, nil
}
