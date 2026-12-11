package check

import (
	"slices"
	"testing"
)

// T1, T4, T5, T8, E25, Y24, S16: what the checker accepts and
// rejects for char on every declared target.
func TestCharRules(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		// T8, E25: char literals, places, ordering and equality.
		{"literals and order", "struct G { c: char } enum K { A(char), B } " +
			"fn f(c: char) -> char { let g = G(c: c); let k = K::A('\\u{10FFFF}'); _ = k; " +
			"if g.c < '\\0' || c >= 'é' && c != '\\'' { return c; } return g.c; }", nil},
		// S16, Y24: a char pattern keys on its scalar value, needs a char
		// subject and a final `_`.
		{"char patterns", "fn f(c: char) -> u8 { return match c { 'a' => 1, '\\u{e9}' => 2, _ => 0 }; }", nil},
		{"char overlap", "fn f(c: char) { match c { 'a' => {}, '\\u{61}' => {}, _ => {} } }", []string{"FLOW.0004"}},
		{"char coverage", "fn f(c: char) { match c { 'a' => {} } }", []string{"FLOW.0003"}},
		{"char pattern on an integer", "fn f(x: u32) { match x { 'a' => {}, _ => {} } }", []string{"TYPE.0001"}},
		{"integer pattern on a char", "fn f(c: char) { match c { 97 => {}, _ => {} } }", []string{"TYPE.0002"}},
		// T4, E25: char is no numeric scalar.
		{"char arithmetic", "fn f(c: char) -> char { return c + c; }", []string{"TYPE.0004"}},
		// T5: convert is defined only between integer types.
		{"convert from char", "fn f(c: char) -> u32 { return convert<u32>(c); }", []string{"TYPE.0005"}},
		{"convert to char", "fn f(x: u32) -> char { return convert<char>(x); }", []string{"TYPE.0005"}},
	}
	targets := []string{macTarget, linuxTarget, "x86_64-pc-windows-msvc"}
	for _, tc := range cases {
		prog, ds, _ := targetProgram(t, tc.src, targets...)
		for _, target := range targets {
			var want []string
			for _, code := range tc.want {
				want = append(want, code+"@"+target)
			}
			if got := occurrenceCodes(prog.TargetFindings(ds, target)); !slices.Equal(got, want) {
				t.Errorf("%s on %s: %v, want %v", tc.name, target, got, want)
			}
		}
	}
}

// A20: char has no implicit C mapping, as a parameter or a result of an
// export or a foreign function.
func TestCharHasNoCMapping(t *testing.T) {
	for _, src := range []string{
		`@export("f") fn f(c: char) { _ = c; }`,
		`@export("f") fn f() -> char { return 'a'; }`,
		`@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign(c: char);`,
		`@unsafe_call("precondition") @authority(none) extern(C, "foreign") fn foreign() -> char;`,
	} {
		if got := authorityCodes(t, map[string]string{"app::a": src}); !slices.Equal(got, []string{"ABI.0001"}) {
			t.Errorf("%s: %v, want [ABI.0001]", src, got)
		}
	}
}
