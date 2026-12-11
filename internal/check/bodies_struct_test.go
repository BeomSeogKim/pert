package check

import "testing"

const subsetStructs = `
struct Point { x: i32, y: i32 }
struct Pair { a: Point, b: [u8; 2], tag: u8 }
struct Empty {}
`

func TestBodiesSubsetExpansion(t *testing.T) {
	src := subsetStructs + `
fn origin() -> Point { return Point(x: 0, y: 0); }
fn empty() -> Empty { return Empty(); }
fn reorder() -> Point { return Point(y: 2, x: 1); }
fn sum(p: read Point) -> i32 { return p.x + p.y; }
fn nested() -> u8 {
	var q = Pair(a: Point(x: 1, y: -2), b: [3, 4], tag: 5);
	q.a.x = 7;
	q.a.y -= 1;
	q.tag <<= 1;
	return q.tag + q.b[1] + convert<u8>(q.b[0]);
}
fn arithmetic(a: i32, b: i32, s: u32) -> i32 {
	var n = a / b + a % b;
	n += -a;
	n -= ~b;
	n *= 2;
	n /= b;
	n %= 7;
	n &= 0x7f;
	n |= 1;
	n ^= 2;
	n <<= 3;
	n >>= 1;
	let k: u32 = s << 2 >> 1 & 0xff | 1 ^ 3;
	_ = k;
	return -n;
}
fn loops(limit: u32) -> u32 {
	var i: u32 = 0;
	var total: u32 = 0;
	while i < limit {
		i += 1;
		if i % 2 == 0 { continue; }
		if total > 100 { break; }
		total += i;
	}
	while true {
		if total == 0 { break; }
		total -= 1;
	}
	return total;
}
`
	if got := bodyCodes(t, map[string]string{"app::a": src}); got != "" {
		t.Errorf("subset expansion: %s", got)
	}
}

func TestBodiesSubsetDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"missing field", "fn f() -> Point { return Point(x: 1); }", "TYPE.0013"},
		{"missing every field", "fn f() -> Point { return Point(); }", "TYPE.0013 TYPE.0013"},
		{"repeated field", "fn f() -> Point { return Point(x: 1, y: 2, x: 3); }", "TYPE.0014"},
		{"unknown field", "fn f() -> Point { return Point(x: 1, y: 2, z: 3); }", "TYPE.0015"},
		{"positional struct construction", "fn f() -> Point { return Point(1, 2); }", "TYPE.0015"},
		{"named fields on a function", "fn g(x: i32) -> i32 { return x; }\nfn f() -> i32 { return g(x: 1); }", "TYPE.0015"},
		{"named fields on a variant", "fn f() -> Option<i32> { return Some(x: 1); }", "TYPE.0015"},
		{"field initializer type", "fn f() -> Point { return Point(x: 1, y: true); }", "TYPE.0001"},
		{"unknown field selection", "fn f(p: read Point) -> i32 { return p.z; }", "NAME.0001"},
		{"selection on a scalar", "fn f(p: i32) -> i32 { return p.x; }", "NAME.0001"},
		{"compound assignment on bool", "fn f() { var b = true; b += false; }", "TYPE.0004"},
		{"compound operand type", "fn f(x: u8) { var n: u32 = 1; n += x; }", "TYPE.0001"},
		{"shift operand types", "fn f(x: u32, c: u8) -> u32 { return x << c; }", "TYPE.0001"},
		{"negated unsigned", "fn f(x: u32) -> u32 { return -x; }", "TYPE.0004"},
		{"array field borrow", "fn f(p: read Pair) -> usize { return len(p.b[..]); }", ""},
		{"nested array field borrow", "struct Grid { rows: [[u8; 2]; 2] }\nfn f(g: read Grid) -> usize { return len(g.rows[0][..]); }", ""},
		{"returned array field borrow", "fn f(p: read Pair) -> View<Bytes> from p { return p.b[..]; }", ""},
		{"array field borrow of a temporary", "fn g() -> Pair { return Pair(a: Point(x: 1, y: 2), b: [1, 2], tag: 0); }\nfn f() -> usize { return len(g().b[..]); }", "TYPE.0009"},
		{"complemented bool", "fn f(x: bool) -> bool { return ~x; }", "TYPE.0004"},
		{"bitwise bool", "fn f(x: bool) -> bool { return x & x; }", "TYPE.0004"},
		{"break outside a loop", "fn f() { break; }", "FLOW.0002"},
		{"continue outside a loop", "fn f() { continue; }", "FLOW.0002"},
		{"while condition", "fn f() { while 1u8 {} }", "TYPE.0001"},
		// S11, S15, G31 (T128): a loop established true without a break
		// never completes normally; an unknown condition does.
		{"while true never completes normally", "fn f() -> u8 { while true { return 1; } }", ""},
		{"while completes normally", "fn f(c: bool) -> u8 { while c { return 1; } }", "FLOW.0001"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			got := bodyCodes(t, map[string]string{"app::a": subsetStructs + test.src})
			if got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// S22: a field is accessible from another module only when visible there.
func TestBodiesFieldVisibility(t *testing.T) {
	mods := map[string]string{
		"app::shape": "pub struct Size { pub w: u32, h: u32 }\npub fn size() -> Size { return Size(w: 1, h: 2); }",
		"app::a":     "import app::shape;\nfn f() -> u32 { let s = shape::size(); return s.w + s.h; }",
	}
	if got := bodyCodes(t, mods); got != "NAME.0003" {
		t.Errorf("private field read: got %q", got)
	}
	mods["app::a"] = "import app::shape;\nfn f() -> shape::Size { return shape::Size(w: 1, h: 2); }"
	if got := bodyCodes(t, mods); got != "NAME.0003" {
		t.Errorf("private field construction: got %q", got)
	}
}

// O1, O5: a struct value moves; a copyable field reads out of it, while a
// moving field cannot leave its still-owned aggregate.
func TestOwnershipStructs(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"fresh construction", "fn f() -> Pair { return Pair(a: Point(x: 1, y: 2), b: [0; 2], tag: 3); }", nil},
		{"copy field reads", "fn f(p: Pair) -> u8 { let x = p.a.x; _ = x; return p.tag + p.b[0]; }", nil},
		{"named struct initializer", "fn f(p: Point) { let q = p; _ = q; }", []string{"OWN.0001"}},
		{"named struct argument", "fn g(p: Point) { _ = p; } fn f(p: Point) { g(p); }", []string{"OWN.0001"}},
		{"named struct field initializer", "fn f(p: Point) -> Pair { return Pair(a: p, b: [0; 2], tag: 3); }", []string{"OWN.0001"}},
		{"moving field", "fn f(p: Pair) -> Point { return p.a; }", []string{"OWN.0004"}},
		{"moving nested array field", "fn f(p: Pair) -> [u8; 2] { return p.b; }", []string{"OWN.0004"}},
		{"borrowed struct field", "fn f(p: read Pair) -> Point { return p.a; }", []string{"OWN.0008"}},
		{"field assignment", "fn f(p: Point) -> Pair { var q = Pair(a: Point(x: 0, y: 0), b: [0; 2], tag: 3); q.a.x = p.x; q.tag += 1; return q; }", []string{"OWN.0001"}},
		{"struct in a while loop", "fn g(p: Point) { _ = p; } fn f(p: Point) { while true { g(p); } }", []string{"OWN.0001"}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, subsetStructs+test.src), test.want)
		})
	}
}

// O6, S15: break and continue statements carry the state of their path.
func TestOwnershipWhileFlow(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"loop with scalar state", "fn f(n: u32) -> u32 { var i: u32 = 0; while i < n { i += 1; if i == 3 { continue; } if i == 5 { break; } } return i; }", nil},
		{"compound assignment reads", "fn f() { var i: u32 = 0; while i < 3 { i += 1; } _ = i; }", nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, test.src), test.want)
		})
	}
}

// C1, I4: a compound assignment applies a checked operator, whose trap
// writes a constant record and aborts without allocating.
func TestNoallocCompoundAssignment(t *testing.T) {
	rs, codes := noallocOf(t, map[string]string{"app::a": "fn f(x: u8) -> u8 { var n = x; n += 1; return n; }"})
	got := rs["app::a::f"]
	if got.Status != "verified" || codes != "" || len(got.Witness) != 0 {
		t.Fatalf("status %q, diagnostics %q, witness %+v", got.Status, codes, got.Witness)
	}
}
