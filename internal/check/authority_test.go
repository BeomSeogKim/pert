package check

import (
	"os"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

func authorityCodes(t *testing.T, mods map[string]string) []string {
	t.Helper()
	prog := program(t, mods)
	for _, stage := range []func(*Program) []diag.Occurrence{Collect, Resolve, DeclTypes} {
		for _, d := range stage(prog) {
			if d.Sev == diag.Error {
				t.Fatalf("authority premise: %v", d)
			}
		}
	}
	var codes []string
	for _, d := range Authority(prog) {
		codes = append(codes, d.Code)
	}
	return codes
}

func TestGivenAuthorityMilestone(t *testing.T) {
	mods := map[string]string{}
	for mod, fixture := range map[string]string{
		"app::codec::hot":      "hot.pert",
		"app::os::decoder_abi": "abi.pert",
	} {
		src, err := os.ReadFile("../syntax/testdata/" + fixture)
		if err != nil {
			t.Fatal(err)
		}
		mods[mod] = string(src)
	}
	if got := authorityCodes(t, mods); len(got) != 0 {
		t.Fatalf("milestone diagnostics: %v", got)
	}
}

func TestAuthorityBoundaries(t *testing.T) {
	const foreign = `@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign();`
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"plain signature", `fn f(p: Option<RawPtr<u8>>) {}`, []string{"AUTH.0007"}},
		{"unsafe-call signature", `@unsafe_call("precondition") fn f(p: RawPtr<u8>) {}`, nil}, // A16 permits RawPtr in an @unsafe_call signature
		{"untrusted body", `fn f() { let p: RawPtr<u8> = (); }`, []string{"AUTH.0007"}},
		{"struct field", `struct S { p: RawPtr<u8> }`, []string{"AUTH.0007"}},
		{"layout operand", `fn f() -> usize { return sizeof(RawPtr<u8>); }`, []string{"AUTH.0007"}},
		{"raw read", `@unsafe_call("p") @export("f") fn f(p: RawPtr<u8>) { _ = raw_read_bytes(p, 1); }`, []string{"AUTH.0007"}},
		{"raw data", `fn f(v: View<Bytes>) { _ = (raw_data)(v); }`, []string{"AUTH.0007"}},
		{"raw store", `@unsafe_call("p") @export("f") fn f(p: RawPtr<u8>) { raw_store(p, 1u8); }`, []string{"AUTH.0007"}},
		{"raw prefix on safe function", `fn raw_helper() {} fn f() { raw_helper(); }`, nil},
		{"unsafe call", `@unsafe_call("precondition") fn g() {} fn f() { (g)(); }`, []string{"AUTH.0008"}},
		{"foreign call", foreign + ` fn f() { foreign(); }`, []string{"AUTH.0008"}},
		{"trusted caller", foreign + `
			@unsafe_call("precondition") fn g() {}
			@trusted("establish both preconditions") fn f() { foreign(); g(); }
		`, nil},
		{"trusted raw types", `@trusted("keep pointer valid") fn f(p: RawPtr<u8>) -> RawPtr<u8> {
			let q: RawPtr<u8> = p; return q;
		}`, nil},
		{"trusted callee without caller obligation", `@trusted("checked inside") fn g() {} fn f() { g(); }`, nil},
		{"foreign missing unsafe-call", `@authority(none) extern(C, "foreign") fn foreign();`, []string{"AUTH.0009"}},
		{"foreign missing authority", `@unsafe_call("precondition") extern(C, "foreign") fn foreign();`, []string{"AUTH.0010"}},
		{"foreign missing both", `extern(C, "foreign") fn foreign();`, []string{"AUTH.0009", "AUTH.0010"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorityCodes(t, map[string]string{"app::a": tc.src}); !slices.Equal(got, tc.want) {
				t.Fatalf("diagnostics %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAuthorityCSignatures(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"scalars, nested pointer and omitted result", `
			@unsafe_call("p") @export("f") fn f(a: i8, b: i16, c: i32, d: i64, e: isize, h: u8, i: u16,
				j: u32, k: u64, l: usize, m: f32, n: f64, p: RawPtr<RawPtr<u8>>) {}
		`, nil},
		{"explicit unit result", `@export("f") fn f() -> () {}`, nil},
		{"foreign pointers and C struct", `
			@repr(C) struct S { a: u32 }
			@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign(s: S, p: RawPtr<S>) -> RawPtr<S>;
			@export("f") fn f(s: S) -> S { return s; }
		`, nil},
		{"unit parameter", `@export("f") fn f(x: ()) {}`, []string{"ABI.0001"}},
		{"bool parameter", `@export("f") fn f(x: bool) {}`, []string{"ABI.0001"}},
		{"bool foreign result", `@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign() -> bool;`, []string{"ABI.0001"}},
		{"read parameter", `@export("f") fn f(x: read u8) {}`, []string{"ABI.0001"}},
		{"write foreign parameter", `@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign(x: write u8);`, []string{"ABI.0001"}},
		{"native struct", `struct S { x: u8 } @export("f") fn f(x: S) {}`, []string{"ABI.0001"}},
		{"integer-repr enum", `@repr(u8) enum E { A = 0 } @export("f") fn f(x: E) {}`, []string{"ABI.0001"}},
		{"native result", `@export("f") fn f() -> Option<u8> { return None; }`, []string{"ABI.0001"}},
		{"native function value", `@export("f") fn f(g: fn(u8) -> u8) {}`, []string{"ABI.0001"}},
		{"C callback", `@export("f") fn f(g: extern(C) fn(u8) -> u8) {}`, nil},
		{"C callback taking and returning a C struct", `
			@repr(C) struct S { a: f64, b: [f64; 3] }
			@export("f") fn f(g: extern(C) fn(S, u32) -> S) {}
		`, nil},
		{"C callback with a borrow mode", `@export("f") fn f(g: extern(C) fn(read u8)) {}`, []string{"ABI.0001"}},
		{"C callback with a bool parameter", `fn f(g: extern(C) fn(bool)) {}`, []string{"ABI.0001"}},
		{"C callback with a native result", `fn f(g: extern(C) fn() -> Option<u8>) {}`, []string{"ABI.0001"}},
		{"empty C struct", `@repr(C) struct S {} @export("f") fn f(s: S) {}`, []string{"ABI.0001"}},
		{"C struct of every permitted field", `
			@repr(C) struct Inner { x: u8 }
			@repr(C) struct S { a: i8, b: u16, c: i32, d: u64, e: isize, f: usize, g: f32, h: f64,
				i: extern(C) fn(u8), j: Inner, k: [Inner; 2], l: [[u32; 2]; 3] }
		`, nil},
		{"C struct fields without a C layout", `
			struct Native { x: u8 }
			@repr(C) struct Empty {}
			enum E { A }
			@repr(C) struct S { a: bool, b: char, c: Native, d: Empty, e: [u8; 0], f: E,
				g: fn(u8), h: Option<u8>, i: View<Bytes> from static, j: () }
		`, []string{"TYPE.0011", "TYPE.0011", "TYPE.0011", "TYPE.0011", "TYPE.0011", "TYPE.0011",
			"TYPE.0011", "TYPE.0011", "TYPE.0011", "TYPE.0011"}},
		{"C struct by-value cycle", `@repr(C) struct A { b: B } @repr(C) struct B { a: A }`, []string{"TYPE.0011", "TYPE.0011"}},
		{"native struct may hold anything", `struct S { a: bool, b: () }`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorityCodes(t, map[string]string{"app::a": tc.src}); !slices.Equal(got, tc.want) {
				t.Fatalf("diagnostics %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAuthorityQualifiedCall(t *testing.T) {
	got := authorityCodes(t, map[string]string{
		"app::a": `import app::b; fn f() { b::g(); }`,
		"app::b": `@unsafe_call("precondition") pub fn g() {}`,
	})
	if !slices.Equal(got, []string{"AUTH.0008"}) {
		t.Fatalf("diagnostics %v, want AUTH.0008", got)
	}
}

func TestRawPtrConfinedByA16(t *testing.T) {
	prog := program(t, map[string]string{"app::a": "@export(\"f\")\nfn f(p: RawPtr<u8>) {}\n@unsafe_call(\"p\")\nfn g(p: RawPtr<u8>) {}"})
	Collect(prog)
	Resolve(prog)
	DeclTypes(prog)
	var codes []string
	for _, d := range Authority(prog) {
		codes = append(codes, d.Code)
	}
	if strings.Join(codes, " ") != "AUTH.0007" {
		t.Errorf("an export alone does not permit RawPtr (A16), @unsafe_call does: got %v", codes)
	}
}

// X1, A9, A27: a test returns unit and takes only grants, each kind once.
func TestTestSignatures(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []string
	}{
		{"no parameters", `@test fn t() {}`, nil},
		{"explicit unit", `@test fn t() -> () {}`, nil},
		{"every grant form", `@test fn t(a: Stdout, b: read Stderr, c: write Clock, d: Option<Allocator>) {}`, nil},
		{"trap test with a grant", `@test(trap = assert_failed) fn t(a: read Args) { assert(false); }`, nil},
		{"non-unit result", `@test fn t() -> u8 { return 0; }`, []string{"TEST.0001"}},
		{"never result", `@test fn t() -> never { unreachable(); }`, []string{"TEST.0001"}},
		{"integer parameter", `@test fn t(x: u8) {}`, []string{"AUTH.0004"}},
		{"borrowed optional grant", `@test fn t(x: read Option<Stdout>) {}`, []string{"AUTH.0004"}},
		{"nested optional grant", `@test fn t(x: Option<Option<Stdout>>) {}`, []string{"AUTH.0004"}},
		{"non-grant builtin", `@test fn t(x: Buffer) {}`, []string{"AUTH.0004"}},
		{"repeated kind", `@test fn t(a: read Stdout, b: Option<Stdout>) {}`, []string{"AUTH.0005"}},
		{"ordinary function", `fn f(x: u8) -> u8 { return x; }`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := authorityCodes(t, map[string]string{"app::a": tc.src}); !slices.Equal(got, tc.want) {
				t.Fatalf("diagnostics %v, want %v", got, tc.want)
			}
		})
	}
}
