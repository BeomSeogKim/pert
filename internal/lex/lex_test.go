package lex

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/source"
)

var kindName = map[Kind]string{EOF: "EOF", Ident: "Ident", Underscore: "_",
	Keyword: "Kw", Int: "Int", Float: "Float", Char: "Char", Text: "Text",
	Punct: "P", Doc: "Doc"}

func render(src string) (string, string) {
	toks, ds := Lex(&source.File{Path: "t.pert", Bytes: []byte(src)})
	var a, b []string
	for _, t := range toks {
		a = append(a, kindName[t.Kind]+":"+t.Text)
	}
	for _, d := range ds {
		sp := d.Span.(interface{ MarshalJSON() ([]byte, error) })
		j, _ := sp.MarshalJSON()
		b = append(b, d.Code+string(j)[len(`["t.pert"`):])
	}
	return strings.Join(a, " "), strings.Join(b, " ")
}

func TestTokens(t *testing.T) {
	cases := []struct{ src, toks string }{
		{"fn decode(src: read Bytes) -> u8 {}",
			"Kw:fn Ident:decode P:( Ident:src P:: Kw:read Ident:Bytes P:) P:-> Ident:u8 P:{ P:} EOF:"},
		{"a::b x..=y _ _x", "Ident:a P::: Ident:b Ident:x P:.. P:= Ident:y _:_ Ident:_x EOF:"},
		{"<<= >>= && || |= => == != <= >= .. . ? ~ @ % ^ !",
			"P:<<= P:>>= P:&& P:|| P:|= P:=> P:== P:!= P:<= P:>= P:.. P:. P:? P:~ P:@ P:% P:^ P:! EOF:"},
		{"1..2 1.f -1 4usize 1_000u64 0xFF 0b1010 0o17",
			"Int:1 P:.. Int:2 Int:1 P:. Ident:f P:- Int:1 Int:4usize Int:1_000u64 Int:0xFF Int:0b1010 Int:0o17 EOF:"},
		{"1.5 1.5e-3f32 1e10 2f64 3.0E+2", "Float:1.5 Float:1.5e-3f32 Float:1e10 Float:2f64 Float:3.0E+2 EOF:"},
		{`'a' '\n' '\u{1F600}' '\'' "x\ty\"" "é"`,
			`Char:'a' Char:'\n' Char:'\u{1F600}' Char:'\'' Text:"x\ty\"" Text:"é" EOF:`},
		{"true false match enum", "Kw:true Kw:false Kw:match Kw:enum EOF:"},
		{"a // c\n  /// doc\r\nb /// not doc\nc", "Ident:a Doc:/// doc Ident:b Ident:c EOF:"},
	}
	for _, c := range cases {
		toks, ds := render(c.src)
		if toks != c.toks || ds != "" {
			t.Errorf("%q:\n got  %s | %s\n want %s", c.src, toks, ds, c.toks)
		}
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ src, diags string }{
		{"\xEF\xBB\xBFfn", "LEX.0002,0,3]"},
		{"a\x00b", "LEX.0003,1,2]"},
		{"a\rb", "LEX.0004,1,2]"},
		{"a\xFFb", "LEX.0001,1,2]"},
		{"a $ b", "LEX.0005,2,3]"},
		{"12abc x", "LEX.0006,0,5]"},
		{"0b102", "LEX.0006,0,5]"},
		{"0x_FF", "LEX.0006,0,5]"},
		{"1_ x", "LEX.0006,0,2]"},
		{"5u7", "LEX.0006,0,3]"},
		{`"abc` + "\nx", "LEX.0007,0,4]"},
		{"\"a\tb\"", "LEX.0007,2,3]"},
		{`'\q'`, "LEX.0008,1,3]"},
		{`"\u{D800}"`, "LEX.0008,1,9]"},
		{`"\u{110000}"`, "LEX.0008,1,11]"},
		{`'\u{DFFF}'`, "LEX.0008,1,9]"},
		{`'\u{110000}'`, "LEX.0008,1,11]"},
		{`'ab'`, "LEX.0009,0,4]"},
		{`''`, "LEX.0009,0,2]"},
	}
	for _, c := range cases {
		_, ds := render(c.src)
		if ds != c.diags {
			t.Errorf("%q: got %s, want %s", c.src, ds, c.diags)
		}
	}
}

func TestSpansAndRecovery(t *testing.T) {
	toks, ds := Lex(&source.File{Path: "t.pert", Bytes: []byte("fn x $ y")})
	if len(ds) != 1 {
		t.Fatalf("diags: %v", ds)
	}
	got := ""
	for _, tk := range toks {
		got += fmt.Sprintf("%s[%d,%d] ", tk.Text, tk.Span.Start, tk.Span.End)
	}
	if got != "fn[0,2] x[3,4] y[7,8] [8,8] " {
		t.Errorf("got %s", got)
	}
}
