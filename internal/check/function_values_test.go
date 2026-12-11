package check

import (
	"strings"
	"testing"
)

// T143 (T133 #12), T25, Y10, A12, C4-C7: function values that carry a
// required contract, in Bodies.
func TestFunctionValueContracts(t *testing.T) {
	const unsafeG = `@unsafe_call("the caller keeps the fixture's precondition") fn g(x: u8) -> u8 { return x; } `
	cases := []struct{ name, src, want string }{
		// C4: an indirect call through a @noalloc function type.
		{"noalloc indirect call", `fn f(cb: @noalloc fn()) { cb(); }`, ""},
		{"noalloc indirect call result", `fn f(cb: @noalloc fn(u8) -> u8) -> u8 { return cb(1u8); }`, ""},
		// T24, S26: an indirect call with a never result ends the path.
		{"never indirect call", `fn f(cb: fn() -> never) -> u8 { cb(); }`, ""},
		{"never function value", `fn stop() -> never { unreachable(); } fn f() -> u8 { let cb = stop; cb(); }`, ""},
		{"never noalloc indirect call", `fn f(cb: @noalloc fn() -> never) -> u8 { cb(); }`, ""},
		// A12, T25, Y10: the value of an @unsafe_call function carries the
		// obligation; a call through it needs a trusted body.
		{"obligation value", unsafeG + `fn f() { let cb = g; _ = cb; }`, ""},
		{"obligation call untrusted", unsafeG + `fn f() -> u8 { let cb = g; return cb(1u8); }`, "AUTH.0008"},
		{"obligation call trusted", unsafeG + `@trusted("establishes the precondition") fn f() -> u8 { let cb = g; return cb(1u8); }`, ""},
		{"obligation kept through a binding", unsafeG + `@trusted("establishes the precondition") fn f(flag: bool) -> u8 { let cb = g; let other = cb; if flag { return other(2u8); } return 0u8; }`, ""},
		{"obligation not forgotten", unsafeG + `fn f() { let cb: fn(u8) -> u8 = g; _ = cb; }`, "TYPE.0021"},
		{"obligation not forgotten as an argument", unsafeG + `fn use(cb: fn(u8) -> u8) -> u8 { return cb(1u8); } fn f() -> u8 { return use(g); }`, "TYPE.0021"},
		{"obligation not joined with a safe value", unsafeG + `fn h(x: u8) -> u8 { return x; } fn f(flag: bool) { let cb = if flag { g } else { h }; _ = cb; }`, "TYPE.0021"},
		{"obligation with a C callback", unsafeG + `@trusted("fixture") fn f() { let cb: extern(C) fn(u8) -> u8 = g; _ = cb; }`, "ABI.0002"},
		// A13, A35: a foreign declaration as a Pert value stays a stage-0
		// boundary (spec gap: no Pert function type of a foreign symbol).
		{"foreign declaration value", `@unsafe_call("fixture") @authority(none) extern(C, "ext") fn ext(x: u8) -> u8; fn f() { let cb = ext; _ = cb; }`, UnsupportedCode},
		// X1: a test is compiled only in the test plan; its value is formed
		// in another test, which the plan compiles with it.
		{"test value in a test", `@test fn a() {} @test fn b() { let cb = a; cb(); }`, ""},
		{"test value outside tests", `@test fn a() {} fn f() { let cb = a; _ = cb; }`, UnsupportedCode},
		// C6: conversion to a @noalloc type needs evidence; Bodies admits
		// it and the noalloc analysis decides (TestNoallocFunctionValues).
		{"inferred noalloc value", `fn g() {} fn f() { let cb: @noalloc fn() = g; cb(); }`, ""},
		{"inferred noalloc argument", `fn g(x: u8) -> u8 { return x; } fn use(cb: @noalloc fn(u8) -> u8) -> u8 { return cb(1u8); } fn f() -> u8 { return use(g); }`, ""},
		{"inferred noalloc with other mismatch", `fn g(x: u16) -> u8 { return 1u8; } fn f() { let cb: @noalloc fn(u8) -> u8 = g; _ = cb; }`, "TYPE.0021"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": tc.src}); got != tc.want {
				t.Fatalf("diagnostics %q, want %q", got, tc.want)
			}
		})
	}
}

