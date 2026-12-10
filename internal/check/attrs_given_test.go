package check

import (
	"os"
	"strings"
	"testing"

	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

func attrCodes(t *testing.T, src string) string {
	t.Helper()
	f := &source.File{Path: "app/src/a.pert", Bytes: []byte(src)}
	toks, ld := lex.Lex(f)
	file, pd := syntax.Parse(f, toks)
	if len(ld)+len(pd) != 0 {
		t.Fatalf("%q: %v %v", src, ld, pd)
	}
	var c []string
	for _, d := range Attributes(file) {
		c = append(c, d.Code)
	}
	return strings.Join(c, " ")
}

func TestGivenAttrsMilestone(t *testing.T) {
	for _, name := range []string{"hot.pert", "abi.pert"} {
		b, err := os.ReadFile("../syntax/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if c := attrCodes(t, string(b)); c != "" {
			t.Errorf("%s: %q", name, c)
		}
	}
}

func TestGivenAttrs(t *testing.T) {
	cases := []struct{ src, want string }{
		{"@noalloc\nfn f() {}", ""},
		{"@fast\nfn f() {}", "ATTR.0001"},
		{"@noalloc\n@noalloc\nfn f() {}", "ATTR.0002"},
		{"@noalloc\nstruct S { x: u8 }", "ATTR.0003"},
		{"@noalloc()\nfn f() {}", "ATTR.0004"},
		{"@test\nimport app::b;", ""},
		{"@test(trap = assert_failed)\nimport app::b;", "ATTR.0003"},
		{"@test(trap = index_out_of_bounds)\nfn f() {}", ""},
		{"@test(trap = oops)\nfn f() {}", "ATTR.0004"},
		{"@test(kind = assert_failed)\nfn f() {}", "ATTR.0004"},
		{"@test\n@bench\nfn f(b: read Bytes) -> u64 { return 0; }", "ATTR.0005"},
		{"@export(\"record_decode\")\nfn f() {}", ""},
		{"@export(\"\")\nfn f() {}", "ATTR.0004"},
		{"@export(\"a\\0b\")\nfn f() {}", "ATTR.0004"},
		{"@export(name)\nfn f() {}", "ATTR.0004"},
		{"@trusted(\"x\")\nfn f() {}", ""},
		{"@trusted(\"x\", \"y\")\nfn f() {}", "ATTR.0004"},
		{"@repr(C)\nstruct S { x: u8 }", ""},
		{"@repr(u8)\nenum E { A = 1, B = 2 }", ""},
		{"@repr(i8)\nenum E { A = 1 }", "ATTR.0004"},
		{"@repr(C)\nenum E { A }", "ATTR.0003"},
		{"@repr(u8)\nenum E { A(u8) }", "ATTR.0003"},
		{"@unsafe_call(\"p\")\n@authority(none)\nextern(C, \"libc\") fn g();", ""},
		{"@authority(Stdout, Stdout)\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@authority(none, Stdout)\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@authority(Mail)\nextern(C, \"libc\") fn g();", "ATTR.0004"},
		{"@assume_noalloc(\"b\")\nfn f() {}", "ATTR.0003"},
		{"@unsafe_call(\"p\")\nfn f() {}", ""},
	}
	for _, c := range cases {
		if got := attrCodes(t, c.src); got != c.want {
			t.Errorf("%q: got %q, want %q", c.src, got, c.want)
		}
	}
}
