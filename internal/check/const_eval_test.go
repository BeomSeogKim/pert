package check

import (
	"math"
	"testing"
)

// T140: the T29 scalar operations and values that the stage-0 evaluator
// lacked (T133 #8). Each row is a required length that is valid only if
// every listed value holds: a wrong value evaluates 1usize / 0usize
// (CONST.0003).
func TestConstEvaluatorValues(t *testing.T) {
	holds := func(cond string) string {
		return "struct S { a: [u8; if " + cond + " { 1usize } else { 1usize / 0usize }] }"
	}
	tests := []struct{ name, src, want string }{
		// E17, E19: checked operations are Some exactly without overflow
		// or a trap of the ordinary operator.
		{"checked add", holds("checked_add(250u8, 5u8) == Some(255u8) && checked_add(250u8, 6u8) == None && checked_add(-128i8, -1i8) == None"), ""},
		{"checked sub mul neg", holds("checked_sub(0u8, 1u8) == None && checked_sub(5i8, 7i8) == Some(-2i8) && checked_mul(16u8, 16u8) == None && checked_mul(-8i8, 16i8) == Some(-128i8) && checked_neg(-128i8) == None && checked_neg(127i8) == Some(-127i8)"), ""},
		{"checked div rem", holds("checked_div(7i8, 0i8) == None && checked_div(-128i8, -1i8) == None && checked_div(-7i8, 2i8) == Some(-3i8) && checked_rem(-128i8, -1i8) == Some(0i8) && checked_rem(-7i8, 2i8) == Some(-1i8) && checked_rem(1u8, 0u8) == None"), ""},
		// T6, K5: representability and discriminants.
		{"checked_int", holds("checked_int<u8>(255u16) == Some(255u8) && checked_int<u8>(256u16) == None && checked_int<u8>(-1i8) == None && checked_int<i64>(-1i8) == Some(-1i64)"), ""},
		{"checked_enum", "@repr(u8)\nenum E { A = 1, B = 250 - 50 }\n" + holds("checked_enum<E>(200u16) == Some(E::B) && checked_enum<E>(1u8) == Some(E::A) && checked_enum<E>(456u16) == None && checked_enum<E>(-1i8) == None"), ""},
		// T3, T7: one rounding to nearest even from the exact value.
		{"to_float", holds("to_float<f32>(16777217u32) == 16777216.0f32 && to_float<f32>(16777219u32) == 16777220.0f32 && to_float<f64>(9007199254740993u64) == 9007199254740992.0f64 && to_float<f32>(0.1f64) == 0.1f32 && to_float<f64>(0.1f32) == 0.10000000149011612f64"), ""},
		{"trunc_int", holds("trunc_int<u8>(2.9f64) == Some(2u8) && trunc_int<i8>(-2.9f32) == Some(-2i8) && trunc_int<u8>(255.9f64) == Some(255u8) && trunc_int<u8>(256.0f64) == None && trunc_int<u8>(-1.0f64) == None && trunc_int<u8>(-0.5f64) == Some(0u8) && trunc_int<i32>(0.0f64 / 0.0f64) == None && trunc_int<i32>(1.0f64 / 0.0f64) == None"), ""},
		// T3, E23, E24: IEEE arithmetic, rounded per operation in the type.
		{"f64 arithmetic", holds("0.1f64 + 0.2f64 != 0.3f64 && 0.1f64 + 0.2f64 == 0.30000000000000004f64 && 1.0f64 / 3.0f64 == 0.3333333333333333f64 && 2.0f64 * 1.5f64 - 0.5f64 == 2.5f64"), ""},
		{"f32 arithmetic", holds("16777216.0f32 + 1.0f32 == 16777216.0f32 && 0.1f32 + 0.2f32 == 0.3f32 && 1.0f32 / 3.0f32 == 0.33333334f32"), ""},
		{"special values", holds("1.0f64 / 0.0f64 > 1e308f64 && -1.0f64 / 0.0f64 < -1e308f64 && 0.0f64 / 0.0f64 != 0.0f64 / 0.0f64 && 1.0f64 / -0.0f64 < 0.0f64 && -0.0f64 == 0.0f64 && 1e-320f64 / 10.0f64 > 0.0f64"), ""},
		{"float negation", "const X: f32 = 1.5f32;\n" + holds("-X * 2.0f32 == -3.0f32"), ""},
		// T22, E26: payload variants and structural equality.
		{"payload variants", "enum P { Pair(u8, u16), Empty }\nconst A: P = P::Pair(1u8, 2u16);\n" + holds("match A { P::Pair(_, _) => true, P::Empty => false } && Some(3u8) != Some(4u8) && Some(3u8) != None"), ""},
		{"result values", "const R: Result<u8, u16> = Err(7u16);\n" + holds("match R { Ok(_) => false, Err(_) => true }"), ""},
		{"struct equality", "struct S2 { a: u8, b: f32 }\nconst X: S2 = S2(a: 1u8, b: 0.5f32);\n" + holds("X != S2(a: 1u8, b: 1.5f32) && X == S2(a: 1u8, b: 0.25f32 + 0.25f32)"), ""},
		{"array equality", holds("[1u8, 2u8] != [1u8, 3u8] && [7u8; 3] == [7u8, 7u8, 7u8] && [Some(1u8), None] == [Some(1u8), None]"), ""},
		// T29: an invalid evaluation inside a new form is still CONST.0003.
		{"trap inside checked operand", "const N: Option<u8> = checked_add(255u8 + 1u8, 1u8);", "CONST.0003@255u8 + 1u8"},
		{"trap inside a payload", "const N: Option<u8> = Some(1u8 / 0u8);", "CONST.0003@1u8 / 0u8"},
		{"trap inside to_float", "const F: f32 = to_float<f32>(1u8 - 2u8);", "CONST.0003@1u8 - 2u8"},
		// B-16: the forms in every context a constant is required.
		{"discriminant", "@repr(u8)\nenum E { A = match checked_add(250u8, 10u8) { Some(_) => 1u8, None => 2u8 } }", ""},
		{"repeat count", "fn f() -> [u8; 3] { return [0u8; if 1.5f64 * 2.0f64 == 3.0f64 { 3usize } else { 4usize }]; }", ""},
		{"float in a length", "const F: f64 = to_float<f64>(3u8) / 2.0f64;\n" + holds("trunc_int<u8>(F) == Some(1u8)"), ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// T140, B1, I22: the converted values lowering keeps, bit for bit.
func TestConstEvaluatorKeptValues(t *testing.T) {
	src := "const A: f32 = 0.1f32 + 0.2f32;\nconst B: f64 = 0.0f64 / 0.0f64;\nconst C: f64 = 1.0f64 / -0.0f64;\n" +
		"const D: Option<u8> = checked_mul(16u8, 15u8);\nconst E: [Option<f32>; 2] = [Some(1.5f32), None];\n" +
		"enum P { Pair(u8, f64), Empty }\nconst F: P = P::Pair(3u8, -0.0f64);\nconst G: f32 = -0.0f32;\n"
	prog, ds, _ := targetProgram(t, src, macTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	value := func(name string) *ConstValue {
		k, _ := prog.Packages[0].Modules[0].Scope.Lookup(name).(*Const)
		if k == nil || k.Value == nil {
			t.Fatalf("constant %s has no value", name)
		}
		return k.Value
	}
	if got := math.Float32bits(float32(value("A").Float)); got != math.Float32bits(float32(0.1)+float32(0.2)) {
		t.Errorf("A bits %#x", got)
	}
	if !math.IsNaN(value("B").Float) {
		t.Errorf("B = %v, want NaN", value("B").Float)
	}
	if !math.IsInf(value("C").Float, -1) {
		t.Errorf("C = %v, want -Inf", value("C").Float)
	}
	if d := value("D"); d.Variant == nil || d.Variant.Name != "Some" || d.Elems[0].Number.Int64() != 240 {
		t.Errorf("D = %+v", d)
	}
	if e := value("E"); len(e.Elems) != 2 || e.Elems[0].Elems[0].Float != 1.5 || e.Elems[1].Variant.Name != "None" {
		t.Errorf("E = %+v", e)
	}
	if f := value("F"); f.Variant == nil || f.Variant.Name != "Pair" || len(f.Elems) != 2 || math.Float64bits(f.Elems[1].Float) != 1<<63 {
		t.Errorf("F = %+v", f)
	}
	if g := value("G"); g.Zero() || math.Float64bits(g.Float) != 1<<63 {
		t.Errorf("G = %+v, want -0.0, not zero storage", g)
	}
}

// T21, K5, I19, Q34: a known match decides the lookup, while a lookup
// that needs its own unresolved discriminant forms a constant cycle.
func TestConstCheckedEnumOrder(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"later enum", "struct S { a: [u8; if checked_enum<E>(2u8) == Some(E::B) { 1usize } else { 1usize / 0usize }] }\n@repr(u8)\nenum E { A = 1, B = 2 }", ""},
		{"earlier enum", "@repr(u8)\nenum E { A = 1, B = 2 }\nstruct S { a: [u8; if checked_enum<E>(2u8) == Some(E::B) { 1usize } else { 1usize / 0usize }] }", ""},
		{"later enum in discriminant", "@repr(u8) enum E { A = match checked_enum<F>(2u8) { Some(_) => 1u8, None => 1u8 / 0u8 } }\n@repr(u8) enum F { A = 2 }", ""},
		{"later enum miss", "struct S { a: [u8; if checked_enum<E>(2u8) == None { 1usize } else { 1usize / 0usize }] }\n@repr(u8) enum E { A = 1 }", ""},
		{"own enum", "@repr(u8)\nenum E { A = 1, B = match checked_enum<E>(1u8) { Some(_) => 2u8, None => 1u8 / 0u8 } }", ""},
		{"own enum independent later match", "@repr(u8) enum E { A = if checked_enum<E>(2u8) == Some(E::B) { 1u8 } else { 1u8 / 0u8 }, B = 2 }", ""},
		{"own enum outside backing range", "@repr(u8) enum E { A = match checked_enum<E>(256u16) { Some(_) => 1u8 / 0u8, None => 1u8 } }", ""},
		{"own enum cycle", "@repr(u8) enum E { A = 1, B = if checked_enum<E>(2u8) == None { 2u8 } else { 3u8 } }", "CONST.0001@if checked_enum<E>(2u8) == None { 2u8 } else { 3u8 }"},
		{"cycle between enums", "struct S { a: [u8; if checked_enum<E>(1u8) == None { 1usize } else { 2usize }] }\n@repr(u8) enum E { A = if checked_enum<F>(1u8) == None { 1u8 } else { 2u8 } }\n@repr(u8) enum F { B = if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 } }", "CONST.0001@if checked_enum<F>(1u8) == None { 1u8 } else { 2u8 } CONST.0001@if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 }"},
		{"cycle through a const", "const N: u8 = if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 };\n@repr(u8) enum E { A = N }", "CONST.0001@if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 } CONST.0001@N"},
		{"multiple cycles", "@repr(u8) enum E { A = if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 }, B = if checked_enum<E>(2u8) == None { 2u8 } else { 3u8 } }", "CONST.0001@if checked_enum<E>(1u8) == None { 1u8 } else { 2u8 } CONST.0001@if checked_enum<E>(2u8) == None { 2u8 } else { 3u8 }"},
		{"skipped cycle", "@repr(u8) enum E { A = if true { 1u8 } else { if checked_enum<E>(1u8) == None { 2u8 } else { 3u8 } } }", ""},
		{"failed later discriminant", "struct S { a: [u8; if checked_enum<E>(2u8) == None { 1usize } else { 2usize }] }\n@repr(u8) enum E { A = 1u8 / 0u8 }", "CONST.0003@1u8 / 0u8"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, target := range []string{"", "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"} {
				if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": test.src}, target); got != test.want {
					t.Errorf("target %q: got %q, want %q", target, got, test.want)
				}
			}
		})
	}
}

