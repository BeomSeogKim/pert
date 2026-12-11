package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
)

// Chapter 09: every scalar row and the sequence rows without allocation,
// with their parameter modes (K1, O8-O10), through Bodies, Ownership and
// Loans.
const intrinsicRows = `
@repr(u8)
enum Color { Red = 1, Blue = 200 }
enum Plain { A, B }
fn conversions(x: i32, w: u64) -> bool {
	let a: Option<u8> = checked_int<u8>(x);
	let b: u16 = low_bits<u16>(w);
	let c: i8 = low_bits<i8>(x);
	let d: Option<Color> = checked_enum<Color>(x);
	let e: Option<usize> = checked_int<usize>(convert<i64>(x));
	_ = a; _ = d; _ = e;
	return b == 0 && c == 0;
}
fn arithmetic(x: u8, y: i16, n: usize) -> u8 {
	let a: u8 = wrapping_add(x, 1) + wrapping_sub(x, 2) + wrapping_mul(x, 3);
	let b = saturating_add(x, 250u8) + saturating_sub(1, x) + saturating_mul(x, x);
	let c: Option<u8> = checked_sub(x, 1);
	let d = checked_mul(x, 2u8);
	let e: Option<i16> = checked_div(y, -1);
	let f = checked_rem(y, 0i16);
	let g: i16 = wrapping_neg(y) + saturating_neg(y);
	let h: Option<i16> = checked_neg(y);
	_ = c; _ = d; _ = e; _ = f; _ = g; _ = h;
	let r: u8 = rotate_left(x, n) + rotate_right(x, 9);
	let s: u32 = swap_bytes(0x01020304u32);
	let k: usize = count_ones(x) + leading_zeros(y) + trailing_zeros(s);
	_ = k;
	return a + b + r;
}
fn sequences(src: read Bytes, other: read Slice<u8>) -> u32 {
	var buf: [u8; 8] = [0; 8];
	fill(write buf[..], 7);
	match store_le<u32>(write buf[..], 0, 0x01020304) {
		Ok(_) => {},
		Err(_) => { return 0; }
	}
	match store_be<u16>(write (buf[..]), 6, 0x0506) {
		Ok(_) => {},
		Err(_) => { return 0; }
	}
	if !equal_elements(src, other) || !equal_elements(buf[..], src) {
		return 1;
	}
	let v = copy(buf[..]);
	let n: u32 = copy(5);
	_ = len(v);
	return match load_le<u32>(buf[..], 0) {
		Ok(x) => x + n,
		Err(_) => unreachable()
	};
}
fn diverges(x: bool) -> u8 {
	if x { return 1; }
	unreachable();
}
fn writes_through(dst: write Bytes, xs: write Slice<Plain>) {
	fill(write dst, 0);
	fill(write xs, Plain::B);
	match store_be<u64>(write dst, 0, 1) {
		Ok(_) => {},
		Err(_) => {}
	}
}
`

func TestIntrinsicRowsCheck(t *testing.T) {
	prog := ownershipProgram(t, map[string]string{"app::a": intrinsicRows})
	for _, pass := range []func(*Program) []diag.Occurrence{Ownership, Loans} {
		if ds := pass(prog); len(ds) != 0 {
			t.Errorf("valid intrinsic calls: %+v", ds)
		}
	}
}

func TestIntrinsicRowsDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"checked_int destination", "fn f(x: u8) { _ = checked_int<bool>(x); }", "TYPE.0005"},
		{"checked_int source", "fn f(x: bool) { _ = checked_int<u8>(x); }", "TYPE.0005"},
		{"low_bits same width", "fn f(x: u16) -> i16 { return low_bits<i16>(x); }", "TYPE.0005"},
		{"low_bits wider", "fn f(x: u8) -> u16 { return low_bits<u16>(x); }", "TYPE.0005"},
		{"low_bits target width", "fn f(x: usize) -> u64 { return low_bits<u64>(x); }", "TYPE.0005"},
		{"checked_enum without repr", "enum E { A } fn f(x: u8) { _ = checked_enum<E>(x); }", "TYPE.0005"},
		{"checked_enum source", "@repr(u8) enum E { A = 0 } fn f(x: bool) { _ = checked_enum<E>(x); }", "TYPE.0005"},
		{"checked_enum integer", "fn f(x: u8) { _ = checked_enum<u8>(x); }", "TYPE.0005"},
		{"load_le word", "fn f(s: read Bytes) { _ = load_le<isize>(s, 0); }", "TYPE.0006"},
		{"store_le word", "fn f(s: write Bytes) { _ = store_le<bool>(write s, 0, true); }", "TYPE.0006"},
		{"store_be count", "fn f(s: write Bytes) { _ = store_be<u8>(write s, 0); }", "TYPE.0007"},
		{"store_be type arguments", "fn f(s: write Bytes) { _ = store_be(write s, 0, 1u8); }", "TYPE.0006"},
		{"wrapping operands", "fn f() -> bool { return wrapping_add(true, false); }", "TYPE.0027"},
		{"saturating operand types", "fn f(x: u8, y: u16) { _ = saturating_mul(x, y); }", "TYPE.0001"},
		{"checked_div operands", "fn f(x: bool) { _ = checked_div(x, x); }", "TYPE.0027"},
		{"unsigned neg", "fn f(x: u8) { _ = wrapping_neg(x); }", "TYPE.0027"},
		{"checked_neg operand", "fn f(x: bool) { _ = checked_neg(x); }", "TYPE.0027"},
		{"rotate count", "fn f(x: u8, n: u8) { _ = rotate_left(x, n); }", "TYPE.0001"},
		{"rotate operand", "fn f(x: bool) { _ = rotate_right(x, 1); }", "TYPE.0027"},
		{"swap_bytes operand", "fn f(x: bool) { _ = swap_bytes(x); }", "TYPE.0027"},
		{"count operand", "fn f(x: bool) { _ = count_ones(x); }", "TYPE.0027"},
		{"count result", "fn f(x: u8) -> u8 { return leading_zeros(x); }", "TYPE.0001"},
		{"intrinsic arity", "fn f(x: u8) { _ = trailing_zeros(x, x); }", "TYPE.0007"},
		{"equal_elements array", "fn f(a: [u8; 2], s: read Bytes) -> bool { return equal_elements(a, s); }", "TYPE.0009"},
		{"equal_elements element", "fn f(a: read Bytes, b: read Slice<u16>) -> bool { return equal_elements(a, b); }", "TYPE.0001"},
		{"equal_elements equality", "fn f(a: read Slice<View<Bytes>>) -> bool { return equal_elements(a, a); }", "TYPE.0027"},
		{"equal_elements text", "fn f() -> bool { return equal_elements(\"a\", \"a\"); }", "TYPE.0027"},
		{"fill array", "fn f() { var a: [u8; 2] = [0; 2]; fill(write a, 1); }", "TYPE.0009"},
		{"fill value", "fn f(s: write Bytes) { fill(write s, true); }", "TYPE.0001"},
		{"fill element", "fn f(s: write Slice<Option<u8>>) { fill(write s, None); }", "TYPE.0027"},
		{"fill view value", "fn f() { var a: [u8; 2] = [0; 2]; var v = a[..]; fill(write v, 0); }", "TYPE.0027"},
		{"copy result", "fn f(r: Result<u8, bool>) { match copy(r) { Ok(_) => {}, Err(_) => {} } }", "OWN.0006"}, // O2, Q2 (T162)
		{"unreachable arguments", "fn f() { unreachable(1); }", "TYPE.0007"},
		{"to_float destination", "fn f(x: u8) { _ = to_float<u16>(x); }", "TYPE.0005"},
		{"to_float source", "fn f(x: bool) { _ = to_float<f32>(x); }", "TYPE.0005"},
		{"trunc_int destination", "fn f(x: f64) { _ = trunc_int<f32>(x); }", "TYPE.0005"},
		{"trunc_int source", "fn f(x: u32) { _ = trunc_int<u8>(x); }", "TYPE.0005"},
		{"trunc_int result", "fn f(x: f64) -> u8 { return trunc_int<u8>(x); }", "TYPE.0001"},
		{"to_float literal", "fn f() { _ = to_float<f64>(3); }", "TYPE.0002"},
		{"to_float arity", "fn f(x: u8) { _ = to_float<f64>(x, x); }", "TYPE.0007"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// O8, O10, O35 and O3 for the write and read rows.
func TestIntrinsicRowsOwnershipAndLoans(t *testing.T) {
	tests := []struct {
		name, src string
		ownership []string
		loans     []string
	}{
		{"store into let array", "fn f() { let a: [u8; 4] = [0; 4]; match store_le<u8>(write a[..], 0, 1) { Ok(_) => {}, Err(_) => {} } }",
			[]string{"LOAN.0002"}, nil},
		{"store without write marker", "fn f() { var a: [u8; 4] = [0; 4]; match store_be<u8>(a[..], 0, 1) { Ok(_) => {}, Err(_) => {} } }",
			[]string{"LOAN.0003"}, nil},
		{"load with write marker", "fn f() { var a: [u8; 4] = [0; 4]; match load_le<u8>(write a[..], 0) { Ok(_) => {}, Err(_) => {} } }",
			[]string{"LOAN.0003"}, nil},
		{"fill through read parameter", "fn f(s: read Bytes) { fill(write s, 0); }", []string{"LOAN.0002"}, nil},
		{"fill under a copied view", "fn f() -> usize { var a: [u8; 2] = [0; 2]; let v = copy(a[..]); fill(write a[..], 1); return len(v); }",
			nil, []string{"LOAN.0001"}},
		{"fill after copying the array", "fn f() -> u8 { var a: [u8; 2] = [0; 2]; let b = copy(a); fill(write a[..], 1); return b[0]; }",
			nil, nil},
		{"assign after copying a scalar", "fn f() -> u8 { var x: u8 = 1; let y = copy(x); x = 2; _ = x; return y; }",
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
					t.Errorf("pass %d: got %v, want %v", i, got, want)
				}
			}
		})
	}
}

