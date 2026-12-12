package check

import (
	"testing"

	"pert/internal/types"
)

func TestArrayStorageRecursiveTypes(t *testing.T) {
	name := &types.TypeName{Name: "S"}
	self := &types.Named{Obj: name}
	t.Run("zero-array", func(t *testing.T) {
		name.Fields = []*types.Field{{Type: &types.Array{Elem: self, Len: 0}}}
		if got := scalarElements(self); got != 0 {
			t.Errorf("scalar elements through a zero-length field = %d, want 0", got)
		}
		if LargeArray(self) {
			t.Error("a zero-length field does not make a large array")
		}
	})
	t.Run("array", func(t *testing.T) {
		name.Fields = []*types.Field{{Type: &types.Array{Elem: self, Len: 2}}}
		// T32: unsized; it stays off the large-array path, so emission
		// reaches the type and reports its layout.
		if LargeArray(self) {
			t.Error("a recursive array field does not make a large array")
		}
	})
	t.Run("local-option", func(t *testing.T) {
		name.Fields = []*types.Field{{Type: self}}
		if LargeArray(&types.Option{Elem: self}) {
			t.Error("a recursive field without array storage does not make a large array")
		}
	})
}

func TestArrayStorageSharedType(t *testing.T) {
	leaf := &types.TypeName{Name: "Leaf", Fields: []*types.Field{{
		Type: &types.Array{Elem: types.Typ[types.U8], Len: LargeElements / 2},
	}}}
	pair := &types.Named{Obj: &types.TypeName{Name: "Pair", Fields: []*types.Field{
		{Type: &types.Named{Obj: leaf}},
		{Type: &types.Named{Obj: leaf}},
	}}}
	if got := scalarElements(pair); got != LargeElements {
		t.Errorf("shared type contributes %d elements, want %d", got, LargeElements)
	}
	if LargeArray(pair) || !LargeArray(&types.Option{Elem: pair}) {
		t.Error("only the option with its additional tag crosses the large-array threshold")
	}
}