// T9, T17, T21, I19, Q34: layout can demand discriminants and vice versa.
func TestConstCheckedEnumLayout(t *testing.T) {
	const array = "struct S { a: [u8; if checked_enum<E>(2usize) == Some(E::B) { 1usize } else { 1usize / 0usize }] }"
	const enum = "@repr(usize) enum E { A = sizeof(S), B = 2 }"
	const cyclic = "@repr(usize) enum E { A = sizeof(S) }"
	const cyclicLength = "if checked_enum<E>(1usize) == None { 1usize } else { 2usize }"
	for _, tc := range []struct{ name, src, want string }{
		{"array first", array + "\n" + enum, ""},
		{"enum first", enum + "\n" + array, ""},
		{"nested shape", array + "\n@repr(usize) enum E { A = sizeof(T), B = 2 }\nstruct T { a: [u8; sizeof(S)] }", ""},
		{"dependent layout cycle", cyclic + "\nstruct S { a: [u8; " + cyclicLength + "] }", "CONST.0001@sizeof(S)"},
		{"dependent const type", "struct S { a: [u8; len(C)] }\n" + cyclic + "\nconst C: [u8; " + cyclicLength + "] = [1u8; 2usize];", "CONST.0001@sizeof(S)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": tc.src}, "aarch64-apple-darwin"); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConstCheckedEnumForwardModule(t *testing.T) {
	mods := map[string]string{
		"app::a":    "import app::tags; struct Table { a: [u8; if checked_enum<tags::E>(1u8) == Some(tags::E::A) { 1usize } else { 1usize / 0usize }] }",
		"app::tags": "const BASE: u8 = 1; @repr(u8) pub enum E { A = BASE }",
	}
	if got := requiredConstCodesOnTarget(t, mods, "aarch64-apple-darwin"); got != "" {
		t.Errorf("got %q", got)
	}
}
