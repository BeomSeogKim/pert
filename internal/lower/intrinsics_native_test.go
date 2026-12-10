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

// Chapter 09: the scalar rows and the sequence rows without allocation,
// from Pert source through Bodies, Ownership, Loans and Noalloc, lowering
// and LLVM, exercised at their edge values by a C harness. The driver's
// conformance test builds the same package with pert build, which also
// runs the remaining checks.
const intrinsicsDir = "../driver/testdata/conformance/intrinsics"

func TestIntrinsicsNative(t *testing.T) {
	code, err := os.ReadFile(filepath.Join(intrinsicsDir, "src", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(intrinsicsDir, "harness.c"))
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
			// E10-E11: each unreachable call traps at its own site.
			for _, arg := range []string{"trap", "trap-arm"} {
				out, err := exec.Command(exe, arg).CombinedOutput()
				if err == nil || !strings.Contains(string(out), `"kind":"unreachable_executed"`) {
					t.Fatalf("%s: %v\n%s", arg, err, out)
				}
			}
		})
	}
}

func buildHarness(t *testing.T, ll, harness, opt string) string {
	t.Helper()
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	dir := t.TempDir()
	llFile, cFile := filepath.Join(dir, "pert.ll"), filepath.Join(dir, "harness.c")
	object, exe := filepath.Join(dir, "pert.o"), filepath.Join(dir, "harness")
	if err := os.WriteFile(llFile, []byte(ll), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cFile, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{opt, "-c", llFile, "-o", object}, {cFile, object, "-o", exe}} {
		cmd := exec.Command(xcrun, append([]string{"clang", "-target", "arm64-apple-macosx13.0"}, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, output)
		}
	}
	return exe
}
