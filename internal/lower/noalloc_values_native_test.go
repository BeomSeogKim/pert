package lower_test

import (
	"os"
	"os/exec"
	"testing"

	"pert/internal/check"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// C4, C6, T25, Y10 (T148): @noalloc conversions admitted with evidence
// run without allocating, and joined obligation values are callable in a
// trusted body, at -O0 and -O2.
func TestNoallocValuesNative(t *testing.T) {
	code, err := os.ReadFile("testdata/noalloc_values/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/noalloc_values/harness.c")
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
	for _, fn := range m.Funcs {
		if fn.Name == "app::values::values" {
			fn.Exported = "noalloc_values"
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const want = "!!!!" // no '+': no allocation request
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
