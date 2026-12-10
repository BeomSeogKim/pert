package check

import (
	"testing"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

func TestPreludeQualifiedNames(t *testing.T) {
	p := Prelude()
	for _, name := range []string{"never", "Threads", "EnvRead", "target::Os", "target::Arch", "target::Abi"} {
		switch obj := p.Lookup(name).(type) {
		case *TypeObj:
			if obj.Named.Obj.ID() != name || len(obj.Named.Obj.Variants) == 0 {
				t.Errorf("%s: %#v", name, obj.Named.Obj)
			}
		case *Builtin:
			if obj.Kind != BuiltinType {
				t.Errorf("%s: %#v", name, obj)
			}
		default:
			t.Errorf("%s: unexpected type object %T", name, obj)
		}
	}
	if obj, ok := p.Lookup("thread::join").(*Builtin); !ok || obj.Kind != BuiltinFunc {
		t.Errorf("thread::join: %#v", obj)
	}
	for _, name := range []string{"Os", "Arch", "Abi", "join", "spawn", "split_write", "InsufficientRange"} {
		if obj := p.Lookup(name); obj != nil {
			t.Errorf("%s: unexpected prelude binding %T", name, obj)
		}
	}
	none := p.Lookup("None").(*VariantObj)
	some := p.Lookup("Some").(*VariantObj)
	if none.Enum != some.Enum || none.Enum.Name != "Option" || none.Enum.Variants[1] != some.Variant {
		t.Errorf("Option variants: %#v %#v", none, some)
	}
	delete(p.Names, "Some")
	if Prelude().Lookup("Some") == nil {
		t.Error("Prelude shares scope entries between calls")
	}
}

func TestCollectDefinitions(t *testing.T) {
	prog := program(t, map[string]string{"app::main": `
import dep::network as net;
pub extern(C, "c") fn send();
pub(package) const answer: u8 = 42;
struct Packet { data: u8 }
pub enum Status { answer(u8), Bad }
`})
	dep := program(t, map[string]string{"dep::network": ""}).Packages[0]
	dep.Name = "dep"
	prog.Packages = append(prog.Packages, dep)
	if got := Collect(prog); len(got) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", got)
	}
	mod := prog.Packages[0].Modules[0]
	if mod.Scope.Parent != dep.Modules[0].Scope.Parent {
		t.Error("modules do not share a prelude")
	}
	defs := prog.Info.Defs
	decls := mod.File.Decls
	imp := decls[0].(*syntax.ImportDecl)
	if bound, ok := defs[imp.Alias].(*ModuleObj); !ok || bound.Bound != "net" || bound.Module != dep.Modules[0] {
		t.Errorf("net definition: %#v", bound)
	}
	if imp := mod.Imports["net"]; imp == nil || imp.Decl != decls[0] || imp.Target != dep.Modules[0] || imp.Used {
		t.Errorf("net import: %#v", imp)
	}
	extern := decls[1].(*syntax.ExternDecl)
	if fn, ok := defs[extern.Name].(*Func); !ok || fn.Decl != extern || fn.Module != mod || fn.Vis != syntax.Pub || fn.Type != nil {
		t.Errorf("send definition: %#v", fn)
	}
	constant := decls[2].(*syntax.ConstDecl)
	if obj, ok := defs[constant.Name].(*Const); !ok || obj.Decl != constant || obj.Vis != syntax.PubPackage || obj.Type != nil {
		t.Errorf("answer definition: %#v", obj)
	}
	packet := decls[3].(*syntax.StructDecl)
	if obj, ok := defs[packet.Name].(*TypeObj); !ok || obj.Named.Obj.Decl != packet || obj.Named.Obj.Fields != nil {
		t.Errorf("Packet definition: %#v", obj)
	}
	status := decls[4].(*syntax.EnumDecl)
	enum := defs[status.Name].(*TypeObj).Named.Obj
	if variant, ok := defs[status.Variants[0].Name].(*VariantObj); !ok || variant.Enum != enum ||
		variant.Variant != enum.Variants[0] || variant.Variant.Index != 0 || variant.Variant.Payload != nil {
		t.Errorf("answer variant: %#v", variant)
	}
	if mod.Scope.Lookup("answer") != defs[constant.Name] || mod.Scope.Lookup("Bad") != nil {
		t.Error("enum variant leaked into module scope")
	}
}

