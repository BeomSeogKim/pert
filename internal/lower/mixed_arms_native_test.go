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

// O36, F1, O37, E4 (T142): the owned arm of a mixed conditional is
// released once, only on its path, at -O0 and -O2; the place is not.
func TestMixedArmsNative(t *testing.T) {
	code, err := os.ReadFile("testdata/mixed_arms/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/mixed_arms/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/mixed.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::mixed"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if fn.Name == "app::mixed::mixed" {
			fn.Exported = "cleanup_mixed"
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const want = "!A" + "B!A" + "!DC" + "E!DC" + "!DC" + "!F" + "G!F" + "H!F" + "I" + "JI" + "JI" + "!K" + "L!K" + "NP!M"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
