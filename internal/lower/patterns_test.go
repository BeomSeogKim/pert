package lower_test

import (
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/lex"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// S16, D22: a pattern head that names no variant is rejected by the
// checker; lowering a program that holds one anyway returns an error
// naming the stage instead of panicking.
func TestLowerPatternHeadNamesNoVariant(t *testing.T) {
	for _, src := range []string{
		"fn A() -> usize { return match target::os { A::A => 0, target::Os::Macos => 0 }; }",
		"fn f() -> usize { return match target::os { target::os => 0 }; }",
		"fn f() -> usize { return match target::os { target::Os => 0 }; }",
	} {
		file := &source.File{Path: "app/src/a.pert", Bytes: []byte(src)}
		tokens, _ := lex.Lex(file)
		parsed, ds := syntax.Parse(file, tokens)
		if len(ds) != 0 {
			t.Fatalf("parse %q: %v", src, ds)
		}
		pkg := &check.Package{Name: "app"}
		module := &check.Module{Path: "app::a", Package: pkg, Src: file, File: parsed}
		pkg.Modules = []*check.Module{module}
		prog := &check.Program{Packages: []*check.Package{pkg}}
		check.Collect(prog)
		check.Resolve(prog)
		check.DeclTypes(prog)
		check.Bodies(prog, 64)
		_, err := lower.Module(prog, module, target)
		if err == nil || !strings.Contains(err.Error(), "lowering: pattern head names no variant") {
			t.Errorf("%q: lowering error %v", src, err)
		}
	}
}
