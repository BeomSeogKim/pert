package format

import (
	"bytes"
	"path/filepath"
	"testing"

	"pert/internal/golden"
	"pert/internal/lex"
	"pert/internal/source"
)

func TestGoldens(t *testing.T) {
	for _, name := range inputs(t) {
		t.Run(name, func(t *testing.T) {
			out, ds := Source(load(t, name))
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			golden.Check(t, filepath.Join("testdata", name[:len(name)-len(".pert")]+".golden"), out)
		})
	}
}

func TestCanonicalExceptions(t *testing.T) {
	// M2 and M7/M21 intentionally change what the supplied exact tree and
	// trivia comparisons observe. Check the canonical bytes and fixed point.
	for _, tc := range []struct{ name, input, want string }{
		{"m02_unit_result", "fn ping(x:u8,)->(){_=x;}", "fn ping(x: u8) {\n    _ = x;\n}\n"},
		{"m02_annotated_unit", "fn f()->() from static{}", "fn f() -> () from static {}\n"},
		{"m02_other_units", "extern(C,\"lib\",) fn e()->(); const f:fn(())->()=x;fn g()->Result<(),E>{return ();}", "extern(C, \"lib\") fn e();\n\nconst f: fn(()) = x;\n\nfn g() -> Result<(), E> {\n    return ();\n}\n"},
		{"m07_whitespace", "\r\n \t\r\n", "\n"},
		{"m07_empty", "", "\n"},
		{"m21_trim", "\r\n// ordinary \t\r\n/// docs\t \r\nfn f() {}\r\n\r\n", "// ordinary\n/// docs\nfn f() {}\n"},
		{"m22_unit_comments", "fn f() -> // one\n() /// two\n{}\n// three\n", "fn f() // one\n/// two\n{}\n// three\n"},
		{"m26_erased_marked_line", "fn f()\n-> ()\n//~ SYN.0001 \"()\"\n{}", "fn f()\n\n//~ SYN.0001 \"()\"\n{}\n"},
		{"m26_erased_comma_line", "fn f(a:u8\n,\n//~ SYN.0001 \",\"\n) {}", "fn f(\n    a: u8\n\n    //~ SYN.0001 \",\"\n) {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &source.File{Path: "test.pert", Bytes: []byte(tc.input)}
			out, ds := Source(f)
			if len(ds) != 0 || string(out) != tc.want {
				t.Fatalf("got %q %v\nwant %q", out, ds, tc.want)
			}
			f.Bytes = out
			if again, ds := Source(f); len(ds) != 0 || !bytes.Equal(again, out) {
				t.Fatalf("second pass got %q %v", again, ds)
			}
		})
	}
}

func TestLexicalDiagnostic(t *testing.T) {
	f := &source.File{Path: "invalid.pert", Bytes: []byte("fn f() {}\x00")}
	_, _, want := lex.Scan(f)
	out, ds := Source(f)
	if out != nil || len(ds) != 1 || ds[0].Code != want[0].Code {
		t.Fatalf("got %q %v", out, ds)
	}
}

// M23: an empty line between two detached `///` runs stays as exactly one
// empty line in every gap, not only before a declaration (R03 finding 10).
func TestDetachedDocRuns(t *testing.T) {
	for _, tc := range []struct{ name, input, want string }{
		{"after_last_declaration", "fn f() {}\n/// a\n\n\n/// b\n", "fn f() {}\n/// a\n\n/// b\n"},
		{"no_declaration", "/// a\n\n/// b\n", "/// a\n\n/// b\n"},
		{"block_end", "fn f() {\n    /// a\n\n    /// b\n}\n", "fn f() {\n    /// a\n\n    /// b\n}\n"},
		{"before_statement", "fn f() {\n    /// a\n\n    /// b\n    g();\n}\n", "fn f() {\n    /// a\n\n    /// b\n    g();\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &source.File{Path: "test.pert", Bytes: []byte(tc.input)}
			out, ds := Source(f)
			if len(ds) != 0 || string(out) != tc.want {
				t.Fatalf("got %q %v\nwant %q", out, ds, tc.want)
			}
			f.Bytes = out
			if again, ds := Source(f); len(ds) != 0 || !bytes.Equal(again, out) {
				t.Fatalf("second pass got %q %v", again, ds)
			}
		})
	}
}
