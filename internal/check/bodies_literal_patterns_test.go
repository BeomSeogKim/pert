package check

import (
	"testing"

	"pert/internal/diag"
)

// Y24, S16, F1: char, bool, integer and unit patterns match by equality
// and pass Ownership and Loans.
const literalPatternRows = `
fn letter(c: char) -> u8 {
	return match c { 'a' => 1, '\u{e9}' => 2, _ => 0 };
}
fn unit(u: ()) -> u8 {
	let a = match u { () => 1u8 };
	let b = match () { () => 2u8 };
	match u { () => {} }
	return a + b;
}
fn unit_wild() -> u8 {
	return match () { _ => 3 };
}
fn signed(x: i8) -> u8 {
	return match x { -128 => 0, -1 => 1, 0 => 2, _ => 3 };
}
`

func TestLiteralPatternRows(t *testing.T) {
	if got := bodyCodes(t, map[string]string{"app::a": literalPatternRows}); got != "" {
		t.Fatalf("valid literal patterns: %s", got)
	}
	prog := ownershipProgram(t, map[string]string{"app::a": literalPatternRows})
	for _, pass := range []func(*Program) []diag.Occurrence{Ownership, Loans} {
		if ds := pass(prog); len(ds) != 0 {
			t.Errorf("valid literal patterns: %+v", ds)
		}
	}
}

func TestLiteralPatternDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"char pattern on an integer", "fn f(x: u32) { match x { 'a' => {}, _ => {} } }", "TYPE.0001"},
		{"integer pattern on a char", "fn f(c: char) { match c { 97 => {}, _ => {} } }", "TYPE.0002"},
		{"bool pattern on a char", "fn f(c: char) { match c { true => {}, _ => {} } }", "TYPE.0001"},
		{"char overlap", "fn f(c: char) { match c { 'a' => {}, '\\u{61}' => {}, _ => {} } }", "FLOW.0004"},
		{"char coverage", "fn f(c: char) { match c { 'a' => {} } }", "FLOW.0003"},
		{"unit pattern on an integer", "fn f(x: u8) { match x { () => {}, _ => {} } }", "TYPE.0001"},
		{"unit pattern on an enum", "enum E { A } fn f(e: E) { match e { () => {} } }", "TYPE.0001"},
		{"unit overlap", "fn f() { match () { () => {}, () => {} } }", "FLOW.0004"},
		{"wildcard then unit", "fn f() { match () { _ => {}, () => {} } }", "FLOW.0004"},
		{"unit coverage", "fn f() -> u8 { return match () { }; }", "FLOW.0003"},
		{"char shared arm", "fn f(c: char) { match c { 'a' | 'b' => {}, _ => {} } }", "TYPE.0026 TYPE.0026"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
