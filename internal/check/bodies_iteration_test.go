package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
)

// S14, T14, K7, K8, B7: range and view iteration and the text rows through
// Bodies, Ownership and Loans.
const iterationRows = `
fn ranges(lo: i32, hi: i32, n: usize) -> i32 {
	var total: i32 = 0;
	for i in lo..hi {
		if i == 3 { continue; }
		if i == 7 { break; }
		total += i;
	}
	for j in 0..n { _ = j; }
	for k in 2u8..1 { _ = k; }
	return total;
}
fn views(src: View<Bytes>) -> u32 {
	let a: [u16; 3] = [1, 2, 3];
	var total: u32 = 0;
	for x in a[..] { total += convert<u32>(x); }
	for b in src { total += convert<u32>(b); }
	match checked_slice(a, 1, 3) {
		Some(v) => { for y in v { total += convert<u32>(y); } },
		None => {}
	}
	return total;
}
const table: [u8; 2] = [4, 5];
fn bare(a: [u16; 3], s: read Slice<u32>, b: read [u8; 2]) -> u32 {
	var total: u32 = 0;
	for x in a { total += convert<u32>(x); }
	for y in s { total += y; }
	for z in b { total += convert<u32>(z); }
	for w in table { total += convert<u32>(w); }
	for t in [7u8, 8] { total += convert<u32>(t); }
	for _ in (a) { total += 1; }
	return total;
}
fn text(src: read Bytes) -> bool {
	let t = "h\u{e9}llo";
	let n: usize = len(t);
	let same = equal_text(t, "h\u{e9}llo");
	let head = match checked_slice(t, 0, 1) { Some(h) => equal_text(h, "h"), None => false };
	return match validate_utf8(src) { Some(v) => equal_text(v, t) && n == 6 && same && head, None => false };
}
fn validated(src: read Bytes) -> Option<View<Text> from src> {
	return validate_utf8(src);
}
`

func TestIterationRowsCheck(t *testing.T) {
	prog := ownershipProgram(t, map[string]string{"app::a": iterationRows})
	for _, pass := range []func(*Program) []diag.Occurrence{Ownership, Loans} {
		if ds := pass(prog); len(ds) != 0 {
			t.Errorf("valid iteration and text: %+v", ds)
		}
	}
}

func TestIterationDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"range bound type", "fn f(x: bool) { for i in x..x { _ = i; } }", "TYPE.0022"},
		{"range end type", "fn f(x: bool) { for i in 0u8..x { _ = i; } }", "TYPE.0022"},
		{"range bounds differ", "fn f(a: u8, b: u16) { for i in a..b { _ = i; } }", "TYPE.0022"},
		{"range view bound", "fn f(s: read Bytes) { for i in s..s { _ = i; } }", "TYPE.0022"},
		{"range literal bounds", "fn f() { for i in 0..3 { _ = i; } }", "TYPE.0002"},
		{"range variable type", "fn f(n: usize) -> u8 { for i in 0..n { return i; } return 0; }", "TYPE.0001"},
		{"range missing return", "fn f() -> u8 { for i in 0u8..3 { return i; } }", "FLOW.0001"},
		{"text iteration", "fn f() { for c in \"ab\" { _ = c; } }", "TYPE.0022"},
		{"text view iteration", "fn f(t: View<Text>) { for c in t { _ = c; } }", "TYPE.0022"},
		{"bare array element type", "fn f(a: [u8; 2]) -> u16 { for x in a { return x; } return 0; }", "TYPE.0001"},
		{"bare slice element type", "fn f(s: read Slice<u32>) -> u8 { for x in s { return x; } return 0; }", "TYPE.0001"},
		{"projected array element type", "struct P { a: [u8; 2] } fn f(p: P) -> u16 { for x in p.a { return x; } return 0; }", "TYPE.0001"},
		{"element of an array element type", "fn f(m: [[u8; 2]; 2]) -> u16 { for x in m[0] { return x; } return 0; }", "TYPE.0001"},
		{"projected constant array", "struct P { a: [u8; 2] } const K: P = P(a: [1, 2]); fn f() { for x in K.a { _ = x; } }", ""},
		{"call result projection that does not copy", "struct P { a: [Buffer; 1] } fn g(b: Buffer) -> P { return P(a: [move(b)]); } fn f(b: Buffer) { for x in g(move(b)).a { _ = x; } }", "TOOL.0015"},
		{"call result projection that copies", "struct P { a: [u8; 1] } fn g() -> P { return P(a: [1]); } fn f() { for x in g().a { _ = x; } }", ""},
		// T129: a direct temporary is an owner of the for statement.
		{"temporary that does not copy", "fn g(b: Buffer) -> [Buffer; 1] { return [move(b)]; } fn f(b: Buffer) { for x in g(move(b)) { _ = x; } }", ""},
		{"validate_utf8 source", "fn f(t: read Text) { _ = validate_utf8(t); }", "TYPE.0001"},
		{"validate_utf8 result", "fn f(s: read Bytes) -> Option<View<Bytes> from s> { return validate_utf8(s); }", "TYPE.0001"},
		{"equal_text operand", "fn f(s: read Bytes) -> bool { return equal_text(s, \"a\"); }", "TYPE.0001"},
		{"equal_text arity", "fn f() -> bool { return equal_text(\"a\"); }", "TYPE.0007"},
		{"text index", "fn f(n: usize) { let t = \"abc\"; _ = t[n]; }", "TYPE.0010"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// S14, O6, O13, K7: a range loop body is checked by Ownership and Loans
// like any loop body, and a validated text view keeps its bytes borrowed.
func TestIterationOwnershipAndLoans(t *testing.T) {
	tests := []struct {
		name, src string
		ownership []string
		loans     []string
	}{
		{"write under a bare array loop", "fn w(x: write u8) { x = 1; } fn f() { var a: [u8; 2] = [0; 2]; for x in a { _ = x; w(write a[0]); } }",
			nil, []string{"LOAN.0001"}},
		{"move of a bare array in its loop", "fn f(a: [u8; 1]) { for x in a { _ = x; _ = move(a); } }",
			[]string{"OWN.0003"}, []string{"LOAN.0007"}},
		{"write after a bare array loop", "fn w(x: write u8) { x = 1; } fn f() { var a: [u8; 2] = [0; 2]; for x in a { _ = x; } w(write a[0]); }",
			nil, nil},
		{"move in a range loop", "fn f(x: [u8; 1], n: usize) { for i in 0..n { _ = i; _ = move(x); } }",
			[]string{"OWN.0003"}, nil},
		{"write under a view in a range loop", "fn f(n: usize) -> u8 { var a: [u8; 2] = [0; 2]; let v = a[..]; for i in 0..n { _ = i; fill(write a[..], 1); } return v[0]; }",
			nil, []string{"LOAN.0001"}},
		{"write under validated text", "fn f() -> usize { var a: [u8; 2] = [0; 2]; let t = validate_utf8(a[..]); fill(write a[..], 1); return match t { Some(v) => len(v), None => 0 }; }",
			nil, []string{"LOAN.0001"}},
		{"validated local escapes", "fn f() -> Option<View<Text> from static> { let a: [u8; 1] = [0x61]; return validate_utf8(a[..]); }",
			nil, []string{"LOAN.0006"}},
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
					t.Errorf("pass %d: got %v, want %v", i, got, want)
				}
			}
		})
	}
}
