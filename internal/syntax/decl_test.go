package syntax

import (
	"testing"
	"time"

	"pert/internal/lex"
	"pert/internal/source"
)

func TestDeclForms(t *testing.T) {
	cases := []struct{ src, want string }{
		{"", "(File)"},
		{"@a() struct S { }", "(File Decls=[(StructDecl Attrs=[(Attr Name=a HasArgs=true)] Name=S)])"},
		{"enum E { }", "(File Decls=[(EnumDecl Name=E)])"},
		{"fn f() -> () { }", "(File Decls=[(FnDecl Name=f Result=(UnitType) Body=(Block))])"},
		{`extern(C, "m",) fn g(a: i32, b: write i32,);`, `(File Decls=[(ExternDecl ABI=C Lib="m" Name=g Params=[(Param Name=a Type=(NamedType Path=i32)) (Param Name=b Mode=write Type=(NamedType Path=i32))])])`},
		{"pub fn f() { a::split_write(x); a::thread::spawn(s); thread::other(s); }",
			"(File Decls=[(FnDecl Vis=pub Name=f Body=(Block Stmts=[" +
				"(ExprStmt X=(CallExpr Fun=(PathExpr Path=a::split_write) Args=[(Arg X=(PathExpr Path=x))])) " +
				"(ExprStmt X=(CallExpr Fun=(PathExpr Path=a::thread::spawn) Args=[(Arg X=(PathExpr Path=s))])) " +
				"(ExprStmt X=(CallExpr Fun=(PathExpr Path=thread::other) Args=[(Arg X=(PathExpr Path=s))]))]))])"},
		{"fn f() { split_write(write a.b[0], n,) as _, _ { } else { } for _ in v { } }",
			"(File Decls=[(FnDecl Name=f Body=(Block Stmts=[" +
				"(SplitStmt Place=(IndexExpr X=(SelectExpr X=(PathExpr Path=a) Name=b) Index=0) Index=(PathExpr Path=n) A=_ B=_ Body=(Block) Else=(Block)) " +
				"(ForStmt Binding=_ Iter=(PathExpr Path=v) Body=(Block))]))])"},
		{"fn f() { if a { } match b { } c(); }",
			"(File Decls=[(FnDecl Name=f Body=(Block Stmts=[(IfStmt Cond=(PathExpr Path=a) Then=(Block)) (MatchStmt Subject=(PathExpr Path=b)) (ExprStmt X=(CallExpr Fun=(PathExpr Path=c)))]))])"},
	}
	for _, c := range cases {
		file, errs := parseFile(c.src)
		if got := Dump(file); errs != "" || got != c.want {
			t.Errorf("%s\n got  %s %s\n want %s", c.src, got, errs, c.want)
		}
	}
}

func TestDeclDiagnostics(t *testing.T) {
	cases := []struct{ src, want string }{
		{"pub import a::b;", "SYN.0001"},
		{"import a;", "SYN.0001"},
		{"const let: i32 = 1;", "SYN.0002"},
		{"fn f(_: i32) {}", "SYN.0002"},
		{"struct S { true: i32 }", "SYN.0002"},
		{"enum E { _ }", "SYN.0002"},
		{"fn f() { var if = 1; }", "SYN.0002"},
		{"fn f() { for match in v { } }", "SYN.0002"},
		{"fn f() { (a + b) = 1; }", "SYN.0006"},
		{"fn f() { a + b += 1; }", "SYN.0006"},
		{"fn f() { split_write(write g(), 1) as a, b { } else { } }", "SYN.0006"},
		{"fn f() { split_write(write a, 1) as a, b { } }", "SYN.0008"},
		{"fn f() { split_write(write a, 1) as a { } else { } }", "SYN.0008"},
		{"fn f() { thread::spawn(s, w()) as h { } }", "SYN.0008"},
		{"fn f() { thread::spawn(s, w()) as h { } else e { } }", "SYN.0008"},
		{"fn f() { thread::spawn(s, w()) { } else (e) { } }", "SYN.0008"},
		{"fn f() { thread::spawn(s, w(write g())) as h { } else (e) { } }", "SYN.0006"},
		{"fn f() { return split_write(write a, 1); }", "SYN.0008"},
		{"fn f() { g(thread::spawn(s, w())); }", "SYN.0008"},
		{"fn f() { 1 + ; }", "SYN.0001"},
		{"fn f() { if a b }", "SYN.0001"},
		{"fn f() { _ += 1; }", "SYN.0001"},
		// Y24 (VOTE8 J3): float and text literals have no pattern form.
		{"fn f(x: f32) { match x { 1.0f32 => {}, _ => {} } }", "SYN.0005"},
		{"fn f(x: read Text) { match x { \"cat\" => {}, _ => {} } }", "SYN.0005"},
		{"fn f(x: Option<u8>) { match x { Some(1) => {}, _ => {} } }", "SYN.0004"},
		// S38 (VOTE7): a range index is not a place form; it stays a
		// parse error, not TYPE.0028.
		{"fn f() { var a = [1u8, 2u8]; a[0usize..1usize] = [3u8]; }", "SYN.0001"},
		{"const x: i32 = 1", "SYN.0001"},
		{"}", "SYN.0001"},
		{"@a", "SYN.0001"},
	}
	for _, c := range cases {
		if _, errs := parseFile(c.src); errs != c.want {
			t.Errorf("%s: got %q, want %q", c.src, errs, c.want)
		}
	}
}

func TestRecovery(t *testing.T) {
	cases := []struct {
		src   string
		decls int
		stmts int // in the first function
	}{
		{"junk junk fn a() {} fn b() {}", 2, 0},
		{"const x: i32 = 1 fn b() {}", 1, 0},
		{"fn a() { let = 1; f(); g(); } fn b() {}", 2, 2},
		{"fn a() { 1 + ; f(); } fn b() {}", 2, 1},
		{"fn a() { return 1 let x = 2; f(); } fn b() {}", 2, 2},
		{"fn a() { ) f(); g(); } fn b() {}", 2, 1},
	}
	for _, c := range cases {
		file, errs := parseFile(c.src)
		if errs == "" || len(file.Decls) != c.decls {
			t.Errorf("%s: %d decls, errors %q", c.src, len(file.Decls), errs)
			continue
		}
		if len(file.Decls) == 0 {
			continue
		}
		if fn, ok := file.Decls[0].(*FnDecl); ok && c.stmts > 0 && len(fn.Body.Stmts) != c.stmts {
			t.Errorf("%s: %d statements: %s", c.src, len(fn.Body.Stmts), Dump(fn))
		}
	}
}

// FuzzParse checks that file parsing terminates without panicking.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"fn f() { split_write(write a, 1) as x, y { } else { } }",
		"fn f() { thread::spawn(s, w(1)) as h { } else (e) { } }",
		"@a(b = c) pub(package) struct S { x: i32, }", "enum E { A(u8), B = 1 }",
		`extern(C, "x") fn g();`, "import a::b as c;", "fn f() { match x { A => { } } }",
		"fn f() {{{{", "}}}} fn", "@@@ fn f(", "fn f() { for x in 0.. { } }",
		"fn f() { if a { } else", "const", "pub pub fn", "fn f() { let x: = ; }",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		file := &source.File{Path: "f.pert", Bytes: []byte(s)}
		toks, _ := lex.Lex(file)
		done := make(chan struct{})
		go func() {
			Parse(file, toks)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("parse did not terminate on %q", s)
		}
	})
}
