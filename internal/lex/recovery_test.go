package lex

import (
	"fmt"
	"testing"

	"pert/internal/source"
)

func TestSourceRecovery(t *testing.T) {
	cases := []struct{ src, tokens, diags string }{
		{"\uFEFFfn\r/// x\r\n\t/// y\n", "Kw:fn Doc:/// y EOF:", "LEX.0002,0,3] LEX.0004,5,6]"},
		{"x \xF0\x9F\x92 y \xE2\x82", "Ident:x Ident:y EOF:", "LEX.0001,2,5] LEX.0001,8,10]"},
		{"\xE0\x80\x80\uFFFD", "EOF:", "LEX.0001,0,1] LEX.0001,1,2] LEX.0001,2,3] LEX.0005,3,6]"},
		{"// \x00\xFF\rcomment\r\n/// \x00\nok", "Ident:ok EOF:", "LEX.0003,3,4] LEX.0001,4,5] LEX.0004,5,6] LEX.0003,19,20]"},
		{"éFoo _0 FN fn2 C package", "Ident:Foo Ident:_0 Ident:FN Ident:fn2 Ident:C Ident:package EOF:", "LEX.0005,0,2]"},
	}
	for _, c := range cases {
		if tokens, diags := render(c.src); tokens != c.tokens || diags != c.diags {
			t.Errorf("%q: got %s | %s, want %s | %s", c.src, tokens, diags, c.tokens, c.diags)
		}
	}
}

func TestNumberRecovery(t *testing.T) {
	cases := []struct{ src, tokens, diags string }{
		{"0b1_0u8 0o7_0i8 0xA_Bisize 00_1 1_2.3_4E-5_6f32", "Int:0b1_0u8 Int:0o7_0i8 Int:0xA_Bisize Int:00_1 Float:1_2.3_4E-5_6f32 EOF:", ""},
		{"0x1e+2 .5 1e-2-3", "Int:0x1e P:+ Int:2 P:. Int:5 Float:1e-2 P:- Int:3 EOF:", ""},
		{"1.2.3abc-4", "P:- Int:4 EOF:", "LEX.0006,0,8]"},
		{"1e+_2 x", "Ident:x EOF:", "LEX.0006,0,5]"},
		{"1e-; 0o88 3f32u8", "P:; EOF:", "LEX.0006,0,3] LEX.0006,5,9] LEX.0006,10,16]"},
		{"1__2 0x 1.2i8", "EOF:", "LEX.0006,0,4] LEX.0006,5,7] LEX.0006,8,13]"},
	}
	for _, c := range cases {
		if tokens, diags := render(c.src); tokens != c.tokens || diags != c.diags {
			t.Errorf("%q: got %s | %s, want %s | %s", c.src, tokens, diags, c.tokens, c.diags)
		}
	}
}

func TestQuotedRecovery(t *testing.T) {
	cases := []struct{ src, tokens, diags string }{
		{`'🌱' '\u{10FFFF}' '\0' "//" "\u{0}\r\\"`, `Char:'🌱' Char:'\u{10FFFF}' Char:'\0' Text:"//" Text:"\u{0}\r\\" EOF:`, ""},
		{`"\u{xyz}" x`, "Ident:x EOF:", "LEX.0008,1,8]"},
		{`"\u{}\u{0000000}\u{2" y`, "Ident:y EOF:", "LEX.0008,1,5] LEX.0008,5,16] LEX.0008,16,20]"},
		{"\"\\u{1\t\x00F}\" y", "Ident:y EOF:", "LEX.0007,5,6] LEX.0003,6,7]"},
		{"\"\\q\t\x00 \r\nok", "Ident:ok EOF:", "LEX.0007,0,6] LEX.0008,1,3] LEX.0007,3,4] LEX.0003,4,5]"},
		{"\"a\\\nb", "Ident:b EOF:", "LEX.0007,0,3]"},
		{"\"a\x7fb\" 'a'", "Char:'a' EOF:", "LEX.0007,2,3]"},
	}
	for _, c := range cases {
		if tokens, diags := render(c.src); tokens != c.tokens || diags != c.diags {
			t.Errorf("%q: got %s | %s, want %s | %s", c.src, tokens, diags, c.tokens, c.diags)
		}
	}
}

func TestByteSpans(t *testing.T) {
	f := &source.File{Path: "scalars.pert", Bytes: []byte("\t/// é\r\n'é'")}
	tokens, diags := Lex(f)
	want := []Token{
		{Kind: Doc, Text: "/// é", Span: source.Span{File: f, Start: 1, End: 7}},
		{Kind: Char, Text: "'é'", Span: source.Span{File: f, Start: 9, End: 13}},
		{Kind: EOF, Span: source.Span{File: f, Start: 13, End: 13}},
	}
	if len(diags) != 0 || len(tokens) != len(want) {
		t.Fatalf("got %v | %v, want %v", tokens, diags, want)
	}
	for i, token := range tokens {
		if token != want[i] {
			t.Errorf("token %d: got %+v, want %+v", i, token, want[i])
		}
	}
}

func TestIsIdent(t *testing.T) {
	for s, want := range map[string]bool{
		"x": true, "_0": true, "Foo_9": true, "package": true,
		"": false, "_": false, "fn": false, "true": false, "9a": false, "a-b": false, "é": false,
	} {
		if got := IsIdent(s); got != want {
			t.Errorf("IsIdent(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestScanComments(t *testing.T) {
	f := &source.File{Path: "c.pert", Bytes: []byte("// a\nfn x() {} // b\r\n  /// d\nx /// e\n// \x00bad\n")}
	tokens, comments, diags := Scan(f)
	var got []string
	for _, c := range comments {
		got = append(got, fmt.Sprintf("%s@%d-%d", c.Text, c.Span.Start, c.Span.End))
	}
	if want := "[// a@0-4 // b@15-19 /// e@31-36]"; fmt.Sprint(got) != want {
		t.Errorf("comments %v, want %s", got, want)
	}
	if len(diags) != 1 || tokens[len(tokens)-1].Kind != EOF {
		t.Errorf("tokens %v diags %v", tokens, diags)
	}
}
