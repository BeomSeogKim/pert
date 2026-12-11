package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// I3, I4, I6, O14, O35: assignment to element and field places of locals
// and through write parameters; T20, Y21, F4: variants with several
// payloads, and the T20 layout sizeof reports. Pert source goes through
// every check, lowering and LLVM, and a C harness checks the results and
// the order of traps.
func TestPlacesAndPayloadsNative(t *testing.T) {
	dir := filepath.Join("testdata", "places")
	code, err := os.ReadFile(filepath.Join(dir, "places.pert"))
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
	traps := map[string]string{
		"store-bounds": "index_out_of_bounds", // I3: before the right-hand side
		"store-zero":   "zero_divisor",
		"add-overflow": "integer_overflow", // I4
		"points":       "index_out_of_bounds",
		"nested":       "index_out_of_bounds",
		"write":        "index_out_of_bounds",
		"pick":         "index_out_of_bounds",
	}
	pick := m.Funcs[slices.IndexFunc(m.Funcs, func(f *ir.Func) bool { return f.Name == "app::places::pick" })]
	run := func(on bool) interp.Result {
		bit := uint64(0)
		if on {
			bit = 1
		}
		return interp.Run(m, pick.Name, []interp.Value{{Type: pick.Params[0].Type, Bits: 1}, {Type: pick.Params[1].Type, Bits: bit}}, nil)
	}
	// I20, I24: the harness expects the same 5 from native code.
	if r := run(false); r.Unavailable != "" || r.Trap != nil || r.Value.Bits != 5 {
		t.Fatalf("reference run inside I24: %+v", r)
	}
	// I25: the element place is outside I24; the run is unavailable there.
	if r := run(true); r.Unavailable == "" || r.Trap != nil || r.Value.Type != nil {
		t.Fatalf("reference run outside I24: %+v", r)
	}
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
			for arg, kind := range traps {
				out, err := exec.Command(exe, arg).CombinedOutput()
				if err == nil || !strings.Contains(string(out), `"kind":"`+kind+`"`) {
					t.Errorf("%s: want %s: %v\n%s", arg, kind, err, out)
				}
			}
		})
	}
}
