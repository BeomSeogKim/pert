package syntax

import "testing"

func TestDump(t *testing.T) {
	id := func(s string) *Ident { return &Ident{Name: s} }
	f := &File{Decls: []Decl{
		&FnDecl{Vis: Pub, Name: id("decode"),
			Params: []*Param{{Name: id("src"), Mode: Read, Type: &NamedType{Path: &Path{Segs: []*Ident{id("Bytes")}}}}},
			Body:   &Block{Stmts: []Stmt{&ReturnStmt{Value: &BinaryExpr{Op: "+", X: &Lit{Kind: "int", Text: "1"}, Y: &PathExpr{Path: &Path{Segs: []*Ident{id("a"), id("b")}}}}}}}},
		&ImportDecl{Path: &Path{Segs: []*Ident{id("app"), id("x")}}},
	}}
	want := "(File Decls=[(FnDecl Vis=pub Name=decode Params=[(Param Name=src Mode=read Type=(NamedType Path=Bytes))] " +
		"Body=(Block Stmts=[(ReturnStmt Value=(BinaryExpr Op=+ X=1 Y=(PathExpr Path=a::b)))])) (ImportDecl Path=app::x)])"
	if got := Dump(f); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := Dump(&Block{}); got != "(Block)" {
		t.Errorf("empty block: %s", got)
	}
}
