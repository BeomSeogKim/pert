package syntax

import (
	"strings"
	"testing"

	"pert/internal/lex"
	"pert/internal/source"
)

func lexed(s string) (*source.File, []lex.Token) {
	f := &source.File{Path: "t.pert", Bytes: []byte(s)}
	toks, ds := lex.Lex(f)
	if len(ds) != 0 {
		panic("lex error in test input: " + s)
	}
	return f, toks
}

func exprResult(s string) string {
	e, ds := ParseExpr(lexed(s))
	if len(ds) > 0 {
		var c []string
		for _, d := range ds {
			c = append(c, d.Code)
		}
		return "ERR " + strings.Join(c, " ")
	}
	return Dump(e)
}

func TestExpr(t *testing.T) {
	cases := []struct{ src, want string }{
		{"a + b * c", "(BinaryExpr Op=+ X=(PathExpr Path=a) Y=(BinaryExpr Op=* X=(PathExpr Path=b) Y=(PathExpr Path=c)))"},
		{"a - b - c", "(BinaryExpr Op=- X=(BinaryExpr Op=- X=(PathExpr Path=a) Y=(PathExpr Path=b)) Y=(PathExpr Path=c))"},
		{"a == b && c || d", "(BinaryExpr Op=|| X=(BinaryExpr Op=&& X=(BinaryExpr Op=== X=(PathExpr Path=a) Y=(PathExpr Path=b)) Y=(PathExpr Path=c)) Y=(PathExpr Path=d))"},
		{"x | y ^ z & 1 << 2", "(BinaryExpr Op=| X=(PathExpr Path=x) Y=(BinaryExpr Op=^ X=(PathExpr Path=y) Y=(BinaryExpr Op=& X=(PathExpr Path=z) Y=(BinaryExpr Op=<< X=1 Y=2))))"},
		{"-x.f[0]?", "(UnaryExpr Op=- X=(TryExpr X=(IndexExpr X=(SelectExpr X=(PathExpr Path=x) Name=f) Index=0)))"},
		{"!~a", "(UnaryExpr Op=! X=(UnaryExpr Op=~ X=(PathExpr Path=a)))"},
		{"f(a, write b.c)", "(CallExpr Fun=(PathExpr Path=f) Args=[(Arg X=(PathExpr Path=a)) (Arg Write=true X=(SelectExpr X=(PathExpr Path=b) Name=c))])"},
		{"f(a,)", "(CallExpr Fun=(PathExpr Path=f) Args=[(Arg X=(PathExpr Path=a))])"},
		{"Point(x: 1, y: 2)", "(CallExpr Fun=(PathExpr Path=Point) Fields=[(FieldInit Name=x Value=1) (FieldInit Name=y Value=2)])"},
		{"Empty()", "(CallExpr Fun=(PathExpr Path=Empty))"},
		{"hot::DecodeError::Truncated", "(PathExpr Path=hot::DecodeError::Truncated)"},
		{"load_be<u32>(src, 0)", "(TypedCallExpr Head=load_be TArgs=[(NamedType Path=u32)] Args=[(Arg X=(PathExpr Path=src)) (Arg X=0)])"},
		{"checked_add(4usize, convert<usize>(n))", "(CallExpr Fun=(PathExpr Path=checked_add) Args=[(Arg X=4usize) (Arg X=(TypedCallExpr Head=convert TArgs=[(NamedType Path=usize)] Args=[(Arg X=(PathExpr Path=n))]))])"},
		{"x < y", "(BinaryExpr Op=< X=(PathExpr Path=x) Y=(PathExpr Path=y))"},
		{"a[..]", "(IndexExpr X=(PathExpr Path=a))"},
		{"[0, 0, 1]", "(ArrayExpr Elems=[0 0 1])"},
		{"[0u8; 4]", "(ArrayExpr Elems=[0u8] Repeat=4)"},
		{"[]", "(ArrayExpr)"},
		{"()", "(UnitExpr)"},
		{"(a)", "(ParenExpr X=(PathExpr Path=a))"},
		{"move(x.y)", "(MoveExpr Place=(SelectExpr X=(PathExpr Path=x) Name=y))"},
		{"sizeof(u32)", "(LayoutExpr Op=sizeof Type=(NamedType Path=u32))"},
		{"offsetof(Point, x)", "(LayoutExpr Op=offsetof Type=(NamedType Path=Point) Field=x)"},
		{"'a'", "'a'"},
		{`"t"`, `"t"`},
		{"true", "true"},
		{"if c { 1 } else { 2 }", "(IfExpr Cond=(PathExpr Path=c) Then=1 Else=2)"},
		{"if a { 1 } else if b { 2 } else { 3 }", "(IfExpr Cond=(PathExpr Path=a) Then=1 Else=(IfExpr Cond=(PathExpr Path=b) Then=2 Else=3))"},
		{"match r { Ok(v) => v, Err(_) => return Err(E::T) }",
			"(MatchExpr Subject=(PathExpr Path=r) Arms=[(ValueArm Pats=[(VariantPat Head=Ok Bindings=[v])] Value=(PathExpr Path=v)) (ValueArm Pats=[(VariantPat Head=Err Bindings=[_])] Value=(ArmReturn Value=(CallExpr Fun=(PathExpr Path=Err) Args=[(Arg X=(PathExpr Path=E::T))])))])"},
		{"match e { A::B | A::C(x, y) => 1, None => break, 1 => continue, -1 => 2, 'c' => 3, false => 4, () => 5, _ => 6, }",
			"(MatchExpr Subject=(PathExpr Path=e) Arms=[(ValueArm Pats=[(VariantPat Head=A::B) (VariantPat Head=A::C Bindings=[x y])] Value=1) (ValueArm Pats=[(VariantPat Head=None)] Value=(ArmBreak)) (ValueArm Pats=[(LitPat Lit=1)] Value=(ArmContinue)) (ValueArm Pats=[(LitPat Neg=true Lit=1)] Value=2) (ValueArm Pats=[(LitPat Lit='c')] Value=3) (ValueArm Pats=[(LitPat Lit=false)] Value=4) (ValueArm Pats=[(UnitPat)] Value=5) (ValueArm Pats=[(WildPat)] Value=6)])"},
		{"a < b < c", "ERR SYN.0003"},
		{"hot::convert<T>(x)", "ERR SYN.0003"},
		{"(a,)", "ERR SYN.0007"},
		{"f(,)", "ERR SYN.0007"},
		{"move(f())", "ERR SYN.0009"},
		{"f(write g())", "ERR SYN.0006"},
		{"match x { y => 1 }", "ERR SYN.0004"},
		{"match x { Some(1) => 1 }", "ERR SYN.0004"},
		{"match x { Some(Some(y)) => 1 }", "ERR SYN.0004"},
		{"match x { E::A(_) | E::B(1) => 1 }", "ERR SYN.0004"},
		{"match x { E::A(_) | E::B(E::C) => 1 }", "ERR SYN.0004"},
		{`match x { "s" => 1 }`, "ERR SYN.0005"},
		{"match x { 1.5 => 1 }", "ERR SYN.0005"},
		{"a +", "ERR SYN.0001"},
		{"a b", "ERR SYN.0001"},
	}
	for _, c := range cases {
		if got := exprResult(c.src); got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.src, got, c.want)
		}
	}
}

