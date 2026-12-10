package format

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/golden"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// M2, M27: the parsed lists already discard optional terminal commas.
// Normalize explicit unannotated unit results before comparing trees.
func normalizedTree(t *testing.T, f *source.File) string {
	t.Helper()
	tokens, ds := lex.Lex(f)
	parsed, ps := syntax.Parse(f, tokens)
	if len(ds)+len(ps) != 0 {
		t.Fatalf("%s does not parse: %v %v", f.Path, ds, ps)
	}
	walk(parsed, nil, func(node, _ any) {
		var result *syntax.Type
		switch n := node.(type) {
		case *syntax.FnDecl:
			result = &n.Result
		case *syntax.ExternDecl:
			result = &n.Result
		case *syntax.FnType:
			result = &n.Result
		default:
			return
		}
		if unit, ok := (*result).(*syntax.UnitType); ok && unit.From == nil {
			*result = nil
		}
	})
	return syntax.Dump(parsed)
}

func TestNormalizedTrees(t *testing.T) {
	names := inputs(t)
	extra, err := filepath.Glob("testdata/m2/*.pert")
	if err != nil || len(extra) == 0 {
		t.Fatalf("M2 inputs: %v %v", extra, err)
	}
	for _, name := range extra {
		names = append(names, filepath.Join("m2", filepath.Base(name)))
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			f := load(t, name)
			out, ds := Source(f)
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			g := &source.File{Path: f.Path, Bytes: out}
			if want, got := normalizedTree(t, f), normalizedTree(t, g); got != want {
				t.Fatalf("normalized trees differ\ninput:  %s\noutput: %s", want, got)
			}
			if filepath.Dir(name) == "m2" {
				golden.Check(t, filepath.Join("testdata", strings.TrimSuffix(name, ".pert")+".golden"), out)
				if again, ds := Source(g); len(ds) != 0 || !bytes.Equal(again, out) {
					t.Fatalf("second pass got %q %v", again, ds)
				}
			}
		})
	}
}

func TestMarkerGrammar(t *testing.T) {
	if markerSyntax.MatchString(`//~ SYN.0001 ^"x"..`) {
		t.Fatal("J25 forbids combining a leading caret with a continuation locator")
	}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{`//~ SYN.0001 "x"`, true},
		{`//~ SYN.0001 "x"#02..`, true},
		{`//~ SYN.0001 ^"x"#2`, true},
		{`//~ SYN.0001 "x"#2^`, true},
		{`//~ SYN.0001 ^"x"..`, false},
		{`//~ SYN.0001 ^"x"#2..`, false},
		{`//~ SYN.0001 ^"x"^`, false},
		{`//~ SYN.0001 "x"#00`, false},
		{`//~ SYN.0001 "x" `, false},
		{`x //~ SYN.0001 "x"`, false},
		{`"//~ SYN.0001 \"x\""`, false},
	} {
		f := &source.File{Path: "marker.pert", Bytes: []byte("fn f() { x\r\n\t" + tc.text + "\r\n")}
		if got := HasMarker(f); got != tc.want {
			t.Errorf("HasMarker(%q) = %t, want %t", tc.text, got, tc.want)
		}
	}
}
