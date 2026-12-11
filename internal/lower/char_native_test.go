package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/types"
)

func charModule(t *testing.T) *ir.Module {
	t.Helper()
	code, err := os.ReadFile(filepath.Join("testdata", "char", "chars.pert"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/chars.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::chars"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	if _, ds := check.Noalloc(prog); len(ds) != 0 {
		t.Fatalf("noalloc: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	return &ir.Module{Path: "app", Target: target, Funcs: m.Funcs}
}

// T1, T8, Y6, E25, S16, Y24: char literals, parameters, returns, locals,
// struct fields, variant payloads, Option, arrays, ordering and char
// patterns, from Pert source through LLVM, checked by a C harness.
func TestCharNative(t *testing.T) {
	module := charModule(t)
	ll, err := llvm.Emit(module, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	// T1: a char is stored as its 32-bit scalar value and orders unsigned.
	for _, want := range []string{"define internal i32 @", "switch i32 ", "icmp ult i32"} {
		if !strings.Contains(ll, want) {
			t.Errorf("LLVM lacks %q", want)
		}
	}
	harness, err := os.ReadFile(filepath.Join("testdata", "char", "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}

// I24, I25: char is not a type of the deterministic operation table, so
// the reference interpreter reports a reached char unavailable, never a
// value.
func TestCharInterpreterUnavailable(t *testing.T) {
	module := charModule(t)
	u32 := types.Typ[types.U32]
	got := interp.Run(module, "app::chars::round", []interp.Value{{Type: u32, Bits: 0}}, nil)
	if got.Unavailable == "" || got.Trap != nil {
		t.Fatalf("round: %+v", got)
	}
}
