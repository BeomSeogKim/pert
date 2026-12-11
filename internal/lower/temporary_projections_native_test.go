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

// O22, O23, O37, S14 (T135): the C allocator prints the byte of every
// released Buffer and mark() prints '!', so the output is the order of
// releases of temporaries a projection reads, at -O0 and -O2.
func TestTemporaryProjectionsNative(t *testing.T) {
	code, err := os.ReadFile("testdata/temporary_projections/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/temporary_projections/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/projections.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::projections"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if fn.Name == "app::projections::projections" {
			fn.Exported = "cleanup_projections"
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const want = "CBA!" + "IHGFED!" + "LKJ!" + "ONM" + "RQP!" + "!!UTS" + "XWV"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
