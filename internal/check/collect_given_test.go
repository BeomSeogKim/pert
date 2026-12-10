package check

import (
	"os"
	"sort"
	"strings"
	"testing"

	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// program builds a one-package program "app" from module path -> source.
func program(t *testing.T, mods map[string]string) *Program {
	t.Helper()
	pkg := &Package{Name: "app"}
	var paths []string
	for p := range mods {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		segs := strings.Split(p, "::")
		src := &source.File{Path: "app/src/" + strings.Join(segs[1:], "/") + ".pert", Bytes: []byte(mods[p])}
		toks, ld := lex.Lex(src)
		file, pd := syntax.Parse(src, toks)
		if len(ld)+len(pd) != 0 {
			t.Fatalf("%s: %v %v", p, ld, pd)
		}
		pkg.Modules = append(pkg.Modules, &Module{Path: p, Package: pkg, Src: src, File: file})
	}
	return &Program{Packages: []*Package{pkg}, Info: NewInfo()}
}

func codes(prog *Program) string {
	var c []string
	for _, d := range Collect(prog) {
		c = append(c, d.Code)
	}
	return strings.Join(c, " ")
}

func TestGivenPrelude(t *testing.T) {
	p := Prelude()
	for _, n := range []string{"u8", "u32", "usize", "i64", "bool", "Bytes", "View", "Option", "Result", "RawPtr", "Text"} {
		if b, ok := p.Lookup(n).(*Builtin); !ok || b.Kind != BuiltinType {
			t.Errorf("%s: %#v", n, p.Lookup(n))
		}
	}
	if _, ok := p.Lookup("BoundsError").(*TypeObj); !ok {
		if b, ok := p.Lookup("BoundsError").(*Builtin); !ok || b.Kind != BuiltinType {
			t.Errorf("BoundsError: %#v", p.Lookup("BoundsError"))
		}
	}
	for _, n := range []string{"load_be", "convert", "checked_add", "checked_slice", "len", "assert", "assert_eq", "raw_read_bytes", "raw_data", "raw_store"} {
		if b, ok := p.Lookup(n).(*Builtin); !ok || b.Kind != BuiltinFunc {
			t.Errorf("%s: %#v", n, p.Lookup(n))
		}
	}
	for _, n := range []string{"Some", "None", "Ok", "Err"} {
		if _, ok := p.Lookup(n).(*VariantObj); !ok {
			t.Errorf("%s: %#v", n, p.Lookup(n))
		}
	}
	for _, n := range []string{"target", "thread"} {
		if m, ok := p.Lookup(n).(*ModuleObj); !ok || m.Builtin != n {
			t.Errorf("%s: %#v", n, p.Lookup(n))
		}
	}
	if p.Lookup("decode") != nil || p.Lookup("fn") != nil {
		t.Error("prelude has extra names")
	}
}

func TestGivenMilestone(t *testing.T) {
	hot, err1 := os.ReadFile("../syntax/testdata/hot.pert")
	abi, err2 := os.ReadFile("../syntax/testdata/abi.pert")
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	prog := program(t, map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)})
	if c := codes(prog); c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	hotMod, abiMod := prog.Packages[0].Modules[0], prog.Packages[0].Modules[1]
	if f, ok := hotMod.Scope.Lookup("decode").(*Func); !ok || f.Module != hotMod {
		t.Errorf("decode: %#v", hotMod.Scope.Lookup("decode"))
	}
	if e, ok := hotMod.Scope.Lookup("DecodeError").(*TypeObj); !ok || len(e.Named.Obj.Variants) != 2 ||
		e.Named.Obj.Variants[1].Name != "Oversized" || e.Named.Obj.ID() != "app::codec::hot::DecodeError" {
		t.Errorf("DecodeError: %#v", hotMod.Scope.Lookup("DecodeError"))
	}
	if imp := abiMod.Imports["hot"]; imp == nil || imp.Target != hotMod {
		t.Errorf("import hot: %#v", abiMod.Imports)
	}
	if abiMod.Scope.Lookup("len") == nil || abiMod.Scope.Lookup("hot") != nil {
		t.Error("module scope: prelude parent, imports kept out")
	}
	if len(prog.Info.Defs) == 0 {
		t.Error("Info.Defs is empty")
	}
}

func TestGivenModuleErrors(t *testing.T) {
	cases := []struct {
		mods map[string]string
		want string
	}{
		{map[string]string{"app::a": "fn f() {}\nfn f() {}"}, "NAME.0004"},
		{map[string]string{"app::a": "const x: u8 = 1;\nenum x { A }"}, "NAME.0004"},
		{map[string]string{"app::a": "import app::b as f;\nfn f() {}", "app::b": ""}, "NAME.0004"},
		{map[string]string{"app::a": "import app::b;\nimport app::c::b;", "app::b": "", "app::c::b": ""}, "NAME.0004"},
		{map[string]string{"app::a": "fn len() {}"}, "NAME.0006"},
		{map[string]string{"app::a": "struct Option { x: u8 }"}, "NAME.0006"},
		{map[string]string{"app::a": "import app::missing;"}, "NAME.0001"},
		{map[string]string{"app::a": "import target::os;"}, "NAME.0001"},
		{map[string]string{"app::a": "import app::b;", "app::b": "import app::a;"}, "NAME.0007"},
		{map[string]string{"app::a": "import app::a;"}, "NAME.0007"},
		{map[string]string{"app::a": "import app::b;", "app::b": "import app::c;", "app::c": ""}, ""},
		{map[string]string{"app::a": "fn f() {}", "app::b": "fn f() {}"}, ""},
	}
	for _, c := range cases {
		if got := codes(program(t, c.mods)); got != c.want {
			t.Errorf("%v: got %q, want %q", c.mods, got, c.want)
		}
	}
}

func TestGivenCycleWitness(t *testing.T) {
	prog := program(t, map[string]string{
		"app::a": "import app::b;", "app::b": "import app::c;", "app::c": "import app::a;",
	})
	ds := Collect(prog)
	if len(ds) != 1 || ds[0].Code != "NAME.0007" || !strings.Contains(ds[0].Msg, "app::a -> app::b -> app::c -> app::a") || len(ds[0].Related) != 2 {
		t.Errorf("got %+v", ds)
	}
}
