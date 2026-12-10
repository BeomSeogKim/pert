package check

import "testing"

func TestAttrsOwn(t *testing.T) {
	cases := []struct{ src, want string }{
		// order of diagnostics: 0001, 0002, 0003, 0004 per attribute
		{"@fast\n@fast\nfn f() {}", "ATTR.0001 ATTR.0001"},
		{"@noalloc\n@noalloc\n@noalloc\nstruct S { x: u8 }", "ATTR.0003 ATTR.0002 ATTR.0002"},
		{"@noalloc\n@noalloc()\nfn f() {}", "ATTR.0002"},
		// @test forms
		{"@test()\nfn f() {}", "ATTR.0004"},
		{"@test()\nimport app::b;", "ATTR.0004"},
		{"@test\nstruct S { x: u8 }", "ATTR.0003"},
		{"@test(trap = \"assert_failed\")\nfn f() {}", "ATTR.0004"},
		{"@test(assert_failed)\nfn f() {}", "ATTR.0004"},
		{"@test(trap = assert_failed, trap = assert_failed)\nfn f() {}", "ATTR.0004"},
		{"@test(trap = a::b)\nfn f() {}", "ATTR.0004"},
		// @bench, @noalloc
		{"@bench\nfn f() {}", ""},
		{"@bench()\nfn f() {}", "ATTR.0004"},
		{"@bench\nimport app::b;", "ATTR.0003"},
		{"@bench\n@test\nfn f() {}", "ATTR.0005"},
		{"@test\n@bench\n@test\nfn f() {}", "ATTR.0005 ATTR.0002"},
		{"@noalloc\nextern(C, \"libc\") fn g();", "ATTR.0003"},
		// text arguments
		{"@export\nfn f() {}", "ATTR.0004"},
		{"@export(\"a\")\nextern(C, \"libc\") fn g();", "ATTR.0003"},
		{"@export(name = \"a\")\nfn f() {}", "ATTR.0004"},
		{"@trusted(\"\")\nfn f() {}", "ATTR.0004"},
		{"@trusted(\"a\\0b\")\nfn f() {}", ""},
		{"@trusted(3)\nfn f() {}", "ATTR.0004"},
		{"@assume_noalloc(\"b\")\nextern(C, \"libc\") fn g();", ""},
		{"@assume_abi(\"b\")\nextern(C, \"libc\") fn g();", ""},
		{"@assume_abi(b)\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@unsafe_call(\"p\")\nstruct S { x: u8 }", "ATTR.0003"},
		// @authority
		{"@authority\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@authority()\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@authority(Stdin, Network)\nextern(C, \"libc\") fn g();", ""},
		{"@authority(none, none)\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@authority(none)\nfn f() {}", "ATTR.0003"},
		// @repr
		{"@repr\nstruct S { x: u8 }", "ATTR.0004"},
		{"@repr(D)\nstruct S { x: u8 }", "ATTR.0004"},
		{"@repr(u8)\nstruct S { x: u8 }", "ATTR.0003"},
		{"@repr(C, C)\nstruct S { x: u8 }", "ATTR.0004"},
		{"@repr(usize)\nenum E { A }", ""},
		{"@repr(D)\nenum E { A }", "ATTR.0004"},
		{"@repr(D)\nenum E { A(u8) }", "ATTR.0003"},
		{"@repr(C)\nfn f() {}", "ATTR.0003"},
		{"@repr(u8)\nenum E {}", ""},
		// every declaration, in offset order
		{"@fast\nfn f() {}\n@noalloc\nstruct S { x: u8 }\n@fast\nimport app::b;", "ATTR.0001 ATTR.0003 ATTR.0001"},
	}
	for _, c := range cases {
		if got := attrCodes(t, c.src); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}

func TestAuthorityAllA1Kinds(t *testing.T) {
	if got := attrCodes(t, "@unsafe_call(\"p\")\n@authority(Clock, Threads, Allocator)\nextern(C, \"libc\") fn g();"); got != "" {
		t.Errorf("got %q", got)
	}
}
