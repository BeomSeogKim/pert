package syntax

import (
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/lex"
)

func TestExpressionForms(t *testing.T) {
	cases := []struct{ src, want string }{
		{"(a < b) == c < d", "ERR SYN.0003"},
		{"a < b && c >= d || e != f", "(BinaryExpr Op=|| X=(BinaryExpr Op=&& X=(BinaryExpr Op=< X=(PathExpr Path=a) Y=(PathExpr Path=b)) Y=(BinaryExpr Op=>= X=(PathExpr Path=c) Y=(PathExpr Path=d))) Y=(BinaryExpr Op=!= X=(PathExpr Path=e) Y=(PathExpr Path=f)))"},
		{"ns::convert < T", "(BinaryExpr Op=< X=(PathExpr Path=ns::convert) Y=(PathExpr Path=T))"},
		{"ns::sizeof(x)", "(CallExpr Fun=(PathExpr Path=ns::sizeof) Args=[(Arg X=(PathExpr Path=x))])"},
		{"alignof(Option<u8>,)", "(LayoutExpr Op=alignof Type=(NamedType Path=Option Args=[(NamedType Path=u8)]))"},
		{"f(write (a).b[..], move((a)[g()],))", "(CallExpr Fun=(PathExpr Path=f) Args=[(Arg Write=true X=(IndexExpr X=(SelectExpr X=(ParenExpr X=(PathExpr Path=a)) Name=b))) (Arg X=(MoveExpr Place=(IndexExpr X=(ParenExpr X=(PathExpr Path=a)) Index=(CallExpr Fun=(PathExpr Path=g)))))])"},
		{"f(write (a?).b)", "ERR SYN.0006"},
		{"f((a, b), (c,))", "ERR SYN.0007 SYN.0007"},
		{"match x { Some(false) => 1, E::A(E::B) => 2, -1.5 => 3 }", "ERR SYN.0004 SYN.0004 SYN.0005"},
		{"if Point(x: 1) { return } else { continue }", "(IfExpr Cond=(CallExpr Fun=(PathExpr Path=Point) Fields=[(FieldInit Name=x Value=1)]) Then=(ArmReturn) Else=(ArmContinue))"},
		{"a +\n/// ignored\n b", "(BinaryExpr Op=+ X=(PathExpr Path=a) Y=(PathExpr Path=b))"},
	}
	for _, c := range cases {
		t.Run(c.src, func(t *testing.T) {
			if got := exprResult(c.src); got != c.want {
				t.Fatalf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestTypeCloserOffsets(t *testing.T) {
	cases := []struct{ src, closer, rest string }{
		{"Option<u8>>", ">>", ">"},
		{"Option<u8>=", ">=", "="},
		{"Option<u8>>=", ">>=", ">="},
		{"Option<Option<u8>>=", ">>=", "="},
		{"Option<fn() -> Option<u8>>=", ">>=", "="},
	}
	for _, c := range cases {
		t.Run(c.src, func(t *testing.T) {
			f, toks := lexed(c.src)
			p := newParser(f, toks)
			ty, ok := p.typ().(*NamedType)
			end := len(c.src) - len(c.rest)
			if !ok || ty.Sp.Start != 0 || ty.Sp.End != end || len(p.diags) != 0 {
				t.Fatalf("parsed type = %#v, diagnostics = %v", ty, p.diags)
			}
			rest := p.token(0)
			if rest.Kind != lex.Punct || rest.Text != c.rest || rest.Span.Start != end || rest.Span.End != len(c.src) {
				t.Fatalf("remainder = %#v", rest)
			}
			if got := toks[len(toks)-2].Text; got != c.closer {
				t.Fatalf("original token = %q, want %q", got, c.closer)
			}
			if fn, ok := ty.Args[0].(*FnType); ok && fn.Sp.End != end-1 {
				t.Fatalf("function span = %v, want end %d", fn.Sp, end-1)
			}
			_, ds := ParseType(f, toks)
			if len(ds) != 1 || ds[0].Code != "SYN.0001" || ds[0].Span != diag.FromSource(rest.Span) {
				t.Fatalf("trailing input diagnostics = %v", ds)
			}
		})
	}
}

func TestTypeLengthOperators(t *testing.T) {
	ty, ds := ParseType(lexed("[u8; convert<Option<u8>>(a) >> 1 >= b]"))
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	n := ty.(*ArrayType).Len.(*BinaryExpr)
	if n.Op != ">=" {
		t.Fatalf("outer operator = %q", n.Op)
	}
	shift := n.X.(*BinaryExpr)
	if shift.Op != ">>" {
		t.Fatalf("inner operator = %q", shift.Op)
	}
	if _, ok := shift.X.(*TypedCallExpr); !ok {
		t.Fatalf("shift operand = %T", shift.X)
	}
}

func TestParserRecovery(t *testing.T) {
	src := "f(a, bad: nested(1, 2), g(3 + , 4), write h(), b)"
	e, ds := ParseExpr(lexed(src))
	if len(ds) != 3 {
		t.Fatalf("diagnostics = %v", ds)
	}
	for i, want := range []struct {
		code   string
		atText string
		width  int
	}{
		{"SYN.0001", ":", 1},
		{"SYN.0001", ", 4", 1},
		{"SYN.0006", "h()", 3},
	} {
		start := strings.Index(src, want.atText)
		span := ds[i].Span.(diag.Span)
		if ds[i].Code != want.code || span.Start != start || span.End != start+want.width {
			t.Errorf("diagnostic %d = %v", i, ds[i])
		}
	}

	args := e.(*CallExpr).Args
	g := args[2].X.(*CallExpr)
	if len(g.Args) != 1 || Dump(g.Args[0].X) != "4" || Dump(args[len(args)-1].X) != "(PathExpr Path=b)" {
		t.Fatalf("recovered args = %s", Dump(e))
	}

	e, ds = ParseExpr(lexed("match x { y => g(1, 2), Some(1) => 2, _ => 3 }"))
	m := e.(*MatchExpr)
	if len(ds) != 2 || len(m.Arms) != 2 || Dump(m.Arms[1].Value) != "3" {
		t.Fatalf("recovered match = %s, diagnostics = %v", Dump(e), ds)
	}
}
