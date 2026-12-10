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

// O8-O10, O14, O18, O35: write parameters from Pert source through Bodies,
// Ownership, Loans and Noalloc, lowering and LLVM: a write Bytes filled
// from a local array, a write scalar, struct fields and array elements
// through write places, checked by a C harness.
func TestWriteParamsNative(t *testing.T) {
	dir := filepath.Join("testdata", "write")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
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
			// E9: an out-of-range element place traps before it is lent.
			for _, arg := range []string{"elem", "elem-bytes", "nested"} {
				out, err := exec.Command(exe, arg).CombinedOutput()
				if err == nil || !strings.Contains(string(out), `"kind":"index_out_of_bounds"`) {
					t.Fatalf("%s: %v\n%s", arg, err, out)
				}
			}
		})
	}
}
