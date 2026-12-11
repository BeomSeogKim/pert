package check

import (
	"strings"
	"testing"

	"pert/internal/syntax"
	"pert/internal/types"
)

func TestDeclTypesFuncTypes(t *testing.T) {
	src := `
import app::b;
fn a(x: read Bytes, y: write [u8; 0x10], z: Text) -> Option<char> { return None; }
@noalloc fn n(f: @noalloc fn(read Bytes) -> u8, g: fn(i: read Slice<u8>) -> View<Bytes> from i) {}
extern(C, "lib") fn e(p: RawPtr<u8>, n: usize) -> never;
fn s(x: read Bytes) -> View<Text> from static { return "a"; }
fn u(x: ()) -> () { }
fn q(x: b::Pt, y: Buffer, z: Buffer, a: BoundsError, o: target::Os) -> never {}
const K: u32 = 1;
`
	prog, c := declTypeCodes(t, map[string]string{"app::a": src, "app::b": "pub struct Pt { pub x: i32 }"})
	if c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	mod := prog.Packages[0].Modules[0]
	want := map[string]string{
		"a": "fn(read Bytes, write [u8; 16], Text) -> Option<char>",
		"n": "noalloc fn(noalloc fn(read Bytes) -> u8, fn(read Bytes) -> View<Bytes> from i) -> ()",
		"e": "fn(RawPtr<u8>, usize) -> never",
		"s": "fn(read Bytes) -> View<Text> from static",
		"u": "fn(()) -> ()",
		"q": "fn(Pt, Buffer, Buffer, BoundsError, target::Os) -> never",
	}
	for name, w := range want {
		if f := mod.Scope.Lookup(name).(*Func); f.Type == nil || f.Type.String() != w {
			t.Errorf("%s: got %v, want %s", name, f.Type, w)
		}
	}
	if k := mod.Scope.Lookup("K").(*Const); k.Type != types.Typ[types.U32] {
		t.Errorf("K: %v", k.Type)
	}
	q := mod.Scope.Lookup("q").(*Func).Type
	if q.Params[1].Type != q.Params[2].Type {
		t.Error("a prelude type name denotes one type")
	}
	if _, ok := q.Params[3].Type.(*types.Named); !ok {
		t.Error("BoundsError is nominal")
	}
}

func TestDeclTypesOrigins(t *testing.T) {
	prog, c := declTypeCodes(t, map[string]string{"app::a": "fn f(s: read Bytes) -> View<Bytes> from s {}\nfn g() -> View<Text> from static {}"})
	if c != "" {
		t.Fatal(c)
	}
	mod := prog.Packages[0].Modules[0]
	f := mod.Scope.Lookup("f").(*Func).Type.Result.(*types.View)
	g := mod.Scope.Lookup("g").(*Func).Type.Result.(*types.View)
	if f.Origin != (types.Origin{Kind: types.ParamOrigin, Name: "s"}) || g.Origin.Kind != types.StaticOrigin {
		t.Errorf("origins %v %v", f.Origin, g.Origin)
	}
}

func TestDeclTypesStructsAndEnums(t *testing.T) {
	src := `
pub struct S { pub a: u8, b: [Bytes; 2], c: Option<E> }
enum E { A, B(Result<u8, BoundsError>), C(S) }
@repr(u16)
enum R { X = 0, Y = 0xffff, Z = 1_0 }
`
	prog, c := declTypeCodes(t, map[string]string{"app::a": src})
	if c != "" {
		t.Fatal(c)
	}
	mod := prog.Packages[0].Modules[0]
	s := mod.Scope.Lookup("S").(*TypeObj).Named.Obj
	var got []string
	for _, f := range s.Fields {
		got = append(got, f.Name+":"+f.Type.String())
	}
	if strings.Join(got, " ") != "a:u8 b:[Bytes; 2] c:Option<E>" || s.Fields[0].Vis != syntax.Pub || s.Fields[1].Vis == syntax.Pub {
		t.Errorf("fields %v", got)
	}
	e := mod.Scope.Lookup("E").(*TypeObj).Named.Obj
	if e.Variants[0].Payload != nil || e.Variants[1].Payload.String() != "Result<u8, BoundsError>" || e.Variants[2].Payload.String() != "S" {
		t.Errorf("payloads %v %v %v", e.Variants[0].Payload, e.Variants[1].Payload, e.Variants[2].Payload)
	}
	if prog.Info.TypeOf[s.Decl.(*syntax.StructDecl).Fields[2].Type].String() != "Option<E>" {
		t.Error("TypeOf misses a struct field type")
	}
}