func TestType(t *testing.T) {
	cases := []struct{ src, want string }{
		{"u8", "(NamedType Path=u8)"},
		{"Result<View<Bytes> from src, DecodeError>", "(NamedType Path=Result Args=[(NamedType Path=View Args=[(NamedType Path=Bytes)] From=(Origin Name=src)) (NamedType Path=DecodeError)])"},
		{"View<Bytes> from static", "(NamedType Path=View Args=[(NamedType Path=Bytes)] From=(Origin Static=true))"},
		{"Option<Option<u8>>", "(NamedType Path=Option Args=[(NamedType Path=Option Args=[(NamedType Path=u8)])])"},
		{"RawPtr<RawPtr<RawPtr<u8>>>", "(NamedType Path=RawPtr Args=[(NamedType Path=RawPtr Args=[(NamedType Path=RawPtr Args=[(NamedType Path=u8)])])])"},
		{"[u8; 4]", "(ArrayType Elem=(NamedType Path=u8) Len=4)"},
		{"[u8; a >> 1]", "(ArrayType Elem=(NamedType Path=u8) Len=(BinaryExpr Op=>> X=(PathExpr Path=a) Y=1))"},
		{"()", "(UnitType)"},
		{"@noalloc fn(read Bytes) -> u8", "(FnType Kind=noalloc Params=[(TypeParam Mode=read Type=(NamedType Path=Bytes))] Result=(NamedType Path=u8))"},
		{"extern(C) fn(x: i32) -> i32", "(FnType Kind=extern_c Params=[(TypeParam Name=x Type=(NamedType Path=i32))] Result=(NamedType Path=i32))"},
		{"fn()", "(FnType)"},
		{"app::codec::Thing", "(NamedType Path=app::codec::Thing)"},
	}
	for _, c := range cases {
		ty, ds := ParseType(lexed(c.src))
		got := Dump(ty)
		if len(ds) > 0 {
			got = "ERR " + ds[0].Code
		}
		if got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.src, got, c.want)
		}
	}
}

func TestExprSpans(t *testing.T) {
	e, _ := ParseExpr(lexed("a + f(x)"))
	b := e.(*BinaryExpr)
	c := b.Y.(*CallExpr)
	if b.Sp.Start != 0 || b.Sp.End != 8 || c.Sp.Start != 4 || c.Sp.End != 8 {
		t.Errorf("spans: %v %v", b.Sp, c.Sp)
	}
}
