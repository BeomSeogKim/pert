package lower_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// H14-H17, K16, K17 (T139): two scoped workers and the parent increment
// one cell, and the total is exact at -O0 and -O2; fields, elements, a
// slice, a temporary, a function value and transfers reach the same
// representation. The reference interpreter has no atomics (I24).
func TestAtomicsNative(t *testing.T) {
	dir := filepath.Join("testdata", "atomics")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	prog := checkedProgram(t, []string{"app::atomics"}, []*source.File{{Path: "app/src/atomics.pert", Bytes: code}})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %+v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	if r := interp.Run(m, "app::atomics::single", nil, nil); !strings.Contains(r.Unavailable, "I24") {
		t.Fatalf("reference interpreter: %+v", r)
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range []string{"atomicrmw add ptr", "load atomic i32", "store atomic i32", " monotonic,", " acquire,", " release,", " acq_rel,", " seq_cst,"} {
		if !strings.Contains(ll, inst) {
			t.Errorf("no %q in the module", inst)
		}
	}
	ll += atomicFixtureEntries
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(ctx, exe).CombinedOutput(); err != nil || string(out) != "ok\n" {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}

// The host entries provide the opaque Threads grant to the fixture.
const atomicFixtureEntries = `
define i32 @count_fixture(i32 %n) {
  %v = call i32 @"app::atomics::count"({} zeroinitializer, i32 %n)
  ret i32 %v
}
define i32 @fields_fixture(i32 %n) {
  %v = call i32 @"app::atomics::fields"({} zeroinitializer, i32 %n)
  ret i32 %v
}
define i32 @single_fixture() {
  %v = call i32 @"app::atomics::single"()
  ret i32 %v
}
define i32 @bound_fixture() {
  %v = call i32 @"app::atomics::bound"()
  ret i32 %v
}
define i32 @transfer_fixture() {
  %v = call i32 @"app::atomics::transfer"({} zeroinitializer)
  ret i32 %v
}
`
