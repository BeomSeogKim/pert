package check

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/diag"
)

// requiredConstCodes runs both phases that evaluate required constants,
// DeclTypes and Bodies, and lists their codes with the text at each span.
func requiredConstCodes(t *testing.T, mods map[string]string) string {
	t.Helper()
	return requiredConstCodesOnTarget(t, mods, "")
}

func requiredConstCodesOnTarget(t *testing.T, mods map[string]string, target string) string {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	ds := DeclTypesTarget(prog, target)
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

// T34, T35, Q2: a target's evaluator can elaborate a later struct before
// the form check. The failed evaluation and the form share one diagnostic.
func TestTargetRequiredLenOfTextField(t *testing.T) {
	const src = `@repr(usize) enum E { A = len(S(text: "a").text) }
struct A { values: [u8; len(S(text: "a").text)] }
struct S { text: View<Text> }`
	const want = `CONST.0002@len(S(text: "a").text) CONST.0002@len(S(text: "a").text)`
	if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": src}, "aarch64-apple-darwin"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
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
		{"const scalar operation", "const N: usize = wrapping_add(1usize, 1usize);", ""},         // T133
		{"const checked operation", "const N: Option<usize> = checked_add(1usize, 1usize);", ""}, // T140: an Option value
		{"length scalar operation", "struct S { a: [u8; wrapping_add(1usize, 1usize)] }", ""},    // T133
		{"repeat scalar operation", "fn f() { _ = [0u8; wrapping_add(1usize, 1usize)]; }", ""},   // T133
		{"const skipped scalar operation", "const N: usize = if true { 1usize } else { wrapping_add(1usize, 1usize) };", ""},
		{"const float arithmetic", "const B: bool = 0.1f64 + 0.2f64 == 0.3f64;", ""},                                                                                                    // T140, T3, E23
		{"dependent on a checked operation", "const N: Option<usize> = checked_add(1usize, 1usize);\nstruct S { a: [u8; match N { Some(_) => 1usize, None => 1usize / 0usize }] }", ""}, // T140
		// T35 (VOTE6 F2): constant arrays and their selections and len.
		{"const length of a constant array", "const A: [u8; 2] = [1u8, 2u8];\nconst N: usize = len(A);", ""},
		{"const text length", `const N: usize = len("a");`, `CONST.0002@len("a")`},
		{"const length of a static text view", `const S: View<Text> = "a"; const N: usize = len(S);`, "CONST.0002@len(S)"},
		{"const text view equality", `const S: View<Text> = "a"; const B: bool = S == S;`, "TYPE.0004@S == S"},
		{"const text array equality", `const S: [View<Text>; 1] = ["a"]; const B: bool = S == S;`, "TYPE.0004@S == S"},
		{"const text option inequality", `const S: Option<View<Text>> = Some("a"); const B: bool = S != S;`, "TYPE.0004@S != S"},
		{"skipped text length", `const N: usize = if true { 1usize } else { len("a") };`, `CONST.0002@len("a")`},
		{"array length", `struct S { a: [u8; len("a")] }`, `CONST.0002@len("a")`},
		{"discriminant text length", `@repr(usize) enum E { A = len("a") }`, `CONST.0002@len("a")`},
		{"skipped discriminant text length", `@repr(usize) enum E { A = if true { 1usize } else { len("a") } }`, `CONST.0002@len("a")`},
		{"skipped discriminant text field length", `@repr(usize) enum E { A = if true { 1usize } else { len(S(text: "a").text) } } struct S { text: View<Text> }`, `CONST.0002@len(S(text: "a").text)`},
		{"skipped array length using a later text field", `struct A { values: [u8; if true { 1usize } else { len(S(text: "a").text) }] } struct S { text: View<Text> }`, `CONST.0002@len(S(text: "a").text)`},
		{"evaluated discriminant text field length", `@repr(usize) enum E { A = len(S(text: "a").text) } struct S { text: View<Text> }`, `CONST.0002@len(S(text: "a").text)`},
		{"evaluated array length using a later text field", `struct A { values: [u8; len(S(text: "a").text)] } struct S { text: View<Text> }`, `CONST.0002@len(S(text: "a").text)`},
		{"repeat text length", `fn f() { _ = [0u8; len("a")]; }`, `CONST.0002@len("a")`},
		{"dependent on text length", `const N: usize = len("a"); struct S { a: [u8; N] }`, `CONST.0002@len("a")`},
		{"runtime text length", `fn f() -> usize { return len("a"); }`, ""},
		// R09-10, D6: a cycle is reported at each constant on it; a length
		// or discriminant that reaches it depends on it and is silent.
		{"cycle reached from a length", "const A: usize = B;\nconst B: usize = A;\nstruct S { a: [u8; A] }", "CONST.0001@B CONST.0001@A"},
		{"cycle reached from a discriminant", "const X: u8 = Y;\nconst Y: u8 = X;\n@repr(u8)\nenum E { A = X }", "CONST.0001@Y CONST.0001@X"},
		{"cycle reached from a repeat length", "const A: usize = B;\nconst B: usize = A;\nfn f() { _ = [0u8; A]; }", "CONST.0001@B CONST.0001@A"},
		{"cycle through a constant's own type", "const N: [u8; N] = [];", "CONST.0001@N"},
		// R09-9, D6: a typing error in a declaration length is reported by
		// typing, and the evaluator's failure that depends on it is silent.
		{"length mixed float comparison", "struct S { a: [u8; if 1.0f32 < 2.0f64 { 1usize } else { 2usize }] }", "TYPE.0001@2.0f64"},
		{"length float literal out of range", "struct S { a: [u8; if 1e39f32 < 1.0f32 { 1usize } else { 2usize }] }", "TYPE.0003@1e39f32"},
		{"length of type bool", "struct S { a: [u8; 1usize == 1usize] }", "TYPE.0001@1usize == 1usize"},
		// T140, T22: None is a constant Option value; its arm is selected.
		{"length match on a constant None", "const O: Option<u8> = None;\nstruct S { a: [u8; match O { Some(_) => 1usize / 0usize, None => 2usize }] }", ""},
		{"length unsuffixed comparison", "struct S { a: [u8; if 1 < 2 { 2usize } else { 3usize }] }", "TYPE.0002@1"},
		{"length of type u8", "struct S { a: [u8; 4u8] }", "TYPE.0001@4u8"},
		{"length of a function value", "fn g() {}\nstruct S { a: [u8; g] }", "CONST.0002@g"}, // T35
		{"length unsigned negation", "const M: u8 = 1;\nstruct S { a: [u8; convert<usize>(-M)] }", "TYPE.0004@-M"},
		// Q34 (VOTE6 F6): CONST.0001 only for members of an evaluated
		// cycle, at each member's initializer; a constant that reaches the
		// cycle from outside it is a dependent failure (D6).
		{"cycle with a dependent constant", "const A: u8 = B;\nconst B: u8 = C;\nconst C: u8 = B;", "CONST.0001@C CONST.0001@B"},
		{"cycle with a dependent constant and length", "const A: usize = B;\nconst B: usize = C;\nconst C: usize = B;\nstruct S { a: [u8; A] }", "CONST.0001@C CONST.0001@B"},
		{"unselected self-reference", "const N: u8 = if true { 1u8 } else { N };", ""},
		// T36 (VOTE6 F5): the backing type is the discriminant's expected
		// type; a well-typed expression of another type is TYPE.0001.
		{"discriminant unsuffixed", "@repr(u8)\nenum E { A = 1 }", ""},
		{"discriminant of the backing type", "@repr(u8)\nenum E { A = 1u8 }", ""},
		{"discriminant of another type", "@repr(u8)\nenum E { A = 1u16 }", "TYPE.0001@1u16"},
		{"grouped discriminant of another type", "@repr(u8)\nenum E { A = (1u16) }", "TYPE.0001@(1u16)"},
		{"discriminant operation of another type", "@repr(u8)\nenum E { A = 1u16 + 1 }", "TYPE.0001@1u16 + 1"},
		{"discriminant constant of another type", "const W: u16 = 1;\n@repr(u8)\nenum E { A = W }", "TYPE.0001@W"},
		{"discriminant outside the backing range", "@repr(u8)\nenum E { A = 300 }", "TYPE.0019@A = 300"},
		{"length of a constant array", "const A: [u8; 2] = [1u8, 2u8];\nstruct S { a: [u8; if len(A) == 2usize { 1usize } else { 1usize / 0usize }] }", ""},
		{"element of a constant array", "const A: [u8; 2] = [1u8, 2u8];\nconst X: u8 = A[1usize];\nstruct S { a: [u8; if X == 2u8 { 1usize } else { 1usize / 0usize }] }", ""},
		{"repeated constant array", "const R: [u8; 3] = [7u8; 3];\nstruct S { a: [u8; if len(R) == 3usize && R[2usize] == 7u8 { 1usize } else { 1usize / 0usize }] }", ""},
		{"field of a constant struct", "struct P { x: u8, y: [u8; 2] }\nconst K: P = P(x: 3u8, y: [4u8, 5u8]);\nstruct S { a: [u8; if K.x == 3u8 && K.y[1usize] == 5u8 { 1usize } else { 1usize / 0usize }] }", ""},
		{"constant index out of bounds", "const A: [u8; 2] = [1u8, 2u8];\nconst Z: u8 = A[2usize];", "CONST.0003@A[2usize]"},
		{"len evaluates its operand", "const L: usize = len([1u8 / 0u8]);", "CONST.0003@1u8 / 0u8"},
		{"copy of a constant array", "const A: [u8; 2] = [1u8, 2u8];\nconst B: [u8; 2] = copy(A);", "CONST.0002@copy(A)"},
		{"whole-array borrow of a constant", "const A: [u8; 2] = [1u8, 2u8];\nconst N: usize = len(A[..]);", "CONST.0002@A[..]"},
		{"free function value", "fn g() -> u8 { return 1u8; }\nconst F: fn() -> u8 = g;", "CONST.0002@g"},
		{"selected and skipped free function values", "fn g() -> u8 { return 1u8; }\nconst F: fn() -> u8 = if true { g } else { g };", "CONST.0002@g CONST.0002@g"},
		// T133, E17, E22, T6: the built-in scalar operations evaluate in a
		// required constant; the length is valid only if every value holds.
		{"scalar operations evaluate", "struct S { a: [u8; if wrapping_add(250u8, 10u8) == 4u8 && saturating_add(250u8, 10u8) == 255u8 && wrapping_sub(3u8, 5u8) == 254u8 && saturating_sub(5u8, 10u8) == 0u8 && wrapping_mul(16u8, 17u8) == 16u8 && saturating_mul(-100i8, 2i8) == -128i8 && wrapping_neg(-128i8) == -128i8 && saturating_neg(-128i8) == 127i8 && wrapping_add(127i8, 1i8) == -128i8 && rotate_left(0x81u8, 1usize) == 3u8 && rotate_right(1u8, 9usize) == 128u8 && rotate_left(-128i8, 1usize) == 1i8 && swap_bytes(0x1234u16) == 0x3412u16 && swap_bytes(-2i16) == -257i16 && count_ones(0xF0u8) == 4usize && count_ones(-1i32) == 32usize && leading_zeros(1u32) == 31usize && trailing_zeros(0u16) == 16usize && leading_zeros(0u64) == 64usize && trailing_zeros(8usize) == 3usize && low_bits<u8>(0x1FFu16) == 255u8 && low_bits<i8>(0xFFu16) == -1i8 { 1usize } else { 1usize / 0usize }] }", ""},
		{"scalar operation selects", "struct S { a: [u8; if saturating_add(200u8, 100u8) == 44u8 { 1usize } else { 1usize / 0usize }] }", "CONST.0003@1usize / 0usize"},
		{"scalar operation in a skipped arm", "const N: usize = if true { 1usize } else { wrapping_add(1usize, 1usize) };", ""},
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
		{"unsuffixed float", "struct S { a: [u8; if 0.5 < 1.0 { 1usize } else { 2usize }] }", "TYPE.0002@0.5"},
		{"float arithmetic", "struct S { a: [u8; if 0.5f64 + 0.5f64 == 1.0f64 { 1usize } else { 1usize / 0usize }] }", ""}, // T140, E23
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// G10, G30, R09-delta note: a condition with a layout query, directly or
// through a constant it names, depends on the target, so the
// target-neutral Bodies establishes no value for it; a target-independent
// constant condition is established.
func TestConstantBoolsTargetDependent(t *testing.T) {
	src := "const W: bool = sizeof(u64) == 8usize;\nconst D: bool = true;\n" +
		"fn a() -> u8 { if sizeof(usize) == 8usize { return 1u8; } return 2u8; }\n" +
		"fn b() -> u8 { if W { return 1u8; } return 2u8; }\n" +
		"fn c() -> u8 { if D { return 1u8; } return 2u8; }\n"
	prog := program(t, map[string]string{"app::a": src})
	Collect(prog)
	Resolve(prog)
	DeclTypes(prog)
	if ds := Bodies(prog, 64); len(ds) != 0 {
		t.Fatalf("bodies: %v", ds)
	}
	var got []string
	for e, v := range prog.Info.ConstantBools {
		sp := bodySpan(e)
		got = append(got, fmt.Sprintf("%s=%t", prog.Packages[0].Modules[0].Src.Bytes[sp.Start:sp.End], v))
	}
	if len(got) != 1 || got[0] != "D=true" {
		t.Errorf("established %v, want only D=true", got)
	}
}

// I19, T9, R10-2: a repeated constant array keeps one element and its
// count, so check memory does not grow with the declared length; the
// elements lowering must write out are bounded, with CONST.0004 beyond.
func TestRepeatedConstants(t *testing.T) {
	const n = "65537"
	prog := program(t, map[string]string{"app::a": "const Z: [u8; " + n + "] = [0u8; " + n + "];\nconst W: [u16; 4] = [7u16; 4];\n"})
	Collect(prog)
	Resolve(prog)
	DeclTypes(prog)
	if ds := Bodies(prog, 64); len(ds) != 0 {
		t.Fatalf("bodies: %v", ds)
	}
	for _, name := range []string{"Z", "W"} {
		k := prog.Packages[0].Modules[0].Scope.Names[name].(*Const)
		if k.Value == nil || k.Value.Repeat == 0 || len(k.Value.Elems) != 1 {
			t.Errorf("%s: want one repeated element, got %+v", name, k.Value)
		}
	}
	for _, tc := range []struct{ src, want string }{
		{"const B: [u8; 1048577] = [3u8; 1048577];", "CONST.0004@[3u8; 1048577]"},
		{"const S: [u8; 4] = [3u8; 4];", ""},
		{"const L: [u8; 4194304] = [0u8; 4194304];", ""}, // zero: one zero initializer
	} {
		if got := requiredConstCodes(t, map[string]string{"app::a": tc.src}); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.src, got, tc.want)
		}
	}
}