// B8, C1-C3: the free rows keep a noalloc caller verified; unreachable
// keeps its proof cost, whose trap reporting has no summary yet.
func TestIntrinsicRowsNoalloc(t *testing.T) {
	src := `
@repr(u8)
enum Color { Red = 1 }
@noalloc
fn free(x: i32, s: read Bytes, d: write Bytes, n: usize) -> bool {
	_ = checked_int<u8>(x); _ = low_bits<i8>(x); _ = checked_enum<Color>(x);
	_ = wrapping_add(x, x); _ = wrapping_sub(x, x); _ = wrapping_mul(x, x); _ = wrapping_neg(x);
	_ = saturating_add(x, x); _ = saturating_sub(x, x); _ = saturating_mul(x, x); _ = saturating_neg(x);
	_ = checked_add(x, x); _ = checked_sub(x, x); _ = checked_mul(x, x); _ = checked_neg(x);
	_ = checked_div(x, x); _ = checked_rem(x, x);
	_ = rotate_left(x, n); _ = rotate_right(x, n); _ = swap_bytes(x);
	_ = count_ones(x); _ = leading_zeros(x); _ = trailing_zeros(x);
	fill(write d, 0);
	match store_le<u16>(write d, n, 1) { Ok(_) => {}, Err(_) => {} }
	match store_be<u16>(write d, n, 1) { Ok(_) => {}, Err(_) => {} }
	match load_le<u16>(s, n) { Ok(_) => {}, Err(_) => {} }
	_ = copy(x);
	return equal_elements(s, s);
}
@noalloc
fn trap() { unreachable(); }
`
	if got := bodyCodes(t, map[string]string{"app::a": src}); got != "" {
		t.Fatalf("free rows: %s", got)
	}
	rs, codes := noallocOf(t, map[string]string{"app::a": src})
	if rs["app::a::free"].Status != "verified" || rs["app::a::trap"].Status != "verified" || codes != "" {
		t.Errorf("got %s, %s, %q", rs["app::a::free"].Status, rs["app::a::trap"].Status, codes)
	}
}

