// Package lex tokenizes Pert source (S1, S2, S6, Y1–Y4, Y6).
package lex

import (
	"sort"
	"strings"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/source"
)

type Kind int

const (
	EOF        Kind = iota
	Ident           // S2 identifier, not reserved, not bare "_"
	Underscore      // a bare "_"
	Keyword         // a reserved word of chapter 02, true and false included
	Int             // integer literal, suffix included
	Float           // float literal, suffix included
	Char            // character literal, quotes included
	Text            // text literal, quotes included
	Punct           // punctuation of chapter 02
	Doc             // one documentation line (Y2): from "///" to the line end, LF/CRLF excluded
	Comment         // one ordinary line comment, from "//" to the line end; only Scan returns it
)

type Token struct {
	Kind Kind
	Text string      // the exact source spelling of the token
	Span source.Span // half-open byte offsets (S1)
}

type lexer struct {
	file     *source.File
	text     string
	pos      int
	tokens   []Token
	comments []Token
	diags    []diag.Occurrence
}

// Lex returns the tokens of f, always ending with one EOF token whose span
// is [len, len], and the lexical diagnostics in increasing offset order.
func Lex(f *source.File) ([]Token, []diag.Occurrence) {
	tokens, _, diags := Scan(f)
	return tokens, diags
}

// Scan is Lex that also returns the ordinary comments, in source order, for
// the formatter (M21, M22). A comment containing a source error is dropped.
func Scan(f *source.File) (tokens, comments []Token, diags []diag.Occurrence) {
	l := lexer{file: f, text: string(f.Bytes)}
	indent := true
	for l.pos < len(l.text) {
		start := l.pos
		b := l.text[start]
		if width := l.newlineWidth(); width != 0 {
			l.pos += width
			indent = true
			continue
		}
		if b == ' ' || b == '\t' {
			l.pos++
			continue
		}

		switch {
		case l.skipSourceError():
		case strings.HasPrefix(l.text[start:], "//"):
			l.comment(indent && strings.HasPrefix(l.text[start:], "///"))
		case identStart(b):
			l.word()
		case decimalDigit(b):
			l.number()
		case b == '\'' || b == '"':
			l.quoted(b)
		case l.punctuation():
		default:
			l.pos += l.scalarWidth()
			l.error("LEX.0005", start, "This character starts no token.")
		}
		indent = false
	}
	l.emit(EOF, l.pos)
	// An unterminated literal can start before an error in its body (Y6).
	sort.SliceStable(l.diags, func(i, j int) bool {
		return l.diags[i].Span.(diag.Span).Start < l.diags[j].Span.(diag.Span).Start
	})
	return l.tokens, l.comments, l.diags
}

func (l *lexer) byteAt(pos int) byte {
	if pos == len(l.text) {
		return 0
	}
	return l.text[pos]
}

func (l *lexer) scalarWidth() int {
	_, width := utf8.DecodeRuneInString(l.text[l.pos:])
	return width
}

// newlineWidth treats CRLF as one line ending (S1, Y2).
func (l *lexer) newlineWidth() int {
	switch l.byteAt(l.pos) {
	case '\n':
		return 1
	case '\r':
		if l.byteAt(l.pos+1) == '\n' {
			return 2
		}
	}
	return 0
}

func (l *lexer) lineEnd() bool {
	return l.pos == len(l.text) || l.newlineWidth() != 0
}

func (l *lexer) span(start int) source.Span {
	return source.Span{File: l.file, Start: start, End: l.pos}
}

func (l *lexer) emit(kind Kind, start int) {
	l.tokens = append(l.tokens, Token{Kind: kind, Text: l.text[start:l.pos], Span: l.span(start)})
}

func (l *lexer) error(code string, start int, message string) {
	l.diags = append(l.diags, diag.At(code, diag.Error, l.span(start), message))
}

