package policy

import (
	"testing"
	"time"

	"pert/internal/source"
)

// FuzzParse checks that policy parsing terminates without panicking.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"schema 1.0; select a = Module where under(app::x);",
		"schema 1.0; rule r every a must not exists(imports, under(to, app::os)) because \"x\";",
		"schema 1.0; exempt r at trust app::f k {A} because \"x\";",
		"schema 1.0; select a = Decl where (not (x", "schema", "schema 1.0; exempt r at call a -> ",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		done := make(chan struct{})
		go func() {
			Parse(&source.File{Path: "p.rules", Bytes: []byte(s)})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("no termination on %q", s)
		}
	})
}
