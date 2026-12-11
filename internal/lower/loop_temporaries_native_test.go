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

// S14, O22, O23, O34 (T129): the C allocator prints the byte of every
// released Buffer, so the output is the count and the order of releases
// of iterated temporaries on each loop exit, at -O0 and -O2.
func TestLoopTemporariesNative(t *testing.T) {
	code, err := os.ReadFile("testdata/loop_temporaries/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/loop_temporaries/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/loops.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::loops"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if fn.Name == "app::loops::loops" {
			fn.Exported = "cleanup_loops"
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const want = "CBA" + "FED" + "xxIHG" + "LKJ" + "ONM" + "yyRQP"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
