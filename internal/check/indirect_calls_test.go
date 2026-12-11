package check

import "testing"

func TestIndirectCallDiagnostics(t *testing.T) {
	const borrow = `
fn borrow_second(a: read Bytes, b: read Bytes) -> Option<View<Bytes>> from b {
    _ = a;
    return checked_slice(b, 0, len(b));
}
`
	cases := []struct{ name, src, code string }{
		{"S26 non-callable", `fn f() { true(); }`, "NAME.0013"},
		{"S26 wrong arity", `fn f(cb: fn(u8)) { cb(); }`, "TYPE.0007"},
		{"T25 parameter mode", `fn g(a: read u8) { _ = a; } fn f() { let cb: fn(u8) = g; _ = cb; }`, "TYPE.0021"},
		{"Y10 different aggregate origin", borrow +
			`fn f() { let cb: fn(x: read Bytes, y: read Bytes) -> Option<View<Bytes>> from x = borrow_second; _ = cb; }`, "TYPE.0021"},
		{"Y10 different origin spelling and placement", borrow +
			`fn f() { let cb: fn(x: read Bytes, y: read Bytes) -> Option<View<Bytes> from y> = borrow_second; _ = cb; }`, ""},
		{"C6 forget declared contract", `@noalloc fn g() {} fn h() {} fn f(b: bool) -> fn() { return if b { g } else { h }; }`, ""},
		// T143: C6 evidence is the noalloc analysis's (COST.0003), and an
		// indirect call through a @noalloc type follows C4.
		{"C6 infer contract", `fn g() {} fn f() { let cb: @noalloc fn() = g; _ = cb; }`, ""},
		{"C4 indirect contract proof", `fn f(cb: @noalloc fn()) { cb(); }`, ""},
		{"Y11 local callback mode", `@trusted("fixture") fn f() { let cb: extern(C) fn(read u8) = unreachable(); _ = cb; }`, "ABI.0001"},
		{"A19 local callback result", `@trusted("fixture") fn f() { let cb: extern(C) fn() -> bool = unreachable(); _ = cb; }`, "ABI.0001"},
		{"A13 untrusted C call", `fn f(cb: extern(C) fn(u8)) { cb(1); }`, "AUTH.0008"},
		{"A12 caller obligation", `@unsafe_call("fixture") fn g() {} fn f() { let cb = g; _ = cb; }`, ""}, // T143: the value carries it
		{"B4 typed call arity", `fn f() { _ = convert<u32, u64>(1u8); }`, "TYPE.0006"},
		{"B3 bare builtin", `fn f() { let cb = assert; _ = cb; }`, "NAME.0001"}, // Q35
		{"H3 join requires a scoped handle", `fn f() { thread::join(); }`, "THREAD.0003"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": tc.src}); got != tc.code {
				t.Fatalf("diagnostics %q, want %q", got, tc.code)
			}
		})
	}
}

// O19, Y10: reading through an indirect call lends the advertised argument.
func TestIndirectCallResultLoan(t *testing.T) {
	const src = `
fn view(src: read Bytes) -> Option<View<Bytes>> from src {
    return checked_slice(src, 0, len(src));
}
fn write_byte(dst: write u8) { dst = 3; }
fn f() {
    var a = [1u8];
    let cb: fn(input: read Bytes) -> Option<View<Bytes> from input> = view;
    let saved = cb(a[..]);
    write_byte(write a[0]);
    _ = saved;
}
`
	ds := Loans(ownershipProgram(t, map[string]string{"app::a": src}))
	if len(ds) != 1 || ds[0].Code != "LOAN.0001" {
		t.Fatalf("diagnostics: %v", ds)
	}
}

// A17, P12, P26: unknown indirect edges stay unknown, including C calls
// with a foreign boundary but without a resolved extern declaration.
func TestIndirectCallFacts(t *testing.T) {
	prog := ownershipProgram(t, map[string]string{"app::a": `
@trusted("the host supplies a valid C callback")
fn f(pert: fn(u8), foreign: extern(C) fn(u8)) {
    pert(1);
    foreign(2);
}
`})
	set := Facts(prog, "aarch64-apple-darwin")
	if len(set.Calls) != 2 || set.Calls[0].To != "" || set.Calls[1].To != "" {
		t.Fatalf("calls: %v", set.Calls)
	}
	for _, row := range set.Trusts {
		if row.Kind == "foreign_call" && row.Assumptions == "[null,null,null]" &&
			spanText(prog, 0, row.Site.Start, row.Site.End) == "foreign(2)" {
			return
		}
	}
	t.Fatalf("trusts: %v", set.Trusts)
}
