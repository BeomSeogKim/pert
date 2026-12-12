package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// T32: the storage walks terminate on a by-value recursion cycle, leaving
// the existing LLVM layout guard to report that no finite representation
// can be emitted. The seeds keep their reported text, so the unused
// locals they name are reports (NAME.0009), never errors.
func TestRecursiveTypeEmission(t *testing.T) {
	paths, err := filepath.Glob("testdata/t220/*.pert")
	if err != nil || len(paths) != 7 {
		t.Fatalf("T220 inputs: %v, %v", paths, err)
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			prog, module := reportedProgram(t, &source.File{Path: "app/src/a.pert", Bytes: data})
			m, err := lower.Module(prog, module, target)
			if err != nil {
				t.Fatalf("lowering: %v", err)
			}
			if _, err := llvm.Emit(m, target, "13.0"); err == nil || !strings.Contains(err.Error(), "contains itself by value") {
				t.Errorf("emission: expected the existing recursive layout error, got %v", err)
			}
		})
	}
}

// reportedProgram checks src as module app::a and fails on any diagnostic
// other than a report.
func reportedProgram(t *testing.T, src *source.File) (*check.Program, *check.Module) {
	t.Helper()
	tokens, ds := lex.Lex(src)
	file, syntactic := syntax.Parse(src, tokens)
	ds = append(ds, syntactic...)
	pkg := &check.Package{Name: "app"}
	module := &check.Module{Path: "app::a", Package: pkg, Src: src, File: file}
	pkg.Modules = []*check.Module{module}
	prog := &check.Program{Packages: []*check.Package{pkg}}
	ds = append(ds, check.Collect(prog)...)
	ds = append(ds, check.Resolve(prog)...)
	ds = append(ds, check.DeclTypes(prog)...)
	ds = append(ds, check.Bodies(prog, 64)...)
	for _, d := range ds {
		if d.Sev != diag.Report {
			t.Fatalf("check: %v", d)
		}
	}
	return prog, module
}
