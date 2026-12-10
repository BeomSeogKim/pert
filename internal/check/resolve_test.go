package check

import (
	"fmt"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

func fmtType(o Object) string { return fmt.Sprintf("%T", o) }

func TestResolveImportedVariants(t *testing.T) {
	prog := program(t, map[string]string{"app::main": `
import dep::library as lib;
fn f() -> lib::Visible { return lib::Visible::V; }
fn g() {
    _ = lib::PackageOnly::V;
    _ = lib::u8;
    _ = dep::library::Visible::V;
}
`})
	dep := program(t, map[string]string{"dep::library": `
pub enum Visible { V }
pub(package) enum PackageOnly { V }
`}).Packages[0]
	dep.Name = "dep"
	prog.Packages = append(prog.Packages, dep)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	mod := prog.Packages[0].Modules[0]
	stmt := func(i int) *syntax.Path {
		body := mod.File.Decls[2].(*syntax.FnDecl).Body
		return body.Stmts[i].(*syntax.DiscardStmt).Value.(*syntax.PathExpr).Path
	}
	ds := Resolve(prog)
	if len(ds) != 3 || ds[0].Code != "NAME.0003" || ds[1].Code != "NAME.0001" || ds[2].Code != "NAME.0002" {
		t.Fatalf("resolve: %v", ds)
	}
	if ds[0].Span != diag.FromSource(stmt(0).Segs[2].Sp) || ds[1].Span != diag.FromSource(stmt(1).Segs[1].Sp) {
		t.Errorf("wrong failing segment: %v", ds)
	}
	fn := mod.File.Decls[1].(*syntax.FnDecl)
	segs := fn.Body.Stmts[0].(*syntax.ReturnStmt).Value.(*syntax.PathExpr).Path.Segs
	variant := dep.Modules[0].File.Decls[0].(*syntax.EnumDecl).Variants[0].Name
	if prog.Info.Uses[segs[2]] != prog.Info.Defs[variant] || prog.Info.Uses[segs[0]] != nil || prog.Info.Uses[segs[1]] != nil {
		t.Errorf("variant path uses: %v, %v, %v", prog.Info.Uses[segs[0]], prog.Info.Uses[segs[1]], prog.Info.Uses[segs[2]])
	}
}

func TestResolveSignatureAndBodyBindings(t *testing.T) {
	prog, got := resolveCodes(t, map[string]string{"app::a": `
const count: usize = 2;
extern(C, "lib") fn external(input: Bytes);
@marker(unknown)
fn f(input: Bytes) -> View<Bytes> from input {
    var buffer = input;
    for i in 0..count { _ = buffer.unknown; _ = i; }
    return buffer;
}
`})
	if got != "" {
		t.Fatalf("resolve: %s", got)
	}
	fn := prog.Packages[0].Modules[0].File.Decls[2].(*syntax.FnDecl)
	param, ok := prog.Info.Defs[fn.Params[0].Name].(*Param)
	if !ok || !param.Used || prog.Info.Uses[fn.Result.(*syntax.NamedType).From.Name] != param {
		t.Errorf("origin does not use its parameter: %v", param)
	}
	bind := fn.Body.Stmts[0].(*syntax.LetStmt).Name
	if local, ok := prog.Info.Defs[bind].(*Local); !ok || !local.Var || !local.Used {
		t.Errorf("mutable local: %v", local)
	}
	loop := fn.Body.Stmts[1].(*syntax.ForStmt)
	if local, ok := prog.Info.Defs[loop.Binding].(*Local); !ok || !local.Used {
		t.Errorf("loop local: %v", local)
	}
}

func TestResolveSplitAndSpawnScopes(t *testing.T) {
	_, got := resolveCodes(t, map[string]string{"app::a": `
fn task() {}
fn f(input: Bytes, group: Threads) {
    split_write(write input, 1) as a, b { _ = a; _ = b; } else { _ = a; }
    thread::spawn(group, task()) as h { _ = h; } else (h) { _ = h; }
    _ = h;
}
`})
	if got != "NAME.0001 NAME.0001" {
		t.Fatalf("resolve: %s", got)
	}
}

// F12: an unused payload binding is TYPE.0025 from Bodies and not also
// NAME.0009 from Resolve.
func TestUnusedPayloadBindingCodes(t *testing.T) {
	mods := map[string]string{"app::a": "fn f(o: Option<u8>) -> u8 { return match o { Some(v) => 1, None => 0 }; }"}
	if _, got := resolveCodes(t, mods); got != "" {
		t.Errorf("resolve: got %q, want none", got)
	}
	if got := bodyCodes(t, mods); got != "TYPE.0025" {
		t.Errorf("bodies: got %q, want TYPE.0025", got)
	}
}
