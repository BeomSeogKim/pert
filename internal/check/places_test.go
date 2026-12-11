package check

import (
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

// I3, I4, I6, O13, O14, O21, O35, Y23: assignment to element and field
// places of locals and through write parameters, and the loan errors such
// a store raises.
func TestProjectedAssignment(t *testing.T) {
	const s = "struct S { a: u8, b: u8 } "
	const g = "fn g(x: write u8) -> u8 { x += 1; return x; } "
	tests := []struct {
		name, src string
		ownership []string
		loans     []string
	}{
		{"element of a var array", "fn f(i: usize) { var a = [0u8; 2]; a[i] = 3; a[0] += 1; }", nil, nil},
		{"field of an element", s + "fn f(i: usize) { var a = [S(a: 0, b: 0), S(a: 1, b: 1)]; a[i].b = 2; a[i].a *= 2; }", nil, nil},
		{"element of a field", "struct G { c: [u16; 2] } fn f(i: usize) { var x = G(c: [0; 2]); x.c[i] = 1; x.c[1] -= 1; }", nil, nil},
		{"nested element", "fn f(i: usize) { var m = [[0u8, 0], [0, 0]]; m[i][1] = 1; m[(i)][0] += 1u8; }", nil, nil},
		{"element of a write array", "fn f(a: write [u32; 2], i: usize) { a[i] = 1; a[0] += 2; }", nil, nil},
		{"element of a write slice", "fn f(a: write Slice<u32>, i: usize) { a[i] = 1; a[0] += 2; }", nil, nil},
		{"field of a write slice element", s + "fn f(a: write Slice<S>, i: usize) { a[i].a = 1; a[i].b += 2; }", nil, nil},
		{"elements of split_write names", "fn f(s: write Slice<u8>) { split_write(write s, 1) as a, b { a[0] = 1; b[0] += 2; } else { s[0] = 3; } }", nil, nil},
		{"I6 shared read of the destination", "fn f(i: usize) { var a = [0u8; 2]; a[i] = a[i] + 1; a[i] = a[1 - i]; }", nil, nil},
		{"distinct field lent in the RHS", s + g + "fn f() { var x = S(a: 0, b: 0); x.a = g(write x.b); }", nil, nil},

		{"element of a let array", "fn f() { let a = [0u8; 2]; a[0] = 1; }", []string{"LOAN.0002"}, nil},
		{"field of a let", s + "fn f() { let x = S(a: 0, b: 0); x.a += 1; }", []string{"LOAN.0002"}, nil},
		{"whole let", "fn f() { let x: u8 = 0; x = 1; }", []string{"LOAN.0002"}, nil},
		{"by-value parameter", "fn f(n: u32) { n = 1; }", []string{"LOAN.0002"}, nil},
		{"read parameter", "fn f(n: read u32) { n = 1; }", []string{"LOAN.0002"}, nil},
		{"field of a read parameter", s + "fn f(x: read S) { x.a = 1; }", []string{"LOAN.0002"}, nil},
		{"element of read Bytes", "fn f(b: read Bytes) { b[0] = 1; }", []string{"LOAN.0002"}, nil},
		{"element of a view", "fn f() { var a = [0u8; 2]; let v = a[..]; v[0] = 1; }", []string{"LOAN.0002"}, nil},
		{"element of a constant", "const K: [u8; 2] = [0; 2]; fn f() { K[0] = 1; }", []string{"LOAN.0002"}, nil},
		{"element of a loop variable", "fn f() { var a = [0u8; 2]; for x in a[..] { x = 1; } }", []string{"LOAN.0002"}, nil},

		{"element store under a live view", "fn f() -> usize { var a = [0u8; 2]; let v = a[..]; a[0] = 1; return len(v); }", nil, []string{"LOAN.0001"}},
		{"element store under a live binding", "enum E { A([u8; 2]), B } fn f(i: usize) -> u8 { var a = [E::B, E::B]; match a[i] { E::A(x) => { a[0] = E::B; return x[0]; }, E::B => { return 0; } } }",
			nil, []string{"LOAN.0010"}}, // O14: indices are assumed to overlap
		// I6: stage 0 reports a mutation of the reserved destination as LOAN.0010.
		{"element lent in its own RHS", g + "fn f() { var a = [0u8; 2]; a[0] = g(write a[1]); }", nil, []string{"LOAN.0010"}},
		{"field lent in its own RHS", s + g + "fn f() { var x = S(a: 0, b: 0); x.a = g(write x.a); }", nil, []string{"LOAN.0010"}},
		{"view stored in an element, origin replaced", "fn f() -> usize { var a = [1u8; 2]; var b = [2u8; 2]; var vs = [a[..], a[..]]; vs[0] = b[..]; b = [3u8; 2]; return len(vs[1]); }",
			nil, []string{"LOAN.0007"}},
		{"element store keeps the other views", "fn f() -> usize { var a = [1u8; 2]; var b = [2u8; 2]; var vs = [a[..], a[..]]; vs[0] = b[..]; a = [3u8; 2]; return len(vs[1]); }",
			nil, []string{"LOAN.0007"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			prog := ownershipProgram(t, map[string]string{"app::a": test.src})
			for i, pass := range []func(*Program) []diag.Occurrence{Ownership, Loans} {
				want := [][]string{test.ownership, test.loans}[i]
				var got []string
				for _, d := range pass(prog) {
					got = append(got, d.Code)
				}
				if !slices.Equal(got, want) {
					t.Errorf("pass %d: got %v, want %v", i, strings.Join(got, " "), want)
				}
			}
		})
	}
}

// T20, Y21, S16, F4, F12: a variant with several payloads is constructed
// with one argument per payload in declared order and matched with one
// binding or _ per payload.
func TestSeveralPayloads(t *testing.T) {
	const e = "enum E { A(u8, u16), B, C(bool, u8, u64) } "
	cases := []struct{ name, src, want string }{
		{"construct and match", e + "fn f(x: E) -> u16 { return match x { E::A(a, b) => convert<u16>(a) + b, E::B => 0, E::C(_, n, _) => convert<u16>(n) }; } fn g() -> u16 { return f(E::C(true, 2, 3)) + f(E::A(1, 2)); }", ""},
		{"payload types by position", e + "fn f(x: E) -> u8 { return match x { E::A(_, b) => b, E::B => 0, E::C(_, n, _) => n }; }", "TYPE.0001"},
		{"too few arguments", e + "fn f() -> E { return E::A(1); }", "TYPE.0007"},
		{"too many arguments", e + "fn f() -> E { return E::A(1, 2, 3); }", "TYPE.0007"},
		{"argument type by position", e + "fn f() -> E { return E::A(1, true); }", "TYPE.0001"},
		{"bare constructor", e + "fn f() -> E { return E::A; }", "TYPE.0007"},
		{"pattern arity", e + "fn f(x: E) { match x { E::A(a) => { _ = a; }, E::B => {}, E::C(_, _, _) => {} } }", "TYPE.0023"},
		{"unused second binding", e + "fn f(x: E) -> u8 { return match x { E::A(a, b) => a, E::B => 0, E::C(_, _, _) => 0 }; }", "TYPE.0025"},
		{"enum payload position", "enum K { X, Y } enum E { A(u8, K) } fn f(x: E) -> u8 { return match x { E::A(a, Y) => a }; }", "TYPE.0025"},
		{"missing variant", e + "fn f(x: E) { match x { E::A(_, _) => {}, E::B => {} } }", "FLOW.0003"},
		{"copy of an enum with several payloads", e + "fn f(x: read E) -> E { return copy(x); }", ""},
		{"Y14 shared arm by name", e + "fn f(x: E) -> u8 { return match x { E::A(n, _) | E::C(_, n, _) => n, E::B => 0 }; }", ""},
		{"Y14 shared arm type disagreement", e + "fn f(x: E) -> u16 { return match x { E::A(n, m) | E::C(_, n, m) => convert<u16>(n) + m, E::B => 0 }; }", "TYPE.0026"},
		{"Y14 shared arm missing name", e + "fn f(x: E) -> u8 { return match x { E::A(n, _) | E::C(_, _, _) => n, E::B => 0 }; }", "TYPE.0026"},
		{"E26 structural equality", e + "fn f(x: E, y: E) -> bool { return x == y; }", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": c.src}); got != c.want {
				t.Fatalf("codes %q, want %q", got, c.want)
			}
		})
	}
}

