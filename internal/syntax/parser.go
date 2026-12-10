package syntax

import (
	"fmt"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
)

type parser struct {
	f     *source.File
	toks  []lex.Token
	pos   int
	diags []diag.Occurrence
}

func newParser(f *source.File, toks []lex.Token) *parser {
	p := &parser{f: f, toks: make([]lex.Token, 0, len(toks))}
	for _, tok := range toks {
		if tok.Kind != lex.Doc {
			p.toks = append(p.toks, tok)
		}
	}
	if len(p.toks) == 0 || p.toks[len(p.toks)-1].Kind != lex.EOF {
		p.toks = append(p.toks, lex.Token{
			Kind: lex.EOF,
			Span: source.Span{File: f, Start: len(f.Bytes), End: len(f.Bytes)},
		})
	}
	return p
}

func (p *parser) errorf(code string, sp source.Span, format string, args ...any) {
	p.diags = append(p.diags, diag.At(code, diag.Error, sp, fmt.Sprintf(format, args...)))
}

func (p *parser) token(ahead int) lex.Token {
	return p.toks[min(p.pos+ahead, len(p.toks)-1)]
}

func (p *parser) at(text string) bool {
	return p.token(0).Text == text
}

func (p *parser) next() lex.Token {
	tok := p.token(0)
	if tok.Kind != lex.EOF {
		p.pos++
	}
	return tok
}

func (p *parser) eat(text string) bool {
	if !p.at(text) {
		return false
	}
	p.next()
	return true
}

func (p *parser) expect(text string) bool {
	if p.eat(text) {
		return true
	}
	p.unexpected(fmt.Sprintf("%q", text))
	return p.eat(text)
}

func (p *parser) requireEOF() {
	if p.token(0).Kind != lex.EOF {
		p.unexpected("end of file")
	}
}

// SYN.0001
func (p *parser) unexpected(want string) {
	tok := p.token(0)
	if n := len(p.diags); n == 0 || p.diags[n-1].Span != diag.FromSource(tok.Span) {
		if tok.Kind == lex.EOF {
			p.errorf("SYN.0001", tok.Span, "expected %s, found end of file", want)
		} else {
			p.errorf("SYN.0001", tok.Span, "expected %s, found %q", want, tok.Text)
		}
	}
	p.recover()
}

// Leave the separator for the production that owns it.
func (p *parser) recover() {
	var closers []string
	for p.token(0).Kind != lex.EOF {
		switch p.token(0).Text {
		case "(":
			closers = append(closers, ")")
		case "[":
			closers = append(closers, "]")
		case "{":
			closers = append(closers, "}")
		case ")", "]", "}":
			if len(closers) == 0 || closers[len(closers)-1] != p.token(0).Text {
				return
			}
			closers = closers[:len(closers)-1]
		case ",", ";":
			if len(closers) == 0 {
				return
			}
		}
		p.next()
	}
}

// S1
func through(first, last source.Span) source.Span {
	return source.Span{File: first.File, Start: first.Start, End: last.End}
}

func (p *parser) span(first source.Span) source.Span {
	return through(first, p.toks[p.pos-1].Span)
}

func (p *parser) ident() *Ident {
	tok := p.token(0)
	if tok.Kind != lex.Ident {
		p.unexpected("identifier")
		return nil
	}
	p.next()
	return &Ident{Name: tok.Text, Sp: tok.Span}
}

func (p *parser) path() *Path {
	first := p.ident()
	if first == nil {
		return nil
	}
	segs := []*Ident{first}
	for p.eat("::") {
		seg := p.ident()
		if seg == nil {
			return nil
		}
		segs = append(segs, seg)
	}
	return &Path{Segs: segs, Sp: p.span(first.Sp)}
}

// Read a comma-separated list, leaving its final delimiter to the caller.
// The second result reports whether the parser reached that delimiter.
// S34, SYN.0007
func readList[T comparable](p *parser, close string, empty bool, read func() T) ([]T, bool) {
	var list []T
	if p.atListEnd(close, 0) {
		if !empty {
			p.errorf("SYN.0001", p.token(0).Span, "expected a list element")
		}
		return list, true
	}
	if p.at(",") && p.atListEnd(close, 1) {
		p.errorf("SYN.0007", p.next().Span, "comma in an empty list")
		return list, true
	}

	var zero T
	for {
		if item := read(); item != zero {
			list = append(list, item)
		}
		if !p.moreListItems(close) {
			return list, p.atListEnd(close, 0)
		}
	}
}

func (p *parser) moreListItems(close string) bool {
	if !p.at(",") && !p.atListEnd(close, 0) {
		p.unexpected(fmt.Sprintf("',' or %q", close))
	}
	return p.eat(",") && !p.atListEnd(close, 0)
}

func (p *parser) atListEnd(close string, ahead int) bool {
	text := p.token(ahead).Text
	return text == close || close == ">" && isTypeCloser(text)
}

func literal(tok lex.Token) *Lit {
	var kind string
	switch tok.Kind {
	case lex.Int:
		kind = "int"
	case lex.Float:
		kind = "float"
	case lex.Char:
		kind = "char"
	case lex.Text:
		kind = "text"
	case lex.Keyword:
		if tok.Text == "true" || tok.Text == "false" {
			kind = "bool"
		}
	}
	if kind == "" {
		return nil
	}
	return &Lit{Kind: kind, Text: tok.Text, Sp: tok.Span}
}
