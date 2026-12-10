package types

import "testing"

func TestStringAndIdentity(t *testing.T) {
	bytes := &Slice{Elem: Typ[U8]}
	view := &View{Seq: bytes, Origin: Origin{Kind: ParamOrigin, Name: "src"}}
	err := &Named{Obj: &TypeName{Name: "DecodeError", Module: "app::codec::hot", Kind: EnumType}}
	r := &Result{Ok: view, Err: err}
	if got := r.String(); got != "Result<View<Bytes> from src, DecodeError>" {
		t.Errorf("got %s", got)
	}
	if !Identical(r, &Result{Ok: &View{Seq: &Slice{Elem: Typ[U8]}, Origin: view.Origin}, Err: &Named{Obj: err.Obj}}) {
		t.Error("structural identity")
	}
	if Identical(&Array{Elem: Typ[U8], Len: 4}, &Array{Elem: Typ[U8], Len: 5}) {
		t.Error("array length is part of identity (T31)")
	}
	if Identical(view, &View{Seq: bytes}) {
		t.Error("origin is part of identity")
	}
	other := &Named{Obj: &TypeName{Name: "DecodeError", Module: "app::x", Kind: EnumType}}
	if Identical(err, other) {
		t.Error("nominal types differ by declaration")
	}
	if ByName["usize"] != Typ[Usize] || ByName["()"] != nil || !IsSigned(Typ[Isize]) || IsInteger(Typ[Bool]) {
		t.Error("basics")
	}
	if got := (&RawPtr{Elem: &RawPtr{Elem: Typ[U8]}}).String(); got != "RawPtr<RawPtr<u8>>" {
		t.Errorf("got %s", got)
	}
}
