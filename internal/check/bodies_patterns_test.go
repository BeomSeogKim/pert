package check

import (
	"slices"
	"testing"
)

// S16, Y14, G9, G10: a pattern head that names no variant of the subject's
// type is rejected on every target, also in an arm that a target-dependent
// subject excludes: NAME.0001 when it has no binding, TYPE.0023 when it
// names a variant of another type or something that is no variant.
func TestBodiesWrongPatternHead(t *testing.T) {
	const decls = "enum Tag { A, B } enum Other { X } const K: u8 = 1; fn A() {} "
	subjects := []struct{ param, subject, arms string }{
		{"t: Tag", "t", "Tag::A => 1, Tag::B => 1"},
		{"o: Option<u8>", "o", "Some(v) => v, None => 1"},
		{"r: Result<u8, u8>", "r", "Ok(v) => v, Err(e) => e"},
		{"", "target::os", "target::Os::Macos => 1, target::Os::Linux => 1, target::Os::Windows => 1"},
		{"", "target::arch", "target::Arch::Aarch64 => 1, target::Arch::X86_64 => 1"},
		{"", "target::abi", "target::Abi::Darwin => 1, target::Abi::Gnu => 1, target::Abi::Msvc => 1"},
	}
	heads := []struct{ head, code string }{
		{"A::A", "NAME.0001"},       // the fuzz input: A is a function
		{"K::K", "NAME.0001"},       // K is a constant
		{"Tag::Z", "NAME.0001"},     // no such variant
		{"q::r::s", "NAME.0001"},    // no such module
		{"Other::X", "TYPE.0023"},   // a variant of another enum
		{"target::os", "TYPE.0023"}, // a constant, no variant
		{"target::Os", "TYPE.0023"}, // a type, no variant
	}
	targets := []string{macTarget, linuxTarget, "x86_64-pc-windows-msvc"}
	for _, s := range subjects {
		for _, h := range heads {
			src := decls + "fn f(" + s.param + ") -> u8 { return match " + s.subject + " { " + h.head + " => 0, " + s.arms + " }; }"
			prog, ds, _ := targetProgram(t, src, targets...)
			for _, target := range targets {
				want := []string{h.code + "@" + target}
				if got := occurrenceCodes(prog.TargetFindings(ds, target)); !slices.Equal(got, want) {
					t.Errorf("%s on %s: %v, want %v", src, target, got, want)
				}
			}
		}
	}
}

// Y14, Y15, S16, S17, F12, G9: alternatives bind one arm-local name and
// take part individually in checking constructor arities and coverage.
func TestBodiesSharedArmAlternatives(t *testing.T) {
	const decls = "enum Tag { A, B, C } enum Payload { A(u8), B(u8), C(bool) } "
	cases := []struct {
		fn   string
		want []string
	}{
		{"fn f(x: u8) { match x { 1 | 2 => {}, _ => {} } }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(x: u8) -> u8 { return match x { 1 | 2 => 0, _ => 1 }; }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(x: bool) { match x { true | _ => {} } }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(t: Tag) { match t { Tag::A | _ => {}, Tag::B => {}, Tag::C => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Tag) { match t { Tag::A | Tag::B => {}, Tag::C => {} } }", nil},
		{"fn f(t: Tag) { match t { Tag::A | Tag::B => {} } }", []string{"FLOW.0003"}},
		{"fn f(t: Tag) { match t { Tag::A | Tag::A => {}, Tag::B | Tag::C => {} } }", []string{"FLOW.0004"}},
		{"fn f(t: Tag) { match t { Tag::A | Tag::B => {}, Tag::B | Tag::C => {} } }", []string{"FLOW.0004"}},
		{"fn f(t: Tag) { match t { Tag::A | Tag::B => {}, _ => {} } }", []string{"TYPE.0024"}},
		{"fn f(t: Payload) { match t { Payload::A(x) | Payload::B(x) => { _ = x; }, Payload::C(_) => {} } }", nil},
		{"fn f(t: Payload) { match t { Payload::A(x) | Payload::B(y) => { _ = x; }, Payload::C(_) => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Payload) { match t { Payload::A(x) | Payload::B(_) => { _ = x; }, Payload::C(_) => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Payload) { match t { Payload::A(x) | Payload::C(x) => { _ = x; }, Payload::B(_) => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Payload) { match t { Payload::A(x) | Payload::B(x) => {}, Payload::C(_) => {} } }", []string{"TYPE.0025"}},
		{"fn f(t: Payload) { match t { Payload::A(_) | Payload::B => {}, Payload::C(_) => {} } }", []string{"TYPE.0023"}},
		{"fn f(t: Payload) { match t { Payload::A(_) | Tag::A => {}, Payload::B(_) | Payload::C(_) => {} } }", []string{"TYPE.0023"}},
		{"fn f(t: Option<u8>) { match t { Some(_) | None => {} } }", nil},
		// R03: an alternative shaped like a variant that resolves to a
		// constant or a type is no variant pattern (Y15).
		{"fn f(t: Tag) { match t { Tag::A | target::os => {}, Tag::B => {}, Tag::C => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Tag) { match t { Tag::A | target::Os => {}, Tag::B => {}, Tag::C => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Payload) -> u8 { return match t { Payload::A(value) | Payload::B(value) => value, Payload::C(_) => 0 }; }", nil},
		{"fn f(t: Result<u8, u8>) -> u8 { return match move(t) { Ok(x) | Err(x) => x }; }", nil},
	}
	targets := []string{macTarget, linuxTarget, "x86_64-pc-windows-msvc"}
	for _, tc := range cases {
		prog, ds, _ := targetProgram(t, decls+tc.fn, targets...)
		for _, target := range targets {
			var want []string
			for _, code := range tc.want {
				want = append(want, code+"@"+target)
			}
			if got := occurrenceCodes(prog.TargetFindings(ds, target)); !slices.Equal(got, want) {
				t.Errorf("%s on %s: %v, want %v", tc.fn, target, got, want)
			}
		}
	}
}
