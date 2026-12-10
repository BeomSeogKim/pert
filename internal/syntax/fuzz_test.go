package syntax

import (
	"testing"
	"time"

	"pert/internal/lex"
	"pert/internal/source"
)

// FuzzParseExpr checks that expression and type parsing terminate without
// panicking on any input, the usual failure of error recovery.
func FuzzParseExpr(f *testing.F) {
	for _, s := range []string{
		"a + b * c", "f(x, write y)[0].z?", "if a { b } else { c }",
		"match x { Some(v) => v, None => return 0 }", "Vec<Option<u8>>",
		"[0; 4]", "(", "f(,", "match {", "a <<= >>= ..", "checked_int<u8>(x",
		"fn(read Slice<u8>) -> u8", "S { a: 1, b: }", "x as", "@@@", "{{{{",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		file := &source.File{Path: "f.pert", Bytes: []byte(s)}
		toks, _ := lex.Lex(file)
		done := make(chan struct{})
		go func() {
			ParseExpr(file, toks)
			ParseType(file, toks)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("parse did not terminate on %q", s)
		}
	})
}
