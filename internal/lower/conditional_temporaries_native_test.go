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

// O36, O37, E4, E5, E30, I2: a temporary of a conditional operand is
// released once, only on its path, and a matched part discharges its Result.
func TestConditionalTemporariesNative(t *testing.T) {
	code, err := os.ReadFile("testdata/conditional_temporaries/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/conditional_temporaries/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/conditional.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::conditional"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if fn.Name == "app::conditional::conditional" {
			fn.Exported = "cleanup_conditional"
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const want = "A!" + "!" + "B!" + "!" + "DC!" + "!" + "E!" + "F!" + "!" + "G!" + "H!" + "I!" + "J!" + "!" + "K!" + "L!" + "!" + "!" +
		"M!!N!!O!!P!!Q!!R!Z"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
