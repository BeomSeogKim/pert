package golden_test

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/format"
	"pert/internal/golden"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// A case is testdata/<ID>_<words>.pert, named after the provision it
// exercises; its expectation is the .golden file beside it. The expectation
// has one of three forms:
//
//	== verbatim              the file holds a marker (M30) and is not formatted
//	== diagnostics           the lexer or the parser rejects it: code, span, message
//	== tree / == fmt         it parses: the syntax tree, one declaration per
//	                         line, then the canonical rendering (chapter 18)
var caseName = regexp.MustCompile(`^([A-Z][0-9]+)_[a-z0-9_]+\.pert$`)

func cases(t *testing.T) []string {
	t.Helper()
	names, err := filepath.Glob("testdata/*.pert")
	if err != nil || len(names) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	for i, n := range names {
		names[i] = filepath.Base(n)
	}
	return names
}

func TestCorpus(t *testing.T) {
	defined := provisions(t, "")
	for _, name := range cases(t) {
		t.Run(strings.TrimSuffix(name, ".pert"), func(t *testing.T) {
			m := caseName.FindStringSubmatch(name)
			if m == nil || !defined[m[1]] {
				t.Fatalf("%s is not named <provision>_<words>.pert after a provision of spec/", name)
			}
			b, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			f := &source.File{Path: name, Bytes: b}
			golden.Check(t, filepath.Join("testdata", strings.TrimSuffix(name, ".pert")+".golden"), expectation(t, f))
		})
	}
}

func expectation(t *testing.T, f *source.File) []byte {
	var out bytes.Buffer
	if format.HasMarker(f) { // M30: classified before parsing.
		out.WriteString("== verbatim\n")
		return out.Bytes()
	}
	tree, ds := parse(f)
	if len(ds) != 0 {
		out.WriteString("== diagnostics\n")
		for _, d := range ds {
			sp := d.Span.(diag.Span)
			fmt.Fprintf(&out, "%s %d..%d %q %s\n", d.Code, sp.Start, sp.End, f.Bytes[sp.Start:sp.End], d.Msg)
		}
		if got, fds := format.Source(f); got != nil || len(fds) != len(ds) {
			t.Errorf("fmt of a rejected input: %q %v", got, fds) // S5, M28
		}
		return out.Bytes()
	}
	out.WriteString("== tree\n")
	for _, d := range tree.Decls {
		out.WriteString(syntax.Dump(d) + "\n")
	}
	got, fds := format.Source(f)
	if len(fds) != 0 {
		t.Fatalf("fmt rejects a parsed input: %v", fds) // M1
	}
	out.WriteString("== fmt\n")
	out.Write(got)
	conforms(t, f, tree, got)
	return out.Bytes()
}

func parse(f *source.File) (*syntax.File, []diag.Occurrence) {
	toks, ds := lex.Lex(f)
	if len(ds) != 0 {
		return nil, ds
	}
	return syntax.Parse(f, toks)
}

// conforms checks M27: the output is a fixed point, reparses to the same
// tree modulo the erased unit result of M2 (an erased optional comma leaves
// no trace in the tree), and keeps every comment and documentation line.
func conforms(t *testing.T, f *source.File, tree *syntax.File, out []byte) {
	t.Helper()
	g := &source.File{Path: f.Path, Bytes: out}
	if again, ds := format.Source(g); len(ds) != 0 || !bytes.Equal(again, out) {
		t.Errorf("not idempotent: %q %v", again, ds)
	}
	retree, ds := parse(g)
	if len(ds) != 0 {
		t.Fatalf("output does not parse: %v", ds)
	}
	unit := strings.NewReplacer(" Result=(UnitType)", "")
	if a, b := unit.Replace(syntax.Dump(tree)), unit.Replace(syntax.Dump(retree)); a != b {
		t.Errorf("the tree changed:\n%s\n%s", a, b)
	}
	if a, b := trivia(f), trivia(g); !slices.Equal(a, b) {
		t.Errorf("comments changed:\n%q\n%q", a, b)
	}
	if a, b := docAttachment(f, tree), docAttachment(g, retree); !slices.Equal(a, b) {
		t.Errorf("documentation attachment changed:\n%q\n%q", a, b)
	}
}

// docAttachment lists, for each declaration in order, the S6
// documentation lines that attach to it: the consecutive `///` lines
// directly above the line that starts the declaration or one of its
// attributes, with no ordinary comment or empty line between them.
func docAttachment(f *source.File, tree *syntax.File) []string {
	toks, comments, _ := lex.Scan(f)
	lineOf := func(offset int) int { return bytes.Count(f.Bytes[:offset], []byte("\n")) }
	docs := make(map[int]string)   // line -> documentation text
	firstCode := make(map[int]int) // line -> start of its first code token
	ordinary := make(map[int]bool) // line holds an ordinary comment
	for _, c := range comments {
		ordinary[lineOf(c.Span.Start)] = true
	}
	var code []lex.Token
	for _, t := range toks {
		line := lineOf(t.Span.Start)
		switch {
		case t.Kind == lex.Doc:
			docs[line] = strings.TrimRight(t.Text, " \t")
		case t.Kind != lex.EOF:
			code = append(code, t)
			if _, ok := firstCode[line]; !ok {
				firstCode[line] = t.Span.Start
			}
		}
	}
	var out []string
	for i, decl := range tree.Decls {
		// The declaration starts at its first attribute, and the token
		// after each attribute is a further place for documentation.
		sp := reflect.ValueOf(decl).Elem().FieldByName("Sp").Interface().(source.Span)
		targets := []int{sp.Start}
		for _, a := range reflect.ValueOf(decl).Elem().FieldByName("Attrs").Interface().([]*syntax.Attr) {
			for _, t := range code {
				if t.Span.Start >= a.Sp.End {
					targets = append(targets, t.Span.Start)
					break
				}
			}
		}
		for _, target := range targets {
			line := lineOf(target)
			if firstCode[line] != target {
				continue
			}
			var run []string
			for l := line - 1; l >= 0 && !ordinary[l]; l-- {
				text, ok := docs[l]
				if !ok {
					break
				}
				run = append([]string{text}, run...)
			}
			for _, text := range run {
				out = append(out, fmt.Sprintf("%d %s", i, text))
			}
		}
	}
	return out
}

