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

// S14, S15, T14, K7, K8, B7: the loop forms and the text rows from Pert
// source through Bodies, Ownership, Loans and Noalloc, lowering and LLVM,
// checked by a C harness. The driver's conformance test builds the same
// package with pert build.
const iterationDir = "../driver/testdata/conformance/iteration"

func TestIterationNative(t *testing.T) {
	code, err := os.ReadFile(filepath.Join(iterationDir, "src", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(iterationDir, "harness.c"))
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
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}
