package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/types"
)

// T29, I19, O18, Y23: evaluated constants and borrows of field and
// element places, from Pert source through Bodies, Ownership, Loans and
// Noalloc, lowering and LLVM, checked by a C harness.
func TestSmallFormsNative(t *testing.T) {
	dir := filepath.Join("testdata", "small")
	code, err := os.ReadFile(filepath.Join(dir, "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile(filepath.Join(dir, "harness.c"))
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
			// E9: an out-of-range row traps before it is borrowed.
			out, err := exec.Command(exe, "row").CombinedOutput()
			if err == nil || !strings.Contains(string(out), `"kind":"index_out_of_bounds"`) {
				t.Fatalf("row: %v\n%s", err, out)
			}
		})
	}
}

// I20: the reference interpreter runs the evaluated constants to the
// harness's value; a borrow of a field place is outside the I24 subset
// and is reported unavailable, never as a value.
func TestSmallFormsInterpreter(t *testing.T) {
	code, err := os.ReadFile(filepath.Join("testdata", "small", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/rows.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::rows"}, []*source.File{src})
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	module := &ir.Module{Path: "app", Target: target, Funcs: m.Funcs}
	got := interp.Run(module, "app::rows::consts", nil, nil)
	if got.Trap != nil || got.Unavailable != "" || got.Value.Bits != 371 {
		t.Fatalf("consts: %+v", got)
	}
	u8 := types.Typ[types.U8]
	got = interp.Run(module, "app::rows::field_view", []interp.Value{{Type: u8, Bits: 5}}, nil)
	if got.Unavailable == "" {
		t.Fatalf("field_view: %+v", got)
	}
}

// I7, O19: a read parameter holding an array that is the origin of the
// returned view is lent by address, so the view is the caller's storage
// (T122; the native rows are in read_array_views).
func TestReturnedViewOfReadParameter(t *testing.T) {
	for _, code := range []string{
		"struct P { a: [u8; 2] }\nfn f(p: read P) -> View<Bytes> from p { return p.a[..]; }\n",
		"fn f(g: read [[u8; 2]; 2]) -> View<Bytes> from g { return g[1][..]; }\n",
	} {
		src := &source.File{Path: "app/src/a.pert", Bytes: []byte(code)}
		prog := checkedProgram(t, []string{"app::a"}, []*source.File{src})
		m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
		if err != nil {
			t.Errorf("%q: %v", code, err)
			continue
		}
		if p := m.Funcs[0].Params[0]; p.Type.String() == "" || !strings.HasPrefix(p.Type.String(), "RawPtr") {
			t.Errorf("%q: parameter %s, want a pointer to the caller's storage", code, p.Type)
		}
	}
}
