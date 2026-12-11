package check

import (
	"slices"
	"testing"
)

// T147 (71d451a, VOTE9): A36, X30 and T29's constant forms, with the
// member's distinguishing cases.
func TestBatch9(t *testing.T) {
	const ext = `@unsafe_call("x is small") @authority(none) extern(C, "fixture_ext") fn ext(x: u32) -> u32; `
	const test = "@test fn a() {} "
	cases := []struct {
		name, src string
		want      []string
	}{
		// A36: a foreign declaration's name is a direct callee only.
		{"extern direct call", ext + `@trusted("x is small") fn f() -> u32 { return ext(1u32); }`, nil},
		{"extern value", ext + `fn f() { let p = ext; _ = p; }`, []string{"NAME.0001"}},
		{"extern value trusted", ext + `@trusted("x is small") fn f() { let p = ext; _ = p; }`, []string{"NAME.0001"}},
		{"extern as a C callback", ext + `@trusted("x is small") fn f() { let p: extern(C) fn(u32) -> u32 = ext; _ = p; }`, []string{"NAME.0001"}},
		{"extern as an argument", ext + `fn use(p: fn(u32) -> u32) -> u32 { return p(1u32); } fn f() -> u32 { return use(ext); }`, []string{"NAME.0001"}},
		// X30: a test function is named only inside test bodies.
		{"test value outside tests", test + `fn ordinary() { let p = a; p(); }`, []string{"NAME.0001"}},
		{"test call outside tests", test + `fn ordinary() { a(); }`, []string{"NAME.0001"}},
		{"test value in a test", test + `@test fn b() { let p = a; p(); }`, nil},
		{"test call in a test", test + `@test fn b() { a(); }`, nil},
		{"test value passed on", test + `fn invoke(p: fn()) { p(); } @test fn b() { invoke(a); }`, nil},
		{"test spawned outside tests", test + `fn f(t: read Threads) { thread::spawn(t, a()) as task { thread::join(move(task)); } else (_) {} }`, []string{"NAME.0001"}},
		// T29, E25-E28: payload variants and equality in constants.
		{"option length", "const O: Option<u8> = Some(1u8);\nstruct S { a: [u8; match O { Some(_) => 2usize, None => 1usize / 0usize }] }", nil},
		{"payload inequality", "enum Tag { Left(u8), Right(u8) }\nconst K: bool = Tag::Left(1u8) != Tag::Right(1u8);\nstruct S { a: [u8; if K { 1usize } else { 1usize / 0usize }] }", nil},
		{"result equality abandons", "struct W { r: Result<u8, u8> }\nconst K: bool = W(r: Ok(1u8)) == W(r: Ok(1u8));", []string{"RESULT.0001", "RESULT.0001"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, ds, _ := targetProgram(t, tc.src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			all = append(all, LoansTarget(prog, macTarget)...)
			var got []string
			for _, d := range all {
				if d.Code != "NAME.0009" { // unused names in the fixtures
					got = append(got, d.Code)
				}
			}
			var want []string
			for _, c := range tc.want {
				want = append(want, c)
			}
			if !slices.Equal(got, want) {
				t.Errorf("codes %v, want %v", got, want)
			}
		})
	}
}
