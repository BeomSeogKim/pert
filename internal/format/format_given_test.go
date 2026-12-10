package format

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

func load(t *testing.T, name string) *source.File {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return &source.File{Path: "app/src/" + name, Bytes: b}
}

func tree(t *testing.T, f *source.File) string {
	t.Helper()
	toks, ds := lex.Lex(f)
	file, ps := syntax.Parse(f, toks)
	if len(ds)+len(ps) != 0 {
		t.Fatalf("%s does not parse: %v %v", f.Path, ds, ps)
	}
	return syntax.Dump(file)
}

func trivia(f *source.File) []string {
	toks, comments, _ := lex.Scan(f)
	var out []string
	for _, c := range comments {
		out = append(out, c.Text)
	}
	for _, t := range toks {
		if t.Kind == lex.Doc {
			out = append(out, t.Text)
		}
	}
	return out
}

func inputs(t *testing.T) []string {
	names, err := filepath.Glob("testdata/*.pert")
	if err != nil || len(names) < 3 {
		t.Fatalf("inputs: %v %v", names, err)
	}
	for i, n := range names {
		names[i] = filepath.Base(n)
	}
	return names
}

func TestGivenProperties(t *testing.T) {
	for _, name := range inputs(t) {
		f := load(t, name)
		out, ds := Source(f)
		if len(ds) != 0 {
			t.Errorf("%s: %v", name, ds)
			continue
		}
		g := &source.File{Path: f.Path, Bytes: out}
		if again, _ := Source(g); !bytes.Equal(again, out) {
			t.Errorf("%s: not idempotent", name)
		}
		if tree(t, g) != tree(t, f) {
			t.Errorf("%s: the tree changed", name)
		}
		if strings.Join(trivia(g), "\n") != strings.Join(trivia(f), "\n") {
			t.Errorf("%s: comments or docs changed", name)
		}
		s := string(out)
		if !strings.HasSuffix(s, "\n") || strings.HasSuffix(s, "\n\n") || strings.Contains(s, "\r") {
			t.Errorf("%s: line ends", name)
		}
		for i, line := range strings.Split(s, "\n") {
			if strings.TrimRight(line, " \t") != line && !strings.Contains(line, "//") && !strings.ContainsAny(line, "\"'") {
				t.Errorf("%s:%d: trailing whitespace", name, i+1)
			}
			if indent := len(line) - len(strings.TrimLeft(line, " \t")); strings.Contains(line[:indent], "\t") || indent%4 != 0 {
				t.Errorf("%s:%d: indentation %q", name, i+1, line[:indent])
			}
		}
	}
}

func TestGivenMilestoneNotCanonical(t *testing.T) {
	// Acceptance fix 4: decode's header and decode_c's aligned parameters
	// are not canonical (M3, M4, M13).
	for _, name := range []string{"hot.pert", "abi.pert"} {
		f := load(t, name)
		if out, _ := Source(f); bytes.Equal(out, f.Bytes) {
			t.Errorf("%s: expected a change", name)
		}
	}
}

func TestGivenInvalid(t *testing.T) {
	out, ds := Source(&source.File{Path: "x.pert", Bytes: []byte("fn f( {")})
	if out != nil || len(ds) == 0 {
		t.Errorf("got %q %v", out, ds)
	}
}
