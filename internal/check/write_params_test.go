package check

import (
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

// O8-O10, O18, O35: the call-site forms of a user function's write
// parameter and stores through it.
func TestWriteParamBodies(t *testing.T) {
	const fill = "fn fill_from(dst: write Bytes) { fill(write dst, 1); } "
	cases := []struct{ name, src, want string }{
		{"whole array place to write Bytes", fill + "fn f() { var a: [u8; 4] = [0; 4]; fill_from(write a[..]); }", ""},
		{"parenthesized whole array place", fill + "fn f() { var a: [u8; 4] = [0; 4]; fill_from(write (a)[..]); }", ""},
		{"array without a[..] to write Bytes", fill + "fn f() { var a: [u8; 4] = [0; 4]; fill_from(write a); }", "TYPE.0009"},
		{"write Bytes lent on", fill + "fn g(dst: write Bytes) { fill_from(write dst); }", ""},
		{"element of write Bytes", "fn w(x: write u8) { x = 1; } fn g(dst: write Bytes) { w(write dst[0]); }", ""},
		{"wrong element type", "fn fill_from(dst: write Slice<u16>) { _ = dst; } fn f() { var a: [u8; 4] = [0; 4]; fill_from(write a[..]); }", "TYPE.0001"},
		{"store through a write scalar", "fn bump(n: write u32) { n += 1; n = n * 2; }", ""},
		{"store through a write struct field", "struct S { a: u8, b: u16 } fn set(s: write S) { s.b = 7; s.a += 1; }", ""},
		{"replace a write array", "fn reset(a: write [u8; 2]) { a = [0; 2]; }", ""},
		{"store through a read parameter", "fn bump(n: read u32) { n = 1; }", "TOOL.0015"},
		{"store through a by-value parameter", "fn bump(n: u32) { n = 1; }", "TOOL.0015"},
		{"store of the wrong type", "fn bump(n: write u32) { n = true; }", "TYPE.0001"},
		{"write view parameter", "fn keep(v: write View<Text>, t: View<Text>) { v = t; }", "TOOL.0015"},
		{"write slice of views", "fn keep(v: write Slice<View<Text>>, t: View<Text>) { fill(write v, t); }", "TOOL.0015"},
		{"write struct holding a view", "struct H { v: View<Bytes> } fn keep(h: write H) { _ = h; }", "TOOL.0015"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": c.src}); got != c.want {
				t.Fatalf("codes %q, want %q", got, c.want)
			}
		})
	}
}

func TestWriteParamOwnershipAndLoans(t *testing.T) {
	const fill = "fn fill_from(dst: write Bytes) { fill(write dst, 1); } "
	const both = "fn both(dst: write Bytes, src: read Bytes) { _ = dst; _ = src; } "
	tests := []struct {
		name, src string
		ownership []string
		loans     []string
	}{
		{"let array to write Bytes", fill + "fn f() { let a: [u8; 4] = [0; 4]; fill_from(write a[..]); }",
			[]string{"LOAN.0002"}, nil},
		{"read Bytes lent as write", fill + "fn f(s: read Bytes) { fill_from(write s); }", []string{"LOAN.0002"}, nil},
		{"missing write marker", fill + "fn f() { var a: [u8; 4] = [0; 4]; fill_from(a[..]); }", []string{"LOAN.0003"}, nil},
		{"write and read of one array", both + "fn f() { var a: [u8; 4] = [0; 4]; both(write a[..], a[..]); }",
			nil, []string{"LOAN.0010"}},
		{"write under a live view", fill + "fn f() -> usize { var a: [u8; 4] = [0; 4]; let v = a[..]; fill_from(write a[..]); return len(v); }",
			nil, []string{"LOAN.0001"}},
		{"field and sibling field", "struct S { a: u8, b: u8 } fn ws(x: write u8, y: read u8) { _ = x; _ = y; } fn f() { var s = S(a: 0, b: 1); ws(write s.a, s.b); }",
			nil, nil},
		{"field and its parent", "struct S { a: u8, b: u8 } fn ws(x: write u8, y: read S) { _ = x; _ = y; } fn f() { var s = S(a: 0, b: 1); ws(write s.a, s); }",
			nil, []string{"LOAN.0010"}},
		{"field and the same field", "struct S { a: u8, b: u8 } fn ws(x: write u8, y: read u8) { _ = x; _ = y; } fn f() { var s = S(a: 0, b: 1); ws(write s.a, s.a); }",
			nil, []string{"LOAN.0010"}},
		{"parent and its field", "struct S { a: u8, b: u8 } fn ws(x: write S, y: read u8) { _ = x; _ = y; } fn f() { var s = S(a: 0, b: 1); ws(write s, s.a); }",
			nil, []string{"LOAN.0010"}},
		{"nested distinct fields", "struct C { n: u8, m: u8 } struct P { l: C, r: C } fn ws(x: write u8, y: read C) { _ = x; _ = y; } fn f() { var p = P(l: C(n: 0, m: 0), r: C(n: 0, m: 0)); ws(write p.l.n, p.r); }",
			nil, nil},
		{"nested field and its parent", "struct C { n: u8, m: u8 } struct P { l: C, r: C } fn ws(x: write u8, y: read C) { _ = x; _ = y; } fn f() { var p = P(l: C(n: 0, m: 0), r: C(n: 0, m: 0)); ws(write p.l.n, p.l); }",
			nil, []string{"LOAN.0010"}},
		{"two write fields of a write parameter", "struct S { a: u8, b: u8 } fn ww(x: write u8, y: write u8) { _ = x; _ = y; } fn f(s: write S) { ww(write s.a, write s.b); ww(write s.a, write s.a); }",
			nil, []string{"LOAN.0010"}},
		{"store into a field under a live binding", "enum E { A([u8; 2]), B } struct S { e: E, n: u8 } fn f(s: write S) -> u8 { match s.e { E::A(x) => { s.e = E::B; return x[0]; }, E::B => { return 0; } } }",
			nil, []string{"LOAN.0010"}},
		{"store into a sibling field under a live binding", "enum E { A([u8; 2]), B } struct S { e: E, n: u8 } fn f(s: write S) -> u8 { match s.e { E::A(x) => { s.n = 1; s.n += 1; return x[0]; }, E::B => { return 0; } } }",
			nil, nil},
		{"replace a write array under a live view", "fn reset(a: write [u8; 2]) -> usize { let v = a[..]; a = [0; 2]; return len(v); }",
			nil, []string{"LOAN.0007"}},
		{"replace a write array after the view", "fn reset(a: write [u8; 2]) -> usize { let n = len(a[..]); a = [0; 2]; return n; }",
			nil, nil},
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
