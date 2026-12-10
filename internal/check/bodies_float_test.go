package check

import "testing"

// T2-T4, T7, Y5, E23-E26, S18: float literals take their type from context,
// the four arithmetic operators, unary minus, comparisons and equality
// apply to f32 and f64, and every other operator is TYPE.0004.
func TestBodiesFloats(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"negation", "fn f(x: f64) -> f64 { return -x; }", ""},
		{"negated literal in parentheses", "fn f() -> f32 { return -(1.5); }", ""},
		{"arithmetic", "fn f(x: f32, y: f32) -> f32 { return x * y + 1.0 - y / 2.0; }", ""},
		{"literal operands from the result", "fn f() -> f64 { return 2.0 * 3.0; }", ""},
		{"literal operand from the right", "fn f(x: f32) -> f32 { return 2.0 * x; }", ""},
		{"compound assignment", "fn f(x: f64) -> f64 { var y = x; y += 1.0; y -= x; y *= 2.0; y /= 4.0; return y; }", ""},
		{"comparison", "fn f(x: f64) -> bool { return x == 0.5 || 0.5 < x || x != x; }", ""},
		{"suffix", "fn f() -> f64 { let x = 1e3f64; return x; }", ""},
		{"underflow to zero", "fn f() -> f32 { return 1e-50; }", ""},
		{"largest f32", "fn f() -> f32 { return -3.4028234663852886e38; }", ""},
		{"array", "fn f() -> [f32; 2] { return [1.0, 2.5]; }", ""},
		{"struct equality", "struct P { x: f64 }\nfn f(a: P, b: P) -> bool { return a == b; }", ""},
		{"option equality", "fn f(a: Option<f32>) -> bool { return a == Some(1.0f32); }", ""},
		{"constant", "const K: f32 = 1.5; fn f() -> f32 { return K * K; }", ""},
		{"assert_eq", "fn f(x: f64) { assert_eq(x, 0.0); }", ""},
		{"to_float", "fn f(x: u64, y: f64) -> f32 { return to_float<f32>(x) + to_float<f32>(y) + to_float<f32>(1.5f64); }", ""},
		{"to_float context", "fn f(x: i8) -> f64 { return 0.5 * to_float<f64>(x); }", ""},
		{"trunc_int", "fn f(x: f32) -> Option<isize> { return trunc_int<isize>(x); }", ""},
		{"untyped literal", "fn f() -> f64 { let x = 1.0; return x; }", "TYPE.0002"},
		{"f32 out of range", "fn f() -> f32 { return 3.5e38; }", "TYPE.0003"},
		{"negative f32 out of range", "fn f() -> f32 { return -3.5e38; }", "TYPE.0003"},
		{"f64 out of range", "fn f() -> f64 { return 1e309; }", "TYPE.0003"},
		{"suffixed out of range", "fn f() -> f64 { return to_float<f64>(1e39f32); }", "TYPE.0003"},
		{"mixed widths", "fn f(x: f32, y: f64) -> f64 { return y + x; }", "TYPE.0001"},
		{"mixed equality", "fn f(x: f32, y: f64) -> bool { return y == x; }", "TYPE.0001"},
		{"float and integer", "fn f(x: f64, n: i32) -> f64 { return x * n; }", "TYPE.0001"},
		{"remainder", "fn f(x: f64) -> f64 { return x % 2.0; }", "TYPE.0004"},
		{"bitwise", "fn f(x: f32) -> f32 { return x & x; }", "TYPE.0004"},
		{"shift", "fn f(x: f64) -> f64 { return x << 1.0; }", "TYPE.0004"},
		{"complement", "fn f(x: f64) -> f64 { return ~x; }", "TYPE.0004"},
		{"compound remainder", "fn f(x: f64) { var y = x; y %= 2.0; }", "TYPE.0004"},
		{"integer row on floats", "fn f(x: f64) -> f64 { return wrapping_add(x, x); }", "TYPE.0027"},
		{"convert to float", "fn f(x: i32) -> f64 { return convert<f64>(x); }", "TYPE.0005"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