func TestDeclTypesDiagnostics(t *testing.T) {
	cases := []struct {
		mods map[string]string
		want string
	}{
		{map[string]string{"app::a": "fn f(x: Result<u8>) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: Bytes<u8>) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: View<Text>, y: View<Bytes>, z: View<Slice<u8>>) {}"}, ""},
		{map[string]string{"app::a": "fn f(x: View<View<Text>>) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: Buffer<u8>) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: Some) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "enum E { A }\nfn f(x: E::A) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: target::Nope) {}"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(x: target::Os) {}"}, ""},
		{map[string]string{"app::a": "fn f(x: Option<Widget>) {}"}, ""},
		{map[string]string{"app::a": "fn f(x: read [u8; 4usize], y: [u8; 0]) {}"}, ""},
		// D6, R09-9: typing reports these in Bodies (TestRequiredConstForms).
		{map[string]string{"app::a": "fn f(x: read [u8; 4u8]) {}"}, ""},
		{map[string]string{"app::a": "const N: u8 = 4;\nfn f(x: read [u8; N]) {}"}, ""},
		{map[string]string{"app::a": "const M: usize = 2;\nconst N: usize = M;\nfn f(x: read [u8; N]) {}"}, ""},
		{map[string]string{"app::a": "fn g() {}\nfn f(x: read [u8; g]) {}"}, "CONST.0002"}, // T35: a function value
		{map[string]string{"app::a": "fn f(x: read [u8; 99999999999999999999999]) {}"}, "TYPE.0003"},
		{map[string]string{"app::a": "fn f(x: read [u8; M]) {}"}, ""},
		{map[string]string{"app::a": "const N: [u8; N] = 1;"}, "CONST.0001"},
		{map[string]string{"app::a": "import app::b;\nfn f(x: read [u8; b::N]) {}", "app::b": "pub const N: usize = 8;"}, ""},
		{map[string]string{"app::a": "import app::b;\nfn f(x: read [u8; b::N]) {}", "app::b": "pub const N: usize = 2 * 4;"}, ""},
		{map[string]string{"app::a": "const N: Option = 1;"}, "TYPE.0006"},
		{map[string]string{"app::a": "struct S { x: Option }"}, "TYPE.0006"},
		{map[string]string{"app::a": "enum E { A(Option) }"}, "TYPE.0006"},
		{map[string]string{"app::a": "fn f(g: fn(x: Option) -> View<u8>) {}"}, "TYPE.0006 TYPE.0006"},
		{map[string]string{"app::a": "@repr(u8)\nenum E { A = 0, B = 0, C = 0 }"}, "TYPE.0018 TYPE.0018"},
		{map[string]string{"app::a": "@repr(u8)\nenum E { A = -1 }"}, "TYPE.0019"},
		{map[string]string{"app::a": "@repr(u8)\nenum E { A = 0, B = 0u8 }"}, "TYPE.0018"},
		{map[string]string{"app::a": "fn f(x: target::Os::Linux, y: read [u8; target::x]) {}"}, "TYPE.0006 NAME.0001"}, // Q35 (T152)
		{map[string]string{"app::a": "@repr(u8)\nenum E { A = 1 + 1 }"}, ""},
		{map[string]string{"app::a": "@repr(u8)\nenum E { A = 0, B(u8) }"}, ""},
		{map[string]string{"app::a": "@repr(i8)\nenum E { A = 200 }"}, ""},
		{map[string]string{"app::a": "@repr(C)\nenum E { A }"}, ""},
		{map[string]string{"app::a": "@repr(u64)\nenum E { A = 18446744073709551615, B = 18446744073709551616 }"}, "TYPE.0019"},
		{map[string]string{"app::a": "fn f(x: Option<u8, u8>) {}\nenum E { A = 1 }", "app::b": "fn g(y: View<u8>) {}"}, "TYPE.0006 TYPE.0016 TYPE.0006"},
	}
	for _, c := range cases {
		if _, got := declTypeCodes(t, c.mods); got != c.want {
			t.Errorf("%v: got %q, want %q", c.mods, got, c.want)
		}
	}
}

func TestDeclTypesRecordsEverySyntaxType(t *testing.T) {
	prog, _ := declTypeCodes(t, map[string]string{"app::a": "fn f(x: Option<View<Bytes>>, g: fn(u8) -> [u8; 2]) -> Widget {}"})
	f := prog.Packages[0].Modules[0].File.Decls[0].(*syntax.FnDecl)
	n := 0
	var walk func(syntax.Type)
	walk = func(typ syntax.Type) {
		if typ == nil {
			return
		}
		n++
		if prog.Info.TypeOf[typ] == nil {
			t.Errorf("no type for %T", typ)
		}
		switch typ := typ.(type) {
		case *syntax.NamedType:
			for _, a := range typ.Args {
				walk(a)
			}
		case *syntax.ArrayType:
			walk(typ.Elem)
		case *syntax.FnType:
			for _, p := range typ.Params {
				walk(p.Type)
			}
			walk(typ.Result)
		}
	}
	for _, p := range f.Params {
		walk(p.Type)
	}
	walk(f.Result)
	if n != 8 || prog.Info.TypeOf[f.Result] != types.Type(types.Typ[types.Invalid]) {
		t.Errorf("walked %d types; Widget is %v", n, prog.Info.TypeOf[f.Result])
	}
}
