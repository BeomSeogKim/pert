package check

import (
	"os"
	"strings"
	"testing"
)

func declTypeCodes(t *testing.T, mods map[string]string) (*Program, string) {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	var c []string
	for _, d := range DeclTypes(prog) {
		c = append(c, d.Code)
	}
	return prog, strings.Join(c, " ")
}

func TestGivenDeclTypesMilestone(t *testing.T) {
	hot, _ := os.ReadFile("../syntax/testdata/hot.pert")
	abi, _ := os.ReadFile("../syntax/testdata/abi.pert")
	prog, c := declTypeCodes(t, map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)})
	if c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	hotMod, abiMod := prog.Packages[0].Modules[0], prog.Packages[0].Modules[1]
	want := map[string]string{
		"decode": "noalloc fn(read Bytes, u32) -> Result<View<Bytes> from src, DecodeError>",
		"valid":  "fn() -> ()",
	}
	for name, w := range want {
		if f := hotMod.Scope.Lookup(name).(*Func); f.Type == nil || f.Type.String() != w {
			t.Errorf("%s: got %v, want %s", name, f.Type, w)
		}
	}
	if f := abiMod.Scope.Lookup("decode_c").(*Func); f.Type == nil ||
		f.Type.String() != "noalloc fn(RawPtr<u8>, usize, u32, RawPtr<RawPtr<u8>>, RawPtr<usize>) -> u8" {
		t.Errorf("decode_c: %v", f.Type)
	}
	if e := hotMod.Scope.Lookup("DecodeError").(*TypeObj); e.Named.Obj.Variants[0].Payload != nil {
		t.Error("fieldless variants have no payload")
	}
}

func TestGivenDeclTypeErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn f(x: Option<u8, u8>) {}", "TYPE.0006"},
		{"fn f(x: Option) {}", "TYPE.0006"},
		{"fn f(x: u8<u8>) {}", "TYPE.0006"},
		{"fn f(x: View<u8>) {}", "TYPE.0006"},
		{"fn g() {}\nfn f(x: g) {}", "TYPE.0006"},
		{"fn f(x: Widget) {}", ""},
		{"fn f(x: read [u8; 4], y: read View<[u8; 4]>) {}", ""},
		{"const N: usize = 4;\nfn f(x: read [u8; N]) {}", ""},
		{"fn f(x: read [u8; 2 + 2]) {}", "TOOL.0015"},
		{"enum E { A = 1 }", "TYPE.0016"},
		{"@repr(u8)\nenum E { A = 1, B }", "TYPE.0017"},
		{"@repr(u8)\nenum E { A = 1, B = 1 }", "TYPE.0018"},
		{"@repr(u8)\nenum E { A = 256 }", "TYPE.0019"},
		{"@repr(u8)\nenum E { A = 0, B = 255 }", ""},
		{"struct S { x: u8, y: Option<S> }", ""},
		{"fn f(s: read Bytes) -> View<Bytes> from s { return checked_slice(s, 0, 0); }", ""},
	}
	for _, c := range cases {
		if _, got := declTypeCodes(t, map[string]string{"app::a": c.src}); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}
