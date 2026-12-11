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

// Y15, S17, G9: a non-variant alternative of a shared arm is TYPE.0026 on
// every target; a shared arm of variants passes Y15 and is still TOOL.0015
// in stage 0, never TYPE.0026.
func TestBodiesSharedArmAlternatives(t *testing.T) {
	const decls = "enum Tag { A, B, C } "
	cases := []struct {
		fn   string
		want []string
	}{
		{"fn f(x: u8) { match x { 1 | 2 => {}, _ => {} } }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(x: u8) -> u8 { return match x { 1 | 2 => 0, _ => 1 }; }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(x: bool) { match x { true | _ => {} } }", []string{"TYPE.0026", "TYPE.0026"}},
		{"fn f(t: Tag) { match t { Tag::A | _ => {}, Tag::B => {}, Tag::C => {} } }", []string{"TYPE.0026"}},
		{"fn f(t: Tag) { match t { Tag::A | Tag::B => {}, Tag::C => {} } }", []string{"TOOL.0015"}},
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
