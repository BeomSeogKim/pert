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

// H2, O37, F1, K17, O36 (T153): the fences T152 left are lifted. Each
// release happens once, on its own path, in order, at -O0 and -O2.
func TestLiftedFencesNative(t *testing.T) {
	code, err := os.ReadFile("testdata/lifted_fences/rows.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/lifted_fences/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/lifted.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::lifted"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if fn.Name == "app::lifted::lifted" {
			_ = fn // the host entry below supplies the Threads grant
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	ll += `
define void @cleanup_lifted(ptr %a) {
  call void @"app::lifted::lifted"(ptr %a, {} zeroinitializer)
  ret void
}
`
	const want = "A!" + "!" + "!!!!!" + "!!B" + "!C!B" + "!L" + "M!L" + "!D" + "E!D" + "!!!GF" + "!!IH!GF" + "!!KJ"
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("releases: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
