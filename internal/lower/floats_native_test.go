package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// T2, T3, T7, Y5, E23-E25, I16, A19: float literals, arithmetic,
// comparisons, to_float, trunc_int, float elements and fields, and the C
// ABI, from Pert source through Bodies, Ownership, Loans and Noalloc,
// lowering and LLVM, checked bit for bit by a C harness whose reference
// disables contraction. The driver's conformance test builds the same
// package with pert build.
const floatsDir = "../driver/testdata/conformance/floats"

func TestFloatsNative(t *testing.T) {
	code, err := os.ReadFile(filepath.Join(floatsDir, "src", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(floatsDir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/rows.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::rows"}, []*source.File{src})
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
	ll, err := llvm.Emit(&ir.Module{Path: "app", Target: target, Funcs: m.Funcs}, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	// T3, I16: no fast-math flag and no fused multiply-add reach LLVM.
	for _, banned := range []string{"fast", "contract", "reassoc", "fmuladd", "llvm.fma"} {
		if strings.Contains(ll, banned) {
			t.Errorf("LLVM output contains %q", banned)
		}
	}
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
			out, err := exec.Command(exe, "trap").CombinedOutput()
			if err == nil || !strings.Contains(string(out), `"kind":"assert_failed"`) {
				t.Fatalf("trap: %v\n%s", err, out)
			}
		})
	}
}