// O12, O19, O20: a view held in any payload position keeps its origin, and
// a pattern binding takes the origins of its own position.
func TestSeveralPayloadLoans(t *testing.T) {
	const v = "enum V { P(u8, View<Bytes>), Q } "
	tests := []struct {
		name, src string
		loans     []string
	}{
		{"view in the second payload", v + "fn f() -> usize { var a = [1u8; 2]; let e = V::P(0, a[..]); return match e { V::P(_, w) => len(w), V::Q => 0 }; }", nil},
		{"origin replaced under the second payload", v + "fn f() -> usize { var a = [1u8; 2]; let e = V::P(0, a[..]); a = [2u8; 2]; return match e { V::P(_, w) => len(w), V::Q => 0 }; }",
			[]string{"LOAN.0007"}},
		{"returned through the second payload", v + "fn f(b: View<Bytes>) -> V from b { return V::P(1, b); }", nil},
		{"local origin returned in a payload", v + "fn f(b: View<Bytes>) -> V from b { var a = [1u8; 2]; return V::P(1, a[..]); }", []string{"LOAN.0006"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			prog := ownershipProgram(t, map[string]string{"app::a": test.src})
			if ds := Ownership(prog); len(ds) != 0 {
				t.Fatalf("ownership: %v", ds)
			}
			var got []string
			for _, d := range Loans(prog) {
				got = append(got, d.Code)
			}
			if !slices.Equal(got, test.loans) {
				t.Errorf("got %v, want %v", strings.Join(got, " "), test.loans)
			}
		})
	}
}

// P11-P14: calls in a destination's index and in the payloads of a
// variant with several payloads are call rows; the constructor is not.
func TestPlacesAndPayloadFacts(t *testing.T) {
	prog := program(t, map[string]string{"app::a": "enum E { A(u8, u16), B } fn i() -> usize { return 0; } fn n() -> u16 { return 1; } " +
		"fn f() -> E { var a = [0u8; 2]; a[i()] = 1; return E::A(a[0], n()); }"})
	Collect(prog)
	Resolve(prog)
	var calls []string
	for _, c := range Facts(prog, "aarch64-apple-darwin").Calls {
		if c.Owner == "app::a::f" {
			calls = append(calls, c.To)
		}
	}
	if want := []string{"app::a::i", "app::a::n"}; !slices.Equal(calls, want) {
		t.Fatalf("calls %v, want %v", calls, want)
	}
}
