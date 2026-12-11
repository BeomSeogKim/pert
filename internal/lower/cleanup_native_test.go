package lower_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// O22–O24, O28, I5, I14, H2, H12, E4: the C allocator observes the order
// and identity/size of each release and the worker's Result cleanup thread.
// Only the test bridge receives the grant.
func TestCleanupNative(t *testing.T) {
	code, err := os.ReadFile("testdata/cleanup/paths.pert")
	if err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("testdata/cleanup/harness.c")
	if err != nil {
		t.Fatal(err)
	}
	src := &source.File{Path: "app/src/cleanup.pert", Bytes: code}
	prog := checkedProgram(t, []string{"app::cleanup"}, []*source.File{src})
	if ds := append(append(check.Ownership(prog), check.Loans(prog)...), check.Authority(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	if _, ds := check.Noalloc(prog); len(ds) != 0 {
		t.Fatalf("noalloc: %v", ds)
	}
	mod := prog.Packages[0].Modules[0]
	var threaded *syntax.FnDecl
	for _, decl := range mod.File.Decls {
		if fn, ok := decl.(*syntax.FnDecl); ok && fn.Name.Name == "threaded_cleanup" {
			threaded = fn
			break
		}
	}
	if threaded == nil {
		t.Fatal("missing threaded_cleanup fixture")
	}
	m, err := lower.TestModule(prog, mod, target, map[*syntax.FnDecl]bool{threaded: true})
	if err != nil {
		t.Fatal(err)
	}
	run := interp.Run(m, "app::cleanup::normal", []interp.Value{{}}, nil)
	if run.Unavailable == "" || run.Trap != nil {
		t.Fatalf("I24: allocator and Buffer are outside reference execution: %+v", run)
	}
	for _, fn := range m.Funcs {
		switch fn.Name {
		case "app::cleanup::normal":
			fn.Exported = "cleanup_normal"
		case "app::cleanup::trapping":
			fn.Exported = "cleanup_trapping"
		case "app::cleanup::allocation_failure":
			fn.Exported = "cleanup_allocation_failure"
		}
	}
	entry := lower.TestEntry(prog, threaded, "cleanup_threaded")
	entry.Exported = "cleanup_threaded"
	m.Funcs = append(m.Funcs, entry)
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, string(harness), opt)
			const want = "BAC" + "!DEFGJKLHIm" + "OMN" + "lQPRQlPST" + "UVWX" + "YacdbeZacdbe" + "jihfg" + "kk" + "tsrq"
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("normal: %v, output %q, expected %q", err, out, want)
			}
			if out, err := exec.Command(exe, "allocation_failure").CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("allocation failure: %v, output %q", err, out)
			}
			if out, err := exec.Command(exe, "threaded").CombinedOutput(); err != nil || string(out) != "ABCDEFywx" {
				t.Fatalf("thread cleanup: %v, output %q, want ABCDEFywx", err, out)
			}
			cmd := exec.Command(exe, "trap")
			var stderr strings.Builder
			cmd.Stderr = &stderr
			if out, err := cmd.Output(); err == nil || len(out) != 0 || !strings.Contains(stderr.String(), "unreachable_executed") {
				t.Fatalf("trap: %v, stdout %q, stderr %q", err, out, stderr.String())
			}
		})
	}
}
