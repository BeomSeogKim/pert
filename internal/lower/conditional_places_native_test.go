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

// O36, K17, O19, B-14 (T145; R13 1 and 2): a conditional of places is
// lent as the selected place's address: atomic updates reach the cell and
// returned views stay valid, at -O0 and -O2.
func TestConditionalPlacesNative(t *testing.T) {
	dir := filepath.Join("testdata", "conditional_places")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/places.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::places"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(&ir.Module{Path: "app", Target: target, Funcs: m.Funcs}, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	// The host entry supplies the opaque Threads grant (H1).
	ll += `
define i64 @c_spawned(i1 zeroext %k) {
  %v = call i64 @"app::places::spawned"({} zeroinitializer, i1 %k)
  ret i64 %v
}
`
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}
