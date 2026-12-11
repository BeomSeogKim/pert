package check

import "testing"

// Q37, T4, T31, E20, E25, E26: each required constant context uses the
// right operand's span for a mismatch on an operator admitted by the left.
// T34, D6: typing still checks unselected operands and an ill-typed
// operation does not emit an evaluation diagnostic.
func TestRequiredConstantOperatorDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"initializer shift", "const N: u8 = 1u8 << 8u16;", "TYPE.0001@8u16"},
		{"initializer contextual shift", "const N: u8 = 1u8 << 3;", ""},
		{"initializer shift trap", "const N: u8 = 1u8 << 8u8;", "CONST.0003@1u8 << 8u8"},
		{"initializer array element type", "const A: [u8; 1] = [0u8]; const B: [u16; 1] = [0u16]; const C: bool = A == B;", "TYPE.0001@B"},
		{"repeat length", "fn f() { _ = [0u8; 1usize + 1u8]; }", "TYPE.0001@1u8"},
		{"declaration length", "struct S { a: [u8; if false || 1u8 < true { 1usize } else { 2usize }] }", "TYPE.0001@true"},
		{"discriminant shift", "@repr(u8) enum E { A = 1u8 << 8u16 }", "TYPE.0001@8u16"},
		{"discriminant float shift", "@repr(u8) enum E { A = if (1.0f64 << 2u8) == 0.0f64 { 1u8 } else { 2u8 } }", "TYPE.0004@1.0f64 << 2u8"},
		{"discriminant array length", "const A: [u8; 1] = [0u8]; const B: [u8; 2] = [0u8, 0u8]; @repr(u8) enum E { X = if A == B { 1u8 } else { 2u8 } }", "TYPE.0001@B"},
		{"discriminant skipped operator", "@repr(u8) enum E { A = if true { 0u8 } else { 1u8 >> 2u16 } }", "TYPE.0001@2u16"},
		{"discriminant forward function call", "@repr(u8) enum E { A = g() + 1u8 } fn g() -> u8 { return 1u8; }", "CONST.0002@g()"},
		{"discriminant skipped forward function call", "@repr(u8) enum E { A = if true { 0u8 } else { g() + 1u8 } } fn g() -> u8 { return 1u8; }", "CONST.0002@g()"},
		{"discriminant forward constant", "@repr(u8) enum E { A = BASE + 1u8 } const BASE: u8 = 0u8;", ""},
		{"discriminant forward structure", "@repr(u8) enum E { A = if S(x: 0u8) == S(x: 1u8) { 1u8 } else { 2u8 } } struct S { x: u8 }", ""},
		{"discriminant dependent operator", "const N: u8 = 1u8 << 8u16; @repr(u8) enum E { A = N }", "TYPE.0001@8u16"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