func trivia(f *source.File) []string {
	toks, comments, _ := lex.Scan(f)
	var out []string
	for _, c := range comments {
		out = append(out, strings.TrimRight(c.Text, " \t"))
	}
	for _, t := range toks {
		if t.Kind == lex.Doc {
			out = append(out, strings.TrimRight(t.Text, " \t"))
		}
	}
	return out
}

var provisionDef = regexp.MustCompile(`^- \*\*([A-Z][0-9]+)\.\*\*`)

// provisions returns the identifiers defined in one chapter of spec/, or
// in every chapter when chapter is empty.
func provisions(t *testing.T, chapter string) map[string]bool {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join("..", "..", "spec", chapter+"*.md"))
	ids := make(map[string]bool)
	for _, p := range paths {
		for _, line := range lines(t, p) {
			if m := provisionDef.FindStringSubmatch(line); m != nil {
				ids[m[1]] = true
			}
		}
	}
	if len(ids) == 0 {
		t.Fatalf("no provisions in spec/%s", chapter)
	}
	return ids
}

var production = regexp.MustCompile(`^([a-zA-Z]+)(?:\([A-Z]\))? *=`)

// productions returns the names the EBNF blocks of chapter 02 define.
func productions(t *testing.T) []string {
	var names []string
	in := false
	for _, line := range lines(t, filepath.Join("..", "..", "spec", "02-grammar.md")) {
		switch {
		case line == "```ebnf":
			in = true
		case line == "```":
			in = false
		case in:
			if m := production.FindStringSubmatch(line); m != nil {
				names = append(names, m[1])
			}
		}
	}
	return names
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	s := bufio.NewScanner(f)
	for s.Scan() {
		out = append(out, s.Text())
	}
	return out
}

// TestCoverage checks COVERAGE.md: every provision of chapters 02 and 18
// and every EBNF production of chapter 02 has a row; a covered row names
// existing cases and a "n/a" row gives a reason; every case is named in
// some row.
func TestCoverage(t *testing.T) {
	want := provisions(t, "02-")
	for id := range provisions(t, "18-") {
		want[id] = true
	}
	prods := productions(t)
	have := make(map[string]bool)
	for _, c := range cases(t) {
		have[strings.TrimSuffix(c, ".pert")] = true
	}
	used := make(map[string]bool)
	seen := make(map[string]bool)
	for _, line := range lines(t, "COVERAGE.md") {
		cells := strings.Split(line, "|")
		if len(cells) != 5 || strings.Trim(cells[1], " -") == "" || strings.TrimSpace(cells[1]) == "Item" {
			continue
		}
		key, status, rest := strings.Trim(cells[1], " `"), strings.TrimSpace(cells[2]), strings.TrimSpace(cells[3])
		if seen[key] {
			t.Errorf("%s: listed twice", key)
		}
		seen[key] = true
		if !want[key] && !slices.Contains(prods, key) {
			t.Errorf("%s: neither a provision of chapters 02 and 18 nor a production", key)
		}
		switch status {
		case "covered":
			for _, c := range strings.Split(rest, ",") {
				c = strings.Trim(c, " `")
				if !have[c] {
					t.Errorf("%s: no case %q", key, c)
				}
				used[c] = true
			}
		case "n/a":
			if rest == "" {
				t.Errorf("%s: n/a without a reason", key)
			}
		default:
			t.Errorf("%s: status %q is neither covered nor n/a", key, status)
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("COVERAGE.md has no row for %s", id)
		}
	}
	for _, p := range prods {
		if !seen[p] {
			t.Errorf("COVERAGE.md has no row for production %s", p)
		}
	}
	for c := range have {
		if !used[c] {
			t.Errorf("case %s is in no row of COVERAGE.md", c)
		}
	}
}

// M27, S6: a documentation run that moves past an ordinary comment
// attaches to the declaration, which the comment streams alone do not
// show (R03 note 17).
func TestDocAttachment(t *testing.T) {
	attach := func(src string) []string {
		f := &source.File{Path: "app/src/m.pert", Bytes: []byte(src)}
		tree, ds := parse(f)
		if len(ds) != 0 {
			t.Fatalf("%q: %v", src, ds)
		}
		return docAttachment(f, tree)
	}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"/// doc\n// ordinary\nfn f() {}\n", nil},
		{"// ordinary\n/// doc\nfn f() {}\n", []string{"0 /// doc"}},
		{"/// doc\n\nfn f() {}\n", nil},
		{"/// a\n/// b\n@inline\n/// c\nfn f() {}\n/// d\nfn g() {}\n",
			[]string{"0 /// a", "0 /// b", "0 /// c", "1 /// d"}},
	} {
		if got := attach(tc.src); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.src, got, tc.want)
		}
	}
}