// E17-E19, E22, K3: each arithmetic row checks its operand domain.
func TestIntrinsicRowsOperandDomains(t *testing.T) {
	for _, name := range []string{
		"wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "saturating_mul",
		"checked_add", "checked_sub", "checked_mul", "checked_div", "checked_rem",
	} {
		ok := "fn f(x: i16, y: i16) { _ = " + name + "(x, y); }"
		bad := "fn f(x: bool) { _ = " + name + "(x, x); }"
		if got := bodyCodes(t, map[string]string{"app::a": ok}); got != "" {
			t.Errorf("%s on i16: %q", name, got)
		}
		if got := bodyCodes(t, map[string]string{"app::a": bad}); got != "TYPE.0027" {
			t.Errorf("%s on bool: %q", name, got)
		}
	}
	for _, name := range []string{"wrapping_neg", "saturating_neg", "checked_neg"} {
		if got := bodyCodes(t, map[string]string{"app::a": "fn f(x: isize) { _ = " + name + "(x); }"}); got != "" {
			t.Errorf("%s on isize: %q", name, got)
		}
		if got := bodyCodes(t, map[string]string{"app::a": "fn f(x: usize) { _ = " + name + "(x); }"}); got != "TYPE.0027" {
			t.Errorf("%s on usize: %q", name, got)
		}
	}
	for _, name := range []string{"rotate_left", "rotate_right"} {
		if got := bodyCodes(t, map[string]string{"app::a": "fn f(x: usize) -> usize { return " + name + "(x, x); }"}); got != "" {
			t.Errorf("%s on usize: %q", name, got)
		}
	}
	for _, name := range []string{"swap_bytes", "count_ones", "leading_zeros", "trailing_zeros"} {
		if got := bodyCodes(t, map[string]string{"app::a": "fn f(x: isize) { _ = " + name + "(x); }"}); got != "" {
			t.Errorf("%s on isize: %q", name, got)
		}
	}
}

// T124: lowering's checked_enum and equal_elements refusals are guards.
// Every form that would reach them is rejected here, before lowering:
// checked_enum needs a user enum with evaluated @repr discriminants (K5,
// T21, T36) and equal_elements two sequences of one equality element
// type (K8).
func TestLoweringIntrinsicGuardsUnreachable(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"fn f(x: u8) -> Option<AllocError> { return checked_enum<AllocError>(x); }", "TYPE.0005"},
		{"fn f(x: u8) -> Option<target::Os> { return checked_enum<target::Os>(x); }", "TYPE.0005"},
		{"enum E { A, B } fn f(x: u8) -> Option<E> { return checked_enum<E>(x); }", "TYPE.0005"},
		{"@repr(u8) enum E { A = 1u16 } fn f(x: u8) -> Option<E> { return checked_enum<E>(x); }", "TYPE.0001"},
		{"fn f(a: u8, b: u8) -> bool { return equal_elements(a, b); }", "TYPE.0027"},
		{"fn f(a: read [u8; 2], b: read Bytes) -> bool { return equal_elements(a, b); }", "TYPE.0009"},
	} {
		if got := oracleVerdict(observeOracle(t, oracleRow{source: tc.src})); got != tc.want {
			t.Errorf("%q: got %s, want %s", tc.src, got, tc.want)
		}
	}
}
