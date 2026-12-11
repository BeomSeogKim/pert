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

// T25, Y10, A12, C4-C6, S26 (T143): indirect calls through values that
// carry @noalloc, a caller obligation, or a never result, at -O0 and -O2;
// the never path traps at the callee.
func TestFunctionValuesNative(t *testing.T) {
	dir := filepath.Join("testdata", "function_values")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/values.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::values"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(&ir.Module{Path: "app", Target: target, Funcs: m.Funcs}, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe, "never").CombinedOutput(); err == nil ||
				!strings.Contains(string(out), `"kind":"unreachable_executed"`) {
				t.Fatalf("never path: %v\n%s", err, out)
			}
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}
