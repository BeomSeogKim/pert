package check

import (
	"os"
	"strings"
	"testing"
)

func bodyCodes(t *testing.T, mods map[string]string) string {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	if ds := DeclTypes(prog); len(ds) != 0 {
		t.Fatalf("decl types: %v", ds)
	}
	var c []string
	for _, d := range Bodies(prog, 64) {
		c = append(c, d.Code)
	}
	return strings.Join(c, " ")
}

func TestGivenBodiesMilestone(t *testing.T) {
	hot, _ := os.ReadFile("../syntax/testdata/hot.pert")
	abi, _ := os.ReadFile("../syntax/testdata/abi.pert")
	if c := bodyCodes(t, map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)}); c != "" {
		t.Errorf("milestone: %q", c)
	}
}

func TestGivenBodies(t *testing.T) {
	cases := []struct{ src, want string }{
		{"const n: usize = false;", "TYPE.0001"},
		{"const n: usize = 4;", ""},
		{"const n: u8 = 256;", "TYPE.0003"},
		{"const n: i8 = -128;", ""},
		{"fn f() { let x = 1; _ = x; }", "TYPE.0002"},
		{"fn f() -> u32 { let x: u32 = 1; return x + 2; }", ""},
		{"fn f(a: u8, b: u32) -> bool { return a == b; }", "TYPE.0001"},
		{"fn f(a: u32) -> u8 { return convert<u8>(a); }", "TYPE.0005"},
		{"fn f(a: u8) -> usize { return convert<usize>(a); }", ""},
		{"fn f(s: read Bytes) -> usize { return len(s); }", ""},
		{"fn f(s: read Bytes) -> bool { return s == s; }", "TYPE.0004"},
		{"fn f(x: u8) -> u8 { return x[0]; }", "TYPE.0010"},
		{"fn f(o: Option<u8>) -> u8 { return match o { Some(v) => v, None => 0 }; }", ""},
		{"enum E { A, B }\nfn f(e: E) -> u8 { return match e { E::A => 1, _ => 2 }; }", "TYPE.0024"},
		{"enum E { A, B }\nenum F { C }\nfn f(e: E) -> u8 { return match e { E::A => 1, F::C => 2 }; }", "TYPE.0023"},
		{"fn f(o: Option<u8>) -> u8 { return match o { Some(v) => 1, None => 0 }; }", "TYPE.0025"},
		{"fn f(a: u32) -> u32 { return a / 2; }", "TOOL.0011"},
	}
	for _, c := range cases {
		if got := bodyCodes(t, map[string]string{"app::a": c.src}); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}
