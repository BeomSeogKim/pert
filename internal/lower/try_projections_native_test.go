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

// E2, O22, O23, O36, O37, H2 (T197): only Ok creates the projected
// owner. The allocator traces releases across full expressions and exits.
func TestTryProjectionsNative(t *testing.T) {
	code, err := os.ReadFile("testdata/try_projections/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/try_projections/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/try_projections.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::try_projections"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	ll += `
define void @cleanup_try_projections(ptr %a) {
  call void @"app::try_projections::projections"(ptr %a, {} zeroinitializer)
  ret void
}
`
	const want = "A!!" + "!B!!" + "C!!" + "D!!" + "E!" + "F!!" + "G!!" +
		"!!!!!!!" + "H!" + "I!!!!"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