// C4, C6, C7, C27 (T143): an indirect call through a @noalloc type reaches
// every function formed at a @noalloc type, whose trust it keeps; a
// conversion without verified or trust-dependent evidence is COST.0003.
func TestNoallocFunctionValues(t *testing.T) {
	const alloc = `fn grab(a: read Allocator) { match alloc_bytes(a, 10usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} } } `
	cases := []struct{ name, src, status, codes string }{
		{"indirect call verified", `@noalloc fn f(cb: @noalloc fn()) { cb(); }`, "verified", ""},
		{"ordinary indirect call", `@noalloc fn f(cb: fn()) { cb(); }`, "unknown", "COST.0002"},
		{"declared value", `@noalloc fn g() {} @noalloc fn f(cb: @noalloc fn()) { cb(); } fn h() { f(g); }`, "verified", ""},
		{"inferred verified value", `fn g() {} @noalloc fn f(cb: @noalloc fn()) { cb(); } fn h() { f(g); }`, "verified", ""},
		{"trust kept through the value", `@noalloc @trusted("fixture") fn g(p: RawPtr<u8>) { raw_store(p, 1u8); } @noalloc fn f(cb: @noalloc fn(RawPtr<u8>), p: RawPtr<u8>) { cb(p); } @trusted("fixture") fn h(p: RawPtr<u8>) { f(g, p); }`, "trust_dependent", ""},
		{"allocating conversion", alloc + `fn f(a: read Allocator) { let cb: @noalloc fn(read Allocator) = grab; cb(a); }`, "verified", "COST.0003"},
		{"allocating argument conversion", alloc + `fn h(cb: @noalloc fn(read Allocator), a: read Allocator) { cb(a); } fn f(a: read Allocator) { h(grab, a); }`, "verified", "COST.0003"},
		{"conditional conversion", `fn g() {} fn k(x: u8) { drop(x); } fn kk() { k(1u8); } fn f(flag: bool) { let cb: @noalloc fn() = if flag { g } else { kk }; cb(); }`, "verified", "COST.0003"},
		{"conditional conversion verified", `fn g() {} fn k() {} @noalloc fn run(cb: @noalloc fn()) { cb(); } fn f(flag: bool) { run(if flag { g } else { k }); }`, "verified", ""},
		{"admitted value reaches the call", `@trusted("fixture") fn g(p: RawPtr<u8>) { raw_store(p, 1u8); } @noalloc fn f(cb: @noalloc fn(RawPtr<u8>), p: RawPtr<u8>) { cb(p); } @trusted("fixture") fn h(p: RawPtr<u8>) { f(g, p); }`, "trust_dependent", ""},
		{"unknown conversion", `fn g(x: u8) { drop(x); } fn f() { let cb: @noalloc fn(u8) = g; cb(1u8); }`, "verified", "COST.0003"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, codes := noallocTyped(t, map[string]string{"app::a": tc.src})
			if got := rs["app::a::f"]; got.Status != tc.status || codes != tc.codes {
				t.Fatalf("status %q with diagnostics %q, want %s %q", got.Status, codes, tc.status, tc.codes)
			}
		})
	}
	// C7: another module's function without @noalloc has no evidence here.
	_, codes := noallocTyped(t, map[string]string{
		"app::codec": `pub fn decode(x: u8) -> u8 { return x + 1u8; }`,
		"app::hot":   "import app::codec;\nfn hot() { let cb: @noalloc fn(u8) -> u8 = codec::decode; _ = cb(1u8); }",
	})
	if codes != "COST.0003" {
		t.Errorf("foreign module conversion: diagnostics %q, want COST.0003", codes)
	}
}

// noallocTyped is noallocOf after typing, as the check pipeline runs it:
// function value types and conversions come from Bodies.
func noallocTyped(t *testing.T, mods map[string]string) (map[string]NoallocResult, string) {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	ds := append(DeclTypes(prog), Bodies(prog, 64)...)
	if len(ds) != 0 {
		t.Fatalf("typing: %v", ds)
	}
	rs, cost := Noalloc(prog)
	m := map[string]NoallocResult{}
	for _, r := range rs {
		m[r.Func.Module.Path+"::"+r.Func.Name()] = r
	}
	var c []string
	for _, d := range cost {
		c = append(c, d.Code)
	}
	return m, strings.Join(c, " ")
}
