// Package format renders canonical Pert source (S5, M1–M27).
package format

import (
	"bytes"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// Source returns the canonical text of f (S5). It lexes with lex.Scan and
// parses with syntax.Parse; when either reports a diagnostic it returns
// nil and those diagnostics, since fmt is total only on syntactically
// valid source.
func Source(f *source.File) ([]byte, []diag.Occurrence) {
	tokens, comments, ds := lex.Scan(f)
	if len(ds) != 0 {
		return nil, ds
	}
	tree, ds := syntax.Parse(f, tokens)
	if len(ds) != 0 {
		return nil, ds
	}
	p := prepare(f, tokens, comments, tree)
	return p.render(), nil
}

type token struct {
	lex.Token
	pair   int // the other delimiter, or -1
	inside int // innermost opener at the gap preceding this token, or -1
	erase  bool
	prefix bool
}

type layout struct {
	tokens    []token
	gaps      []gap
	groups    []group
	indent    []int // changes in indentation before each gap
	docTarget []bool
	owners    [][2]int // token ranges of every statement and declaration (M24)
}

func prepare(f *source.File, tokens, comments []lex.Token, tree *syntax.File) *layout {
	code := make([]lex.Token, 0, len(tokens))
	for _, t := range tokens {
		if t.Kind == lex.Doc {
			comments = append(comments, t)
		} else {
			code = append(code, t)
		}
	}
	sort.Slice(comments, func(i, j int) bool { return comments[i].Span.Start < comments[j].Span.Start })
	angles := make(map[int]bool)
	walk(tree, nil, func(node, _ any) {
		switch n := node.(type) {
		case *syntax.NamedType:
			if len(n.Args) != 0 {
				angles[n.Path.Sp.End] = true
			}
		case *syntax.TypedCallExpr:
			angles[n.Head.Sp.End] = true
		}
	})

	p := &layout{tokens: pairTokens(code, angles)}
	p.gaps = make([]gap, len(p.tokens))
	p.indent = make([]int, len(p.tokens))
	p.docTarget = make([]bool, len(p.tokens))
	for i := range p.gaps {
		p.gaps[i].group = -1
	}
	lines := newLines(f.Bytes)
	p.structure(tree, lines)
	p.trivia(comments, lines)
	p.spacing()
	return p
}

// M2, Y17: only grammar-confirmed angle openers enter the delimiter stack.
// A > in an array length expression is therefore never split as a closer.
func pairTokens(code []lex.Token, angles map[int]bool) []token {
	out := make([]token, 0, len(code))
	var stack []int
	emit := func(t lex.Token, opener, closer bool) {
		inside := -1
		if len(stack) != 0 {
			inside = stack[len(stack)-1]
		}
		i := len(out)
		out = append(out, token{Token: t, pair: -1, inside: inside})
		if closer {
			out[inside].pair = i
			out[i].pair = inside
			stack = stack[:len(stack)-1]
		}
		if opener {
			stack = append(stack, i)
		}
	}
	lastEnd := -1
	for _, t := range code {
		for len(stack) != 0 && out[stack[len(stack)-1]].Text == "<" && strings.HasPrefix(t.Text, ">") {
			part := t
			part.Text = ">"
			part.Span.End = part.Span.Start + 1
			emit(part, false, true)
			t.Text = t.Text[1:]
			t.Span.Start++
		}
		if t.Text != "" || t.Kind == lex.EOF {
			opener := t.Text == "(" || t.Text == "[" || t.Text == "{" || t.Text == "<" && angles[lastEnd]
			closer := t.Text == ")" || t.Text == "]" || t.Text == "}"
			emit(t, opener, closer)
		}
		lastEnd = t.Span.End
	}
	return out
}

func (p *layout) at(offset int) int {
	return sort.Search(len(p.tokens), func(i int) bool { return p.tokens[i].Span.Start >= offset })
}

func (p *layout) start(span source.Span) int { return p.at(span.Start) }
func (p *layout) end(span source.Span) int   { return p.at(span.End) - 1 }

type sourceLines struct {
	ends   []int
	blanks []int
}

func newLines(data []byte) sourceLines {
	var s sourceLines
	offset := 0
	for i, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.Trim(line, " \t\r")) == 0 {
			s.blanks = append(s.blanks, i)
		}
		s.ends = append(s.ends, offset+len(line))
		offset += len(line) + 1
	}
	// The loop records line ends, exclusive of LF.
	return s
}

func (s sourceLines) line(offset int) int {
	return sort.Search(len(s.ends), func(i int) bool { return s.ends[i] >= offset })
}

func (s sourceLines) blankBetween(left, right int) bool {
	i := sort.SearchInts(s.blanks, s.line(left)+1)
	return i < len(s.blanks) && s.blanks[i] < s.line(right)
}
