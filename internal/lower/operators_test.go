package lower_test

import (
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

func lowerSource(t *testing.T, src string, tests map[*syntax.FnDecl]bool) (*ir.Module, error) {
	t.Helper()
	prog := checkedProgram(t, []string{"app::a"}, []*source.File{{Path: "app/src/a.pert", Bytes: []byte(src)}})
	return lower.TestModule(prog, prog.Packages[0].Modules[0], target, tests)
}

// E25-E27, T24: char comparison, structural equality and a never call
// lower to scalar operations, tag tests and payload reads, and a call
// followed by a trap that is never executed.
func TestLowerOperators(t *testing.T) {
	m, err := lowerSource(t, `
struct P { a: u8, c: char }
fn less(x: char, y: char) -> bool { return x < y; }
fn same(x: P, y: P, o: Option<u16>, p: Option<u16>) -> bool { return x == y && o != p; }
fn stop() -> never { unreachable(); }
fn call() -> u8 { stop(); }
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[ir.OpKind]int{}
	switches := 0
	for _, f := range m.Funcs {
		for _, b := range f.Blocks {
			for _, op := range b.Ops {
				kinds[op.Kind]++
			}
			if _, ok := b.Term.(*ir.Switch); ok {
				switches++
			}
		}
	}
	for _, kind := range []ir.OpKind{ir.Field, ir.VariantTag, ir.VariantPayload, ir.Lt, ir.Call} {
		if kinds[kind] == 0 {
			t.Errorf("no operation of kind %d", kind)
		}
	}
	if switches != 1 {
		t.Errorf("%d switches, want 1", switches)
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"icmp ult i32",                           // E25: char orders by scalar value
		`define internal void @"app::a::stop"()`, // T24: never returns no value
		"; trap unreachable_executed",
	} {
		if !strings.Contains(ll, want) {
			t.Errorf("missing %q in:\n%s", want, ll)
		}
	}
}

// X1: a test call compiles with the test plan; elsewhere it stays outside
// the stage-0 subset.
func TestLowerTestCall(t *testing.T) {
	const src = `
@test fn helper() {}
@test fn caller() { helper(); }
fn product() { helper(); }
`
	if _, err := lowerSource(t, src, nil); err == nil || !strings.Contains(err.Error(), "unsupported call to @test function app::a::helper outside a test") {
		t.Fatalf("product call: %v", err)
	}
	prog := checkedProgram(t, []string{"app::a"}, []*source.File{{Path: "app/src/a.pert", Bytes: []byte(`
@test fn helper() {}
@test fn caller() { helper(); }
`)}})
	file := prog.Packages[0].Modules[0].File
	tests := map[*syntax.FnDecl]bool{file.Decls[1].(*syntax.FnDecl): true}
	lower.TestClosure(prog.Info, tests)
	if !tests[file.Decls[0].(*syntax.FnDecl)] {
		t.Fatal("the called test is not in the closure")
	}
	m, err := lower.TestModule(prog, prog.Packages[0].Modules[0], target, tests)
	if err != nil || len(m.Funcs) != 2 {
		t.Fatalf("test module: %v %v", m, err)
	}
}
