package check

import (
	"os"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

func resolveCodes(t *testing.T, mods map[string]string) (*Program, string) {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	var c []string
	for _, d := range Resolve(prog) {
		s := d.Code
		if d.Sev == diag.Report {
			s += "r"
		}
		c = append(c, s)
	}
	return prog, strings.Join(c, " ")
}

func TestGivenResolveMilestone(t *testing.T) {
	hot, _ := os.ReadFile("../syntax/testdata/hot.pert")
	abi, _ := os.ReadFile("../syntax/testdata/abi.pert")
	prog, c := resolveCodes(t, map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)})
	if c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	abiMod := prog.Packages[0].Modules[1]
	if !abiMod.Imports["hot"].Used {
		t.Error("import hot is used")
	}
	found := false
	for id, o := range prog.Info.Uses {
		if id.Name == "decode" {
			if f, ok := o.(*Func); ok && f.Module.Path == "app::codec::hot" {
				found = true
			}
		}
	}
	if !found {
		t.Error("hot::decode does not resolve to the function in app::codec::hot")
	}
}

func TestGivenResolveErrors(t *testing.T) {
	cases := []struct {
		mods map[string]string
		want string
	}{
		{map[string]string{"app::a": "fn f() { g(); }"}, "NAME.0001"},
		{map[string]string{"app::a": "fn f() -> Widget { return 0; }"}, "NAME.0001"},
		{map[string]string{"app::a": "import app::b;\nfn f() { b::nope(); }", "app::b": ""}, "NAME.0001"},
		{map[string]string{"app::a": "fn f() { app::b::g(); }", "app::b": "pub fn g() {}"}, "NAME.0002"},
		{map[string]string{"app::a": "import app::b;\nfn f() { b::g(); }", "app::b": "fn g() {}"}, "NAME.0003"},
		{map[string]string{"app::a": "import app::b;\nfn f() { b::g(); }", "app::b": "pub(package) fn g() {}"}, ""},
		{map[string]string{"app::a": "fn f(x: u8) -> u8 { let x = x; return x; }"}, "NAME.0005"},
		{map[string]string{"app::a": "fn g() {}\nfn f() { let g = 1; _ = g; }"}, "NAME.0005"},
		{map[string]string{"app::a": "fn f() { let len = 1; _ = len; }"}, "NAME.0006"},
		{map[string]string{"app::a": "import app::b;\nfn f() {}", "app::b": ""}, "NAME.0008"},
		{map[string]string{"app::a": "fn f(x: u8) {}"}, "NAME.0009r"},
		{map[string]string{"app::a": "fn f() { let y = 1; }"}, "NAME.0009r"},
		{map[string]string{"app::a": "fn f() { if true { let y = 1; _ = y; } let y = 2; _ = y; }"}, ""},
		{map[string]string{"app::a": "enum E { A, B }\nfn f() -> E { return E::C; }"}, "NAME.0001"},
		{map[string]string{"app::a": "fn f(o: Option<u8>) -> u8 { match o { Some(v) => { return v; }, None => { return 0; }, } }"}, ""},
		{map[string]string{"app::a": "fn f() -> bool { return target::os == target::os; }"}, ""},
	}
	for _, c := range cases {
		if _, got := resolveCodes(t, c.mods); got != c.want {
			t.Errorf("%v: got %q, want %q", c.mods, got, c.want)
		}
	}
}

func TestGivenUsesRecorded(t *testing.T) {
	prog, c := resolveCodes(t, map[string]string{"app::a": "enum E { A }\nfn g(x: u8) -> u8 { return x; }\nfn f() -> E { _ = g(1); return E::A; }"})
	if c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	kinds := map[string]string{}
	for id, o := range prog.Info.Uses {
		kinds[id.Name] = strings.TrimPrefix(strings.Split(strings.TrimPrefix(fmtType(o), "*check."), "{")[0], "*")
	}
	for name, want := range map[string]string{"g": "Func", "x": "Param", "A": "VariantObj", "E": "TypeObj", "u8": "Builtin"} {
		if kinds[name] != want {
			t.Errorf("%s resolves to %q, want %s (all: %v)", name, kinds[name], want, kinds)
		}
	}
	_ = syntax.Dump
}
