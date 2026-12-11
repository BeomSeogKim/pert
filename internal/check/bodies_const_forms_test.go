package check

import (
	"strings"
	"testing"

	"pert/internal/diag"
)

// requiredConstCodes runs both phases that evaluate required constants,
// DeclTypes and Bodies, and lists their codes with the text at each span.
func requiredConstCodes(t *testing.T, mods map[string]string) string {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	ds := DeclTypes(prog)
	ds = append(ds, Bodies(prog, 64)...)
	var c []string
	for _, d := range ds {
		sp := d.Span.(diag.Span)
		text := ""
		for _, mod := range prog.Packages[0].Modules {
			if mod.Src.Path == sp.Path {
				text = string(mod.Src.Bytes[sp.Start:sp.End])
			}
		}
		c = append(c, d.Code+"@"+text)
	}
	return strings.Join(c, " ")
}

// T34: every operand and arm of a required constant, also one that I2
// skips, uses only T29 and I19 forms; evaluation errors only where
// evaluation reaches (T29, Q5). Q32: one CONST.0003 per failing defining
// operation; references that depend on it are silent (D6).
func TestRequiredConstForms(t *testing.T) {
	const g = "fn g() -> usize { return 2usize; }\n"
	tests := []struct{ name, src, want string }{
		{"const skipped else call", g + "const N: usize = if true { 2usize } else { g() };", "CONST.0002@g()"},
		{"const skipped then call", g + "const N: usize = if false { g() } else { 2usize };", "CONST.0002@g()"},
		{"const evaluated call", g + "const N: usize = if false { 2usize } else { g() };", "CONST.0002@g()"},
		{"const skipped match arm call", g + "const N: usize = match true { true => 1usize, false => g() };", "CONST.0002@g()"},
		{"const skipped operand call", "fn h() -> bool { return true; }\nconst B: bool = false && h();", "CONST.0002@h()"},
		{"const two calls", g + "const N: usize = if true { g() } else { g() + 1usize };", "CONST.0002@g() CONST.0002@g()"},
		{"length skipped call", g + "struct S { a: [u8; if true { 2usize } else { g() }] }", "CONST.0002@g()"},
		{"discriminant skipped call", "fn d() -> u8 { return 1u8; }\n@repr(u8)\nenum E { A = if true { 1u8 } else { d() } }", "CONST.0002@d()"},
		{"repeat skipped call", g + "fn f() -> [u8; 2] { return [0u8; if true { 2usize } else { g() }]; }", "CONST.0002@g()"},
		{"repeat skipped local", "fn f(n: usize) -> [u8; 2] { return [0u8; if true { 2usize } else { n }]; }", "CONST.0002@n"},
		{"const skipped division", "const N: usize = if true { 2usize } else { 1usize / 0usize };", ""},
		{"length skipped division", "struct S { a: [u8; if false { 1usize / 0usize } else { 1usize }] }", ""},
		{"const skipped operand division", "const B: bool = true || 1usize / 0usize == 0usize;", ""},
		{"const evaluated division", "const N: usize = if false { 2usize } else { 1usize / 0usize };", "CONST.0003@1usize / 0usize"},
		{"dependent length", "const N: usize = 1usize / 0usize;\nstruct S { a: [u8; N] }", "CONST.0003@1usize / 0usize"},
		{"dependent constant", "const N: usize = 1usize / 0usize;\nconst M: usize = N + 1usize;", "CONST.0003@1usize / 0usize"},
		{"dependent repeat", "const N: usize = 1usize / 0usize;\nfn f() { _ = [0u8; N]; }", "CONST.0003@1usize / 0usize"},
		{"dependent discriminant", "const N: u8 = 255u8 + 1u8;\n@repr(u8)\nenum E { A = N }", "CONST.0003@255u8 + 1u8"},
		{"dependent on a call", g + "const N: usize = g();\nstruct S { a: [u8; N] }", "CONST.0002@g()"},
		// R09-2: an intrinsic that is not a scalar operation is outside T29.
		{"const unreachable", "const N: u8 = unreachable();", "CONST.0002@unreachable()"},
		{"const skipped unreachable", "const N: u8 = if true { 1u8 } else { unreachable() };", "CONST.0002@unreachable()"},
		{"length skipped unreachable", "struct S { a: [u8; if true { 1usize } else { unreachable() }] }", "CONST.0002@unreachable()"},
		{"const assert", "const U: () = assert(true);", "CONST.0002@assert(true)"},
		{"length typed memory intrinsic", "const A: [u8; 1] = [1u8];\nstruct S { a: [u8; if true { 1usize } else { load_le<usize>(A[..], 0usize) }] }", "CONST.0002@load_le<usize>(A[..], 0usize) TYPE.0006@load_le<usize>(A[..], 0usize)"},
		// R09-4, V4: a T29 form that the stage-0 evaluator lacks is
		// unsupported where it is evaluated, and silent where it is skipped.
		{"const scalar operation", "const N: usize = wrapping_add(1usize, 1usize);", "TOOL.0015@wrapping_add(1usize, 1usize)"},
		{"length scalar operation", "struct S { a: [u8; wrapping_add(1usize, 1usize)] }", "TOOL.0015@wrapping_add(1usize, 1usize)"},
		{"repeat scalar operation", "fn f() { _ = [0u8; wrapping_add(1usize, 1usize)]; }", "TOOL.0015@wrapping_add(1usize, 1usize)"},
		{"const skipped scalar operation", "const N: usize = if true { 1usize } else { wrapping_add(1usize, 1usize) };", ""},
		{"const float arithmetic", "const B: bool = 0.1f64 + 0.2f64 == 0.3f64;", "TOOL.0015@0.1f64 + 0.2f64"},
		{"dependent on a gap", "const N: usize = wrapping_add(1usize, 1usize);\nstruct S { a: [u8; N] }", "TOOL.0015@wrapping_add(1usize, 1usize)"},
		{"const length of a constant array", "const A: [u8; 2] = [1u8, 2u8];\nconst N: usize = len(A);", "TOOL.0015@len(A)"},
		{"own operation beside a dependency", "const N: usize = 1usize / 0usize;\nstruct S { a: [u8; 1usize - 2usize + N] }", "CONST.0003@1usize - 2usize CONST.0003@1usize / 0usize"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// Q32, D6: a failing operation in another module's constant is reported
// there once, not again at the length that names it.
func TestRequiredConstCrossModule(t *testing.T) {
	got := requiredConstCodes(t, map[string]string{
		"app::z":    "pub const N: usize = 1usize / 0usize;",
		"app::test": "import app::z; fn f(x: read [u8; z::N]) -> usize { return len(x); }",
	})
	if want := "CONST.0003@1usize / 0usize"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// S11, S12, I2, T24: a statement match ends when every arm that can be
// selected ends, and && or || ends when a constant selects a diverging
// right operand; an arm or operand that can complete keeps FLOW.0001.
func TestSelectedDivergence(t *testing.T) {
	const stop = "fn stop() -> never { unreachable(); }\n"
	tests := []struct{ name, src, want string }{
		{"shadowed arm", "fn f() -> never { match () { () => { unreachable(); }, _ => {} } }", ""},
		{"selected arm completes", "fn f() -> never { match () { () => {}, _ => { unreachable(); } } }", "FLOW.0001"},
		{"unknown subject", "fn f(x: u8) -> never { match x { 1 => { unreachable(); }, _ => {} } }", "FLOW.0001"},
		{"constant and", stop + "const D: bool = true;\nfn f() -> never { _ = D && stop(); }", ""},
		{"constant or", stop + "const D: bool = 1usize > 2usize;\nfn f() -> never { _ = D || stop(); }", ""},
		{"constant skips", stop + "const D: bool = false;\nfn f() -> never { _ = D && stop(); }", "FLOW.0001"},
		{"parameter", stop + "fn f(d: bool) -> never { _ = d && stop(); }", "FLOW.0001"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// T3, T29, E24: a float literal is rounded to its type and compared in a
// required constant; float arithmetic stays outside the stage-0
// evaluator, and an unsuffixed float has no type before typing.
func TestRequiredConstFloat(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"comparison", "fn f(x: read [u8; if 0.0f32 < 1.0f32 { 1 } else { 2 }]) {}", ""},
		{"negative zero equals zero", "struct S { a: [u8; if -0.0f64 == 0.0f64 { 1usize } else { 2usize }] }", ""},
		{"rounded to f32", "struct S { a: [u8; if 0.1f32 == 0.10000000149011612f32 { 1usize } else { 1usize / 0usize }] }", ""},
		{"named float constant", "const X: f64 = -1.5;\nstruct S { a: [u8; if X <= -1.5f64 { 1usize } else { 1usize / 0usize }] }", ""},
		{"comparison selects", "struct S { a: [u8; if 2.0f64 > 1.0f64 { 1usize / 0usize } else { 1usize }] }", "CONST.0003@1usize / 0usize"},
		{"unsuffixed float", "struct S { a: [u8; if 0.5 < 1.0 { 1usize } else { 2usize }] }", "CONST.0002@0.5"},
		{"float arithmetic", "struct S { a: [u8; if 0.5f64 + 0.5f64 == 1.0f64 { 1usize } else { 2usize }] }", "TOOL.0015@0.5f64 + 0.5f64"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