// skipSourceError validates source bytes even in comments and literals (S1, Y1).
func (l *lexer) skipSourceError() bool {
	start := l.pos
	rest := l.text[start:]
	switch {
	case rest[0] == 0:
		l.pos++
		l.error("LEX.0003", start, "Source contains a raw NUL byte.")
	case rest[0] == '\r' && l.byteAt(start+1) != '\n':
		l.pos++
		l.error("LEX.0004", start, "Source contains an isolated carriage return.")
	case start == 0 && strings.HasPrefix(rest, "\uFEFF"):
		l.pos += len("\uFEFF")
		l.error("LEX.0002", start, "Source begins with a UTF-8 byte order mark.")
	case rest[0] >= utf8.RuneSelf && l.scalarWidth() == 1:
		// Stop before the byte that makes the incomplete prefix impossible.
		width := 1
		for width < len(rest) && !utf8.FullRuneInString(rest[:width+1]) {
			width++
		}
		l.pos += width
		l.error("LEX.0001", start, "Source contains invalid UTF-8.")
	default:
		return false
	}
	return true
}

// comment validates the discarded bytes and retains eligible, valid docs (S6, Y2).
func (l *lexer) comment(doc bool) {
	start, before := l.pos, len(l.diags)
	l.pos += 2
	for !l.lineEnd() {
		if !l.skipSourceError() {
			l.pos += l.scalarWidth()
		}
	}
	if len(l.diags) != before {
		return
	}
	if doc {
		l.emit(Doc, start)
		return
	}
	l.comments = append(l.comments, Token{Kind: Comment, Text: l.text[start:l.pos], Span: l.span(start)})
}

func identStart(b byte) bool {
	return b == '_' || 'A' <= b && b <= 'Z' || 'a' <= b && b <= 'z'
}

func identContinue(b byte) bool {
	return identStart(b) || decimalDigit(b)
}

// word consumes a complete, case-sensitive identifier before classifying it (S2, Y1).
func (l *lexer) word() {
	start := l.pos
	l.pos++
	for identContinue(l.byteAt(l.pos)) {
		l.pos++
	}
	switch w := l.text[start:l.pos]; {
	case w == "_":
		l.emit(Underscore, start)
	case Reserved(w):
		l.emit(Keyword, start)
	default:
		l.emit(Ident, start)
	}
}

var reserved = map[string]bool{
	"as": true, "break": true, "const": true, "continue": true, "else": true,
	"enum": true, "extern": true, "false": true, "fn": true, "for": true,
	"if": true, "import": true, "in": true, "let": true, "match": true,
	"move": true, "pub": true, "read": true, "return": true, "static": true,
	"struct": true, "true": true, "var": true, "while": true, "write": true,
}

// Reserved reports whether w is a reserved word of chapter 02.
func Reserved(w string) bool {
	return reserved[w]
}

// ReservedWords returns the reserved words of chapter 02, sorted.
func ReservedWords() []string {
	words := make([]string, 0, len(reserved))
	for w := range reserved {
		words = append(words, w)
	}
	sort.Strings(words)
	return words
}

// IsIdent reports whether s is an identifier under S2: it matches
// [A-Za-z_][A-Za-z0-9_]*, is not reserved and is not a bare "_".
func IsIdent(s string) bool {
	if s == "" || s == "_" || reserved[s] || !identStart(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if !identContinue(s[i]) {
			return false
		}
	}
	return true
}

// punctuation prefers the longest match, including at type closers (Y1, S36).
func (l *lexer) punctuation() bool {
	start := l.pos
	for end := min(start+3, len(l.text)); end > start; end-- {
		switch l.text[start:end] {
		case "(", ")", "[", "]", "{", "}", ",", ";", ":", "::", ".", "..", "@", "->", "=>", "?",
			"=", "!", "~", "+", "-", "*", "/", "%", "<<", ">>", "&", "^", "|", "==", "!=", "<", "<=",
			">", ">=", "&&", "||", "+=", "-=", "*=", "/=", "%=", "<<=", ">>=", "&=", "^=", "|=":
			l.pos = end
			l.emit(Punct, start)
			return true
		}
	}
	return false
}
