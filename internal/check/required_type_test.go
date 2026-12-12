package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

// D6, D27, T9, T29, T34, T37, G30: only required type premises
// contribute import roots, and disallowed forms still report independently.
func TestRequiredTypeImportFailure(t *testing.T) {
	tests := []struct {
		name, src string
		target    string
		blocked   bool
		extra     []string
	}{
		{
			name: "reached alias and independent form",
			src: `fn runtime() -> usize { return 1usize; }
const BAD: usize = if true { missing::VALUE } else { runtime() };
const ALIAS: usize = BAD;
fn callee() -> [u8; ALIAS] { return [1u8]; }
fn selected() -> usize { return len(callee()); }`,
			blocked: true,
			extra:   []string{"CONST.0002@runtime()"},
		},
		{
			name: "skipped alias in local length",
			src: `const BAD: usize = missing::VALUE;
fn selected() { let a: [u8; if true { 1usize } else { BAD }] = [1u8]; _ = a; }`,
		},
		{
			name: "declared type in a checked arm",
			src: `const BAD: missing::Type = 1u8;
fn selected() { if false { let a: u8 = BAD; _ = a; } }`,
			blocked: true,
		},
		{
			name: "wrong length type",
			src: `const BAD: bool = missing::VALUE;
fn callee() -> [u8; BAD] { return [1u8]; }
fn selected() -> usize { return len(callee()); }`,
			extra: []string{"TYPE.0001@BAD"},
		},
		{
			name: "forward reference with wrong length type",
			src: `fn callee() -> [u8; BAD] { return [1u8]; }
const BAD: bool = missing::VALUE;
fn selected() -> usize { return len(callee()); }`,
			extra: []string{"TYPE.0001@BAD"},
		},
		{
			name: "layout operand in a result length",
			src: `fn callee() -> [u8; sizeof(missing::T)] { return [1u8]; }
fn selected() -> usize { return len(callee()); }`,
			blocked: true,
		},
		{
			name: "layout operand through a reached constant",
			src: `fn runtime() -> usize { return 1usize; }
const N: usize = if true { sizeof(missing::T) } else { runtime() };
fn callee() -> [u8; N] { return [1u8]; }
fn selected() -> usize { return len(callee()); }`,
			blocked: true,
			extra:   []string{"CONST.0002@runtime()"},
		},
		{
			name: "layout operand in an unevaluated initializer arm",
			src: `const N: usize = if true { 1usize } else { sizeof(missing::T) };
fn callee() -> [u8; N] { return [1u8]; }
fn selected() -> usize { return len(callee()); }`,
		},
		{
			name: "repeat length in a checked unselected arm",
			src: `const N: usize = missing::VALUE;
fn selected() { if false { let a = [1u8; N]; _ = a; } }`,
			blocked: true,
		},
		{
			name: "repeat length in a checked unselected arm on Linux",
			src: `const N: usize = missing::VALUE;
fn selected() { if target::os == target::Os::Linux {
  if false { let a = [1u8; N]; _ = a; }
} }`,
			target:  linuxTarget,
			blocked: true,
		},
		{
			name: "repeat length in an excluded arm on Darwin",
			src: `const N: usize = missing::VALUE;
fn selected() { if target::os == target::Os::Linux {
  if false { let a = [1u8; N]; _ = a; }
} }`,
		},
		{
			name: "repeat length with an unevaluated initializer dependency",
			src: `const BAD: usize = missing::VALUE;
const N: usize = if true { 1usize } else { BAD };
fn selected() { if false { let a = [1u8; N]; _ = a; } }`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.target
			if target == "" {
				target = macTarget
			}
			src := "import app::missing;\n" + tc.src + "\nfn sibling() {}"
			prog := program(t, map[string]string{"app::m": src})
			findings := Collect(prog)
			findings = append(findings, Resolve(prog)...)
			findings = append(findings, DeclTypesTarget(prog, target)...)
			findings = append(findings, Bodies(prog, prog.TargetDescriptor(target).PointerBits)...)
			if reports := prog.SelectTargetArms([]string{macTarget, linuxTarget}); len(reports) != 0 {
				t.Fatalf("unchecked target arms: %v", reports)
			}
			findings = Cascades(prog.TargetFindings(findings, target))

			var got []string
			for _, finding := range findings {
				sp := finding.Span.(diag.Span)
				got = append(got, finding.Code+"@"+src[sp.Start:sp.End])
			}
			want := append([]string{"NAME.0001@app::missing"}, tc.extra...)
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("diagnostics: got %v, want %v", got, want)
			}
			for _, decl := range prog.Packages[0].Modules[0].File.Decls {
				fn, ok := decl.(*syntax.FnDecl)
				if !ok || fn.Name.Name != "selected" && fn.Name.Name != "sibling" {
					continue
				}
				want := fn.Name.Name == "selected" && tc.blocked
				if got := prog.FunctionHasBlockedPremise(target, fn.Sp); got != want {
					t.Errorf("%s blocked premise: got %v, want %v", fn.Name.Name, got, want)
				}
			}
		})
	}
}
