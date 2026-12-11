package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
)

// Struct construction, field stores, compound assignment, field regions
// of call results and parameters holding views: each case passes the
// ownership pass, and the loan pass reports exactly the listed codes.
func TestLoansSoundness(t *testing.T) {
	const w = "fn w(x: write u8) -> u8 { return x; } "
	const h = "struct H { v: View<Bytes> } "
	const mk = "fn mk(y: View<Bytes>) -> H from y { return H(v: y); } "
	const s3 = "struct S { a: [u8; 2], b: u8, c: [u8; 2] } fn g(x: read [u8; 2]) -> View<Bytes> from x { return x[..]; } "
	cases := []struct {
		name, src string
		want      []string
	}{
		// O12, O20, O21, I1: a struct holds the views of its initializers,
		// and initializers are checked in written order.
		{"struct holds an initializer's view",
			w + h + "fn f() { var a = [0u8]; let s = H(v: a[..]); _ = w(write a[0]); _ = len(s.v); }",
			[]string{"LOAN.0001"}},
		{"struct view outlives a moved origin",
			h + "fn eat(b: [u8; 1]) { _ = b; } fn f() { let a = [0u8]; let s = H(v: a[..]); eat(move(a)); _ = len(s.v); }",
			[]string{"LOAN.0007"}},
		{"struct view outlives a block-local origin",
			h + "fn f(y: View<Bytes>) { var s = H(v: y); if true { let b = [1u8]; s = H(v: b[..]); } _ = len(s.v); }",
			[]string{"LOAN.0007"}},
		{"conflict nested in a field initializer",
			"fn ws(x: write u8, y: read u8) -> u8 { _ = y; return x; } struct P { x: u8 } fn f() -> u8 { var x = 0u8; let p = P(x: ws(write x, x)); return p.x; }",
			[]string{"LOAN.0010"}},
		{"field initializer views a temporary", // O37, I5
			h + "fn fa(x: read [u8; 1]) -> View<Bytes> from x { return x[..]; } fn mka() -> [u8; 1] { return [0u8]; } fn f() -> usize { let s = H(v: fa(mka())); return len(s.v); }",
			[]string{"LOAN.0007"}},
		{"later field initializer moves an earlier view's origin",
			"struct H { v: View<Bytes>, b: [u8; 1] } fn f() -> usize { let a = [0u8]; let s = H(v: a[..], b: move(a)); return len(s.v); }",
			[]string{"LOAN.0007"}},
		{"returned struct holds a view of a local", // O19
			h + "fn f(x: read Bytes) -> H from x { let a = [0u8]; return H(v: a[..]); }",
			[]string{"LOAN.0006"}},
		{"returned struct holds a view of its origin",
			h + "fn f(x: View<Bytes>) -> H from x { return H(v: x); }", nil},
		{"struct of scalars", "struct P { x: u8, y: u8 } fn f() -> u8 { let p = P(x: 1, y: 2); return p.x; }", nil},

		// O20, O21: a field store records the stored view in its aggregate
		// and replaces the view held there before.
		{"field store of a block-local view",
			h + mk + "fn f(y: View<Bytes>) -> usize { var s = mk(y); if true { let b = [1u8]; s.v = b[..]; } return len(s.v); }",
			[]string{"LOAN.0007"}},
		{"write under a view stored in a field",
			w + h + mk + "fn f(y: View<Bytes>) -> usize { var a = [0u8]; var s = mk(y); s.v = a[..]; _ = w(write a[0]); return len(s.v); }",
			[]string{"LOAN.0001"}},
		{"field-stored view escapes its origin", // O19
			h + mk + "fn f(y: View<Bytes>) -> H from y { var s = mk(y); let b = [1u8]; s.v = b[..]; return move(s); }",
			[]string{"LOAN.0006"}},
		{"replaced field view no longer holds its origin",
			w + h + mk + "fn f(y: View<Bytes>) -> usize { var a = [0u8]; var s = mk(a[..]); s.v = y; _ = w(write a[0]); return len(s.v); }",
			nil},
		{"store into one field keeps the views of another",
			w + "struct T { v: View<Bytes>, u: View<Bytes> } fn f(y: View<Bytes>) -> usize { var a = [0u8]; var s = T(v: a[..], u: y); s.u = y; _ = w(write a[0]); return len(s.v); }",
			[]string{"LOAN.0001"}},
		{"nested field store replaces the nested view",
			w + h + "struct N { h: H } fn f(y: View<Bytes>) -> usize { var a = [0u8]; var n = N(h: H(v: a[..])); n.h.v = y; _ = w(write a[0]); return len(n.h.v); }",
			nil},

		// I3, I4, I6: the destination of a compound assignment is reserved
		// and its RHS is checked.
		{"compound RHS writes the destination",
			w + "fn f() -> u8 { var x = 0u8; x += w(write x); return x; }", []string{"LOAN.0010"}},
		{"compound RHS holds a nested conflict",
			"fn ws(x: write u8, y: read u8) -> u8 { _ = y; return x; } fn f() -> u8 { var x = 0u8; var y = 0u8; x += ws(write y, y); return x; }",
			[]string{"LOAN.0010"}},
		{"compound RHS moves a live view's origin",
			"fn eat(b: [u8; 1]) -> u8 { _ = b; return 0; } fn f() -> usize { let a = [0u8]; var n = 0u8; let v = a[..]; n += eat(move(a)); return len(v); }",
			[]string{"LOAN.0007"}},
		{"compound RHS writes under a live view",
			w + "fn f() -> usize { var a = [0u8]; var n = 0u8; let v = a[..]; n += w(write a[0]); return len(v) + convert<usize>(n); }",
			[]string{"LOAN.0001"}},
		{"compound RHS writes a write parameter",
			w + "fn f(x: write u8) { x += w(write x); }", []string{"LOAN.0010"}},
		{"compound RHS reads the destination",
			"fn f() -> u8 { var x = 1u8; x += x; return x; }", nil},

		// I3, I6: a field destination is reserved before its RHS.
		{"field destination written by its RHS",
			w + "struct S { a: u8, b: u8 } fn f(s: write S) { s.a = w(write s.a); }", []string{"LOAN.0010"}},
		{"field destination's parent written by its RHS",
			"fn w(x: write S) -> u8 { _ = x; return 0; } struct S { a: u8, b: u8 } fn f(s: write S) { s.a = w(write s); }",
			[]string{"LOAN.0010"}},
		{"var field destination's parent written by its RHS",
			"fn w(x: write S) -> u8 { _ = x; return 0; } struct S { a: u8, b: u8 } fn f() -> u8 { var s = S(a: 0, b: 0); s.a = w(write s); return s.a; }",
			[]string{"LOAN.0010"}},
		{"compound field destination written by its RHS",
			w + "struct S { a: u8 } fn f(s: write S) { s.a += w(write s.a); }", []string{"LOAN.0010"}},
		{"field destination and a sibling written by its RHS",
			w + "struct S { a: u8, b: u8 } fn f(s: write S) { s.a = w(write s.b); }", nil},
		{"field destination read by its RHS",
			"struct S { a: u8, b: u8 } fn f(s: write S) { s.a = s.a + s.b; s.b += s.a; }", nil},

		// O14: a view returned by a call on a field covers that field.
		{"write a sibling of a field a call viewed",
			"fn w1(x: write u8) { _ = x; } " + s3 + "fn f(s: write S) -> usize { let v = g(s.a); w1(write s.b); return len(v); }", nil},
		{"store a sibling of a field a call viewed",
			s3 + "fn f() -> usize { var s = S(a: [0u8, 0u8], b: 0, c: [0u8, 0u8]); let v = g(s.a); s.b = 1; return len(v); }", nil},
		{"store a sibling, then return the field's view",
			s3 + "fn f(s: write S) -> View<Bytes> from s { let v = g(s.a); s.b = 2; return v; }", nil},
		{"store the field a call viewed",
			s3 + "fn f(s: write S) { let v = g(s.a); s.a = [1u8, 2u8]; _ = len(v); }", []string{"LOAN.0001"}},
		{"write the parent of a field a call viewed",
			"fn w1(x: write S) { _ = x; } " + s3 + "fn f(s: write S) -> usize { let v = g(s.a); w1(write s); return len(v); }",
			[]string{"LOAN.0001"}},

		// O4, O8, O21: a by-value parameter's views point into caller
		// storage; moving the parameter does not invalidate them.
		{"return a moved parameter holding a view", h + "fn f(p: H) -> H from p { return move(p); }", nil},
		{"move a parameter holding a view into a local",
			h + "fn f(p: H) -> usize { let s = move(p); return len(s.v); }", nil},
		{"move a parameter holding an optional view",
			"fn f(o: Option<View<Bytes>>) -> usize { let p = move(o); return match p { Some(v) => len(v), None => 0 }; }", nil},
		{"pass a parameter holding a view by value",
			h + "fn g(s: H) -> usize { return len(s.v); } fn f(p: H) -> usize { return g(move(p)); }", nil},
		// S14: iteration holds a shared loan of the traversed storage
		// through loop exit, whichever exit the body takes.
		{"write before break under an iteration loan",
			"fn f() { var a: [u8; 1] = [1]; for b in a { _ = b; a[0] = 2; break; } }",
			[]string{"LOAN.0010"}},
		{"write before return under an iteration loan",
			"fn f() { var a: [u8; 1] = [1]; for b in a { _ = b; a[0] = 2; return; } }",
			[]string{"LOAN.0010"}},
		{"write under the iteration loan of a writable slice", // S14, O13, Q4 (VOTE12)
			"fn f(a: write Bytes) { for b in a { _ = b; a[0] = 0; } }",
			[]string{"LOAN.0008"}},
		{"write after the iteration loan ends",
			"fn f(a: write Bytes) { var c: [u8; 1] = [1]; for b in c { _ = b; break; } c[0] = 2; for b in a { _ = b; } a[0] = 0; }",
			nil},

		// I6: the RHS cannot move the reserved destination.
		{"RHS moves the reserved destination",
			"fn identity(b: Buffer) -> Buffer { return move(b); } fn f(b: Buffer) -> Buffer { var x = move(b); x = identity(move(x)); return move(x); }",
			[]string{"LOAN.0009"}},
		{"RHS moves another binding into the destination",
			"fn identity(b: Buffer) -> Buffer { return move(b); } fn f(b: Buffer, c: Buffer) -> Buffer { var x = move(b); drop(move(x)); x = identity(move(c)); return move(x); }",
			nil},
		// R05-3, I3, I6: the reservation holds on an exit out of the RHS.
		{"RHS returns the reserved destination",
			"fn f(flag: bool, b: Buffer, c: Buffer) -> Buffer { var x = move(b); x = if flag { return move(x) } else { move(c) }; return move(x); }",
			[]string{"LOAN.0009"}},
		{"RHS match arm returns the reserved destination",
			"fn f(flag: bool, b: Buffer, c: Buffer) -> Buffer { var x = move(b); x = match flag { true => return move(x), false => move(c) }; return move(x); }",
			[]string{"LOAN.0009"}},
		{"RHS returns the root of a reserved field",
			"struct S { v: Buffer } fn f(flag: bool, b: Buffer, c: Buffer) -> S { var s = S(v: move(b)); s.v = if flag { return move(s) } else { move(c) }; return move(s); }",
			[]string{"LOAN.0009"}},
		{"compound RHS returns a write of the destination",
			w + "fn f(flag: bool) -> u8 { var x = 0u8; x += if flag { return w(write x) } else { 1 }; return x; }",
			[]string{"LOAN.0010"}},
		{"RHS returns a read of the destination",
			"fn f(flag: bool) -> u8 { var x = 0u8; x = if flag { return x } else { 1 }; return x; }", nil},
		{"RHS breaks before the store",
			"fn f(flag: bool) -> u8 { var x = 0u8; while flag { x = match flag { true => break, false => x + 1 }; } return x; }",
			nil},

		// R05-1, S14, O36: a conditional source lends the array it selects.
		{"iteration over a conditional array place",
			"fn f(flag: bool) { var a = [1u8]; var b = [2u8]; for x in if flag { a } else { b } { _ = x; a[0] = 2; break; } }",
			[]string{"LOAN.0010"}},
		{"iteration over a match selecting an array place",
			"fn f(flag: bool) { var a = [1u8]; for x in match flag { true => a, false => [3u8] } { _ = x; a[0] = 2; return; } }",
			[]string{"LOAN.0010"}},
		{"iteration over conditional array temporaries",
			"fn mk() -> [u8; 1] { return [1u8]; } fn f(flag: bool) { var a = [1u8]; for x in if flag { [4u8] } else { mk() } { _ = x; a[0] = 2; } }",
			nil},

		// R05-4, E25, O1: a fieldless enum compares as a scalar.
		{"fieldless enum compared with a write of its place",
			"enum E { A, B } fn change(x: write E) -> E { x = E::B; return E::B; } fn f() { var x = E::A; _ = x == change(write x); _ = x != change(write x); }",
			nil},
		{"payload enum compared with a write of its place",
			"enum E { A, B(u8) } fn change(x: write E) -> E { x = E::A; return E::A; } fn f() { var x = E::A; _ = x == change(write x); }",
			[]string{"LOAN.0010"}},
		{"view of a moved by-value array parameter",
			"fn eat(b: [u8; 1]) { _ = b; } fn f(a: [u8; 1]) -> usize { let v = a[..]; eat(move(a)); return len(v); }",
			[]string{"LOAN.0007"}},

		// T102, I1, I5: an earlier operand's view stays live on an exit
		// out of a later operand, in every operand sequence.
		{"struct initializer view across a later return",
			w + "struct P { v: View<Bytes>, n: u8 } fn f(flag: bool) -> u8 { var a = [0u8]; let p = P(v: a[..], n: if flag { return w(write a[0usize]) } else { 1u8 }); _ = len(p.v); return p.n; }",
			[]string{"LOAN.0001"}},
		{"array element view across a later break",
			w + "fn f(flag: bool) { var a = [0u8]; let b = [1u8]; for i in 0usize..2usize { _ = i; let vs = [a[..], if flag { if w(write a[0usize]) == 7u8 { break } else { break } } else { b[..] }]; _ = len(vs[0usize]); } }",
			[]string{"LOAN.0001"}},
		// T104, G10, S16: an arm a constant does not select is checked as
		// ordinary code, but nothing in it reaches the code after it.
		{"unselected if arm is checked",
			w + "fn f() { var a = [0u8]; if false { let v = a[..]; _ = w(write a[0usize]); _ = len(v); } }",
			[]string{"LOAN.0001"}},
		{"shadowed match arm is checked",
			w + "fn f() { var a = [0u8]; match 'x' { 'x' => {}, _ => { let v = a[..]; _ = w(write a[0usize]); _ = len(v); } } }",
			[]string{"LOAN.0001"}},
		{"shadowed match arm reaches no later use",
			w + "fn f() { var a = [0u8]; let v = a[..]; match 'x' { 'x' => {}, _ => { _ = w(write a[0usize]); } } _ = len(v); }",
			nil},
		{"array element view with a disjoint later return",
			w + "fn f(flag: bool) -> u8 { var a = [0u8]; var c = 0u8; let b = [1u8]; let vs = [a[..], if flag { return w(write c) } else { b[..] }]; return low_bits<u8>(len(vs[0usize])); }",
			nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prog := ownershipSource(t, c.src)
			if ds := Ownership(prog); len(ds) != 0 {
				t.Fatalf("ownership: %+v", ds)
			}
			var got []string
			for _, d := range Loans(prog) {
				got = append(got, d.Code)
				if (d.Code == "LOAN.0001" || d.Code == "LOAN.0007" || d.Code == "LOAN.0008" || d.Code == "LOAN.0010") &&
					(len(d.Related) != 1 || d.Related[0].Role != "surviving_use" || d.Related[0].Span == (diag.Span{})) {
					t.Errorf("missing surviving use on %+v", d)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("codes %v, want %v", got, c.want)
			}
		})
	}
}

// R09-6, Q4, D2: the code chosen for one conflicting access does not
// depend on map iteration. A split reborrow touched by its parent inside a
// later operand's exit is LOAN.0008, the more specific trigger, on every
// run (R07 p07).
func TestLoanCodeDeterministic(t *testing.T) {
	src := "fn fill1(x: write Bytes) -> u8 { fill(write x, 1u8); return 1u8; }\n" +
		"fn two(x: write Bytes, n: u8) { fill(write x, n); }\n" +
		"fn f(xs: write Bytes, flag: bool) -> u8 { split_write(write xs, 1usize) as left, _ { two(write left, if flag { return fill1(write xs) } else { 1u8 }); } else {} return 0u8; }"
	for i := 0; i < 50; i++ {
		if got := oracleVerdict(observeOracle(t, oracleRow{source: src})); got != "LOAN.0008" {
			t.Fatalf("run %d: got %s, want LOAN.0008", i, got)
		}
	}
}
