package syntax

import (
	"os"
	"strings"
	"testing"

	"pert/internal/lex"
	"pert/internal/source"
)

func parseFile(s string) (*File, string) {
	f := &source.File{Path: "t.pert", Bytes: []byte(s)}
	toks, lds := lex.Lex(f)
	if len(lds) != 0 {
		panic("lex error in test input: " + s)
	}
	file, ds := Parse(f, toks)
	var c []string
	for _, d := range ds {
		c = append(c, d.Code)
	}
	return file, strings.Join(c, " ")
}

func TestDecls(t *testing.T) {
	cases := []struct{ src, want string }{
		{"import app::codec::hot;", "(File Decls=[(ImportDecl Path=app::codec::hot)])"},
		{"import a::b as c;", "(File Decls=[(ImportDecl Path=a::b Alias=c)])"},
		{"pub enum DecodeError { Truncated, Oversized }", "(File Decls=[(EnumDecl Vis=pub Name=DecodeError Variants=[(Variant Name=Truncated) (Variant Name=Oversized)])])"},
		{"enum E { A(u8, u16), B = 3, }", "(File Decls=[(EnumDecl Name=E Variants=[(Variant Name=A Payload=[(NamedType Path=u8) (NamedType Path=u16)]) (Variant Name=B Discr=3)])])"},
		{"pub(package) struct P { pub x: i32, y: i32, }", "(File Decls=[(StructDecl Vis=pub(package) Name=P Fields=[(Field Vis=pub Name=x Type=(NamedType Path=i32)) (Field Name=y Type=(NamedType Path=i32))])])"},
		{"const n: usize = false;", "(File Decls=[(ConstDecl Name=n Type=(NamedType Path=usize) Value=false)])"},
		{`extern(C, "libc") fn puts(s: RawPtr<u8>) -> i32;`, `(File Decls=[(ExternDecl ABI=C Lib="libc" Name=puts Params=[(Param Name=s Type=(NamedType Path=RawPtr Args=[(NamedType Path=u8)]))] Result=(NamedType Path=i32))])`},
		{"@noalloc\n@export(\"record_decode\")\nfn f(src: read Bytes) -> u8 { return 0u8; }",
			`(File Decls=[(FnDecl Attrs=[(Attr Name=noalloc) (Attr Name=export HasArgs=true Args=[(AttrArg Value="record_decode")])] Name=f Params=[(Param Name=src Mode=read Type=(NamedType Path=Bytes))] Result=(NamedType Path=u8) Body=(Block Stmts=[(ReturnStmt Value=0u8)]))])`},
		{"@test(trap = index_out_of_bounds)\nfn bad() { let a: [u8; 1] = [42]; _ = a[1usize]; }",
			"(File Decls=[(FnDecl Attrs=[(Attr Name=test HasArgs=true Args=[(AttrArg Key=trap Value=(PathExpr Path=index_out_of_bounds))])] Name=bad Body=(Block Stmts=[(LetStmt Name=a Type=(ArrayType Elem=(NamedType Path=u8) Len=1) Value=(ArrayExpr Elems=[42])) (DiscardStmt Value=(IndexExpr X=(PathExpr Path=a) Index=1usize))]))])"},
	}
	for _, c := range cases {
		file, errs := parseFile(c.src)
		if got := Dump(file); errs != "" || got != c.want {
			t.Errorf("%s\n got  %s %s\n want %s", c.src, got, errs, c.want)
		}
	}
}

func TestStmts(t *testing.T) {
	src := "fn f() { var i = 0; i += 1; x.y = 2; if a { b(); } else if c { } else { } " +
		"while i < 3 { break; } for b in v { continue; } for i in 0..n { } " +
		"match e { A::B => { }, _ => { } } - 1; " +
		"split_write(write buf, mid) as left, right { } else { } " +
		"thread::spawn(s, work(write a, 1)) as h { } else (e) { } return; }"
	want := "(File Decls=[(FnDecl Name=f Body=(Block Stmts=[" +
		"(LetStmt Var=true Name=i Value=0) " +
		"(AssignStmt Op=+= Target=(PathExpr Path=i) Value=1) " +
		"(AssignStmt Op== Target=(SelectExpr X=(PathExpr Path=x) Name=y) Value=2) " +
		"(IfStmt Cond=(PathExpr Path=a) Then=(Block Stmts=[(ExprStmt X=(CallExpr Fun=(PathExpr Path=b)))]) Else=(IfStmt Cond=(PathExpr Path=c) Then=(Block) Else=(Block))) " +
		"(WhileStmt Cond=(BinaryExpr Op=< X=(PathExpr Path=i) Y=3) Body=(Block Stmts=[(BreakStmt)])) " +
		"(ForStmt Binding=b Iter=(PathExpr Path=v) Body=(Block Stmts=[(ContinueStmt)])) " +
		"(ForStmt Binding=i Iter=0 End=(PathExpr Path=n) Body=(Block)) " +
		"(MatchStmt Subject=(PathExpr Path=e) Arms=[(StmtArm Pats=[(VariantPat Head=A::B)] Body=(Block)) (StmtArm Pats=[(WildPat)] Body=(Block))]) " +
		"(ExprStmt X=(UnaryExpr Op=- X=1)) " +
		"(SplitStmt Place=(PathExpr Path=buf) Index=(PathExpr Path=mid) A=left B=right Body=(Block) Else=(Block)) " +
		"(SpawnStmt Scope=(PathExpr Path=s) Fn=work Args=[(Arg Write=true X=(PathExpr Path=a)) (Arg X=1)] Handle=h Body=(Block) ErrBind=e Else=(Block)) " +
		"(ReturnStmt)]))])"
	file, errs := parseFile(src)
	if got := Dump(file); errs != "" || got != want {
		t.Errorf("got  %s %s\nwant %s", got, errs, want)
	}
}

func TestDeclErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"fn match() {}", "SYN.0002"},
		{"fn f() { let _ = 1; }", "SYN.0002"},
		{"fn f() { g() = 1; }", "SYN.0006"},
		{"fn f() { split_write(write a, 1) { } }", "SYN.0008"},
		{"fn f() { let x = thread::spawn(s, w()); }", "SYN.0008"},
		{"fn f() { return 1 }", "SYN.0001"},
		{"struct S { x: i32 y: i32 }", "SYN.0001"},
		{"fn f() {", "SYN.0001"},
	}
	for _, c := range cases {
		if _, errs := parseFile(c.src); errs != c.want {
			t.Errorf("%s: got %q, want %q", c.src, errs, c.want)
		}
	}
	file, errs := parseFile("fn a() { let = 1; } fn b() {}")
	if errs != "SYN.0001" || len(file.Decls) != 2 {
		t.Errorf("recovery: %s %s", Dump(file), errs)
	}
}

func TestMilestoneModules(t *testing.T) {
	for name, decls := range map[string]int{"hot.pert": 6, "abi.pert": 2} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		file, errs := parseFile(string(b))
		if errs != "" || len(file.Decls) != decls {
			t.Errorf("%s: %d decls, errors %q", name, len(file.Decls), errs)
		}
	}
}
