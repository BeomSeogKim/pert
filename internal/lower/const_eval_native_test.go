package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// I19, I22, T3, T29 (T140): constants of the evaluator's new forms equal
// the same computations at run time, bit for bit, at -O0 and -O2; the
// static aggregates of floats and payload variants read back exactly.
func TestConstEvalNative(t *testing.T) {
	dir := filepath.Join("testdata", "const_eval")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/consts.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::consts"}, []*source.File{src})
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
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}
