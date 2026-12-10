package lower_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/lex"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

const target = "aarch64-apple-darwin"

func checkedProgram(t *testing.T, paths []string, sources []*source.File) *check.Program {
	t.Helper()
	pkg := &check.Package{Name: "app"}
	for i, src := range sources {
		tokens, ds := lex.Lex(src)
		if len(ds) != 0 {
			t.Fatalf("lex %s: %v", src.Path, ds)
		}
		file, ds := syntax.Parse(src, tokens)
		if len(ds) != 0 {
			t.Fatalf("parse %s: %v", src.Path, ds)
		}
		pkg.Modules = append(pkg.Modules, &check.Module{Path: paths[i], Package: pkg, Src: src, File: file})
	}
	prog := &check.Program{Packages: []*check.Package{pkg}}
	for _, stage := range []struct {
		name string
		run  func(*check.Program) []diag.Occurrence
	}{
		{"Collect", check.Collect},
		{"Resolve", check.Resolve},
		{"DeclTypes", check.DeclTypes},
		{"Bodies", func(p *check.Program) []diag.Occurrence { return check.Bodies(p, 64) }},
	} {
		if ds := stage.run(prog); len(ds) != 0 {
			t.Fatalf("%s: %v", stage.name, ds)
		}
	}
	return prog
}

func milestoneProgram(t *testing.T) *check.Program {
	t.Helper()
	paths := []string{"app::codec::hot", "app::os::decoder_abi"}
	files := []string{"hot.pert", "abi.pert"}
	logical := []string{"app/src/codec/hot.pert", "app/src/os/decoder_abi.pert"}
	var sources []*source.File
	for i, name := range files {
		data, err := os.ReadFile(filepath.Join("..", "syntax", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, &source.File{Path: logical[i], Bytes: data})
	}
	return checkedProgram(t, paths, sources)
}

func TestGivenLowerMilestone(t *testing.T) {
	prog := milestoneProgram(t)
	modules := prog.Packages[0].Modules
	hot, err := lower.Module(prog, modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	abi, err := lower.Module(prog, modules[1], target)
	if err != nil {
		t.Fatal(err)
	}
	if len(hot.Funcs) != 1 || hot.Funcs[0].Name != "app::codec::hot::decode" {
		t.Fatalf("hot must contain just decode after skipping @test: %v", hot.Funcs)
	}
	if len(abi.Funcs) != 1 || abi.Funcs[0].Exported != "record_decode" || !abi.Funcs[0].CABI {
		t.Fatalf("missing record_decode C export: %v", abi.Funcs)
	}
	for _, m := range []*ir.Module{hot, abi} {
		for _, f := range m.Funcs {
			for _, b := range f.Blocks {
				if b.Term == nil {
					t.Errorf("%s b%d: missing terminator", f.Name, b.ID)
				}
				for _, op := range b.Ops {
					if op.Site.File == nil || op.Site.Start >= op.Site.End {
						t.Errorf("%s b%d: missing site for %v", f.Name, b.ID, op.Kind)
					}
				}
			}
		}
	}

	// Emit has a single function table and gives Pert definitions internal
	// linkage. Combine independently lowered functions for this native unit.
	native := &ir.Module{Path: "app", Target: target}
	native.Funcs = append(native.Funcs, hot.Funcs...)
	native.Funcs = append(native.Funcs, abi.Funcs...)
	ll, err := llvm.Emit(native, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("clang", func(t *testing.T) {
		runClang(t, ll, decoderHarness)
	})
}

func runClang(t *testing.T, ll, harness string) {
	t.Helper()
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	dir := t.TempDir()
	llFile := filepath.Join(dir, "pert.ll")
	cFile := filepath.Join(dir, "harness.c")
	object := filepath.Join(dir, "pert.o")
	exe := filepath.Join(dir, "harness")
	if err := os.WriteFile(llFile, []byte(ll), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cFile, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	clang := func(args ...string) {
		t.Helper()
		cmd := exec.Command(xcrun, append([]string{"clang", "-target", "arm64-apple-macosx13.0"}, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", cmd.Args, err, output)
		}
	}
	clang("-O2", "-c", llFile, "-o", object)
	clang(cFile, object, "-o", exe)
	if output, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("harness: %v\n%s", err, output)
	}
}

const decoderHarness = `#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern uint8_t record_decode(const uint8_t *src, size_t size, uint32_t limit,
                             const uint8_t **out, size_t *out_len);

static int check(const char *name, const uint8_t *src, size_t size,
                 uint8_t expected) {
    const uint8_t *out = NULL;
    size_t out_len = 0;
    uint8_t status = record_decode(src, size, 10, &out, &out_len);
    if (status != expected || (expected == 0 && (out != src + 4 || out_len != 2))) {
        fprintf(stderr, "%s: status=%u, out=%p, out_len=%zu\n",
                name, (unsigned)status, (const void *)out, out_len);
        return 1;
    }
    return 0;
}

int main(void) {
    const uint8_t valid[] = {0, 0, 0, 2, 'h', 'i'};
    const uint8_t past_end[] = {0, 0, 0, 9, 'h', 'i'};
    const uint8_t oversized[] = {0, 0, 0, 20};
    const uint8_t short_length[] = {0, 0};
    int failed = 0;
    failed |= check("valid", valid, sizeof valid, 0);
    failed |= check("past end", past_end, sizeof past_end, 1);
    failed |= check("oversized", oversized, sizeof oversized, 2);
    failed |= check("short length", short_length, sizeof short_length, 1);
    failed |= check("empty null input", NULL, 0, 1);
    return failed;
}
`