func TestCollectDiagnosticOrderAndWitness(t *testing.T) {
	prog := program(t, map[string]string{
		"app::a":   "fn f() {}\nfn f() {}\nimport app::end;\nimport app::b;\nimport app::c;\nfn len() {}",
		"app::b":   "import app::c;\nimport app::a;",
		"app::c":   "import app::b;\nimport app::a;",
		"app::d":   "import app::d;",
		"app::end": "",
	})
	mods := prog.Packages[0].Modules
	diagnostics := Collect(prog)
	if len(diagnostics) != 4 {
		t.Fatalf("diagnostics: %+v", diagnostics)
	}
	check := func(index int, code string, span source.Span) {
		t.Helper()
		d := diagnostics[index]
		if d.Code != code || d.Sev != diag.Error || d.Span != diag.FromSource(span) {
			t.Errorf("diagnostic %d: %+v, want %s at %+v", index, d, code, span)
		}
	}
	a := mods[0].File.Decls
	check(0, "NAME.0004", a[1].(*syntax.FnDecl).Name.Sp)
	check(1, "NAME.0007", a[3].(*syntax.ImportDecl).Sp)
	check(2, "NAME.0006", a[5].(*syntax.FnDecl).Name.Sp)
	check(3, "NAME.0007", mods[3].File.Decls[0].(*syntax.ImportDecl).Sp)
	cycle := diagnostics[1]
	if cycle.Msg != "import cycle: app::a -> app::b -> app::c -> app::a" || len(cycle.Related) != 2 {
		t.Fatalf("cycle: %+v", cycle)
	}
	for i, decl := range []syntax.Decl{mods[1].File.Decls[0], mods[2].File.Decls[1]} {
		want := diag.Related{Role: "import", Span: diag.FromSource(decl.(*syntax.ImportDecl).Sp)}
		if cycle.Related[i] != want {
			t.Errorf("related span %d: %+v, want %+v", i, cycle.Related[i], want)
		}
	}
	if diagnostics[3].Msg != "import cycle: app::d -> app::d" || len(diagnostics[3].Related) != 0 {
		t.Errorf("self cycle: %+v", diagnostics[3])
	}
}

func TestCollectInvalidDeclarations(t *testing.T) {
	prog := program(t, map[string]string{"app::a": "import app::missing as f;\nfn f() {}\nfn len() {}"})
	mod := prog.Packages[0].Modules[0]
	if got := codes(prog); got != "NAME.0001 NAME.0004 NAME.0006" {
		t.Fatalf("diagnostics: %s", got)
	}
	imp, fn := mod.File.Decls[0].(*syntax.ImportDecl), mod.File.Decls[1].(*syntax.FnDecl)
	if mod.Imports["f"].Target != nil || mod.Scope.Lookup("f") != nil || prog.Info.Defs[fn.Name] == nil {
		t.Error("unresolved import did not retain its binding and the duplicate definition")
	}
	if bound, ok := prog.Info.Defs[imp.Alias].(*ModuleObj); !ok || bound.Module != nil {
		t.Errorf("unresolved import definition: %#v", bound)
	}
	if _, ok := mod.Scope.Lookup("len").(*Builtin); !ok {
		t.Error("reserved declaration replaced the prelude binding")
	}
}

func TestVariantVisibilityRejectedByParser(t *testing.T) {
	src := &source.File{Path: "app/src/a.pert", Bytes: []byte("enum E { pub A }")}
	tokens, lexDiagnostics := lex.Lex(src)
	if len(lexDiagnostics) != 0 {
		t.Fatalf("lex diagnostics: %+v", lexDiagnostics)
	}
	_, parseDiagnostics := syntax.Parse(src, tokens)
	if len(parseDiagnostics) == 0 {
		t.Fatal("parser accepted a visibility modifier on an enum variant (S22)")
	}
}
