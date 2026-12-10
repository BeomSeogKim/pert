package policy

import (
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

func TestSchemaVersionSpelling(t *testing.T) {
	for _, version := range []string{"1.0e0", "1.0f64", "1.0_0", "1 . 0"} {
		f, codes := parse("schema " + version + ";")
		if f != nil || codes != "RULE.0012" {
			t.Errorf("%q: tree %v, diagnostics %q", version, f, codes)
		}
	}
	f, codes := parse("schema 01.00;")
	if f == nil || codes != "" || f.Schema.Kind != "float" || f.Schema.Text != "01.00" {
		t.Fatalf("zero-padded version: tree %v, diagnostics %q", f, codes)
	}
	src := "schema " + strings.Repeat("9", 100) + ".0;"
	f, codes = parse(src)
	if f != nil || codes != "RULE.0011" {
		t.Errorf("large version: tree %v, diagnostics %q", f, codes)
	}
}

func TestPolicyWordsInIdentifierPositions(t *testing.T) {
	items := []struct{ text, want string }{
		{`select where = whatever where under == exists::in and true in {pub, fn::not,};`,
			`(Selector ID=where Relation=whatever Where=(BinaryPred Op=and X=(EqPred Field=under Value=exists::in) Y=(InPred Field=true Values=[pub fn::not])))`},
		{`select not = Decl where not in {because};`,
			`(Selector ID=not Relation=Decl Where=(InPred Field=not Values=[because]))`},
		{`exempt exempt::at at call app::fn -> unknown::in because "x";`,
			`(Exemption Rule=exempt::at Site=(Site Head=call Owner=app::fn To=unknown::in) Because="x")`},
		{`exempt rule at trust app::fn new_kind {pub, in} because "x";`,
			`(Exemption Rule=rule Site=(Site Head=trust Owner=app::fn Kind=new_kind HasAuth=true Authority=[pub in]) Because="x")`},
	}
	for _, item := range items {
		f, codes := parse("schema 1.0; " + item.text)
		if f == nil || codes != "" || len(f.Items) != 1 {
			t.Errorf("%s: tree %v, diagnostics %q", item.text, f, codes)
			continue
		}
		if got := syntax.Dump(f.Items[0]); got != item.want {
			t.Errorf("%s: got %s, want %s", item.text, got, item.want)
		}
	}
}

func TestPolicySpans(t *testing.T) {
	const ruleText = `rule r every fn must not (a or b and under(to, app::codec)) because "한\n" repair "fix";`
	const exemptionText = `exempt app::r at param app::fn 02 because "ok";`
	src := "/// introductory comment\nschema 1.0;\n" + ruleText + "\n" + exemptionText + "\n"
	file := &source.File{Path: "p.rules", Bytes: []byte(src)}
	tree, ds := Parse(file)
	if tree == nil || len(ds) != 0 || len(tree.Items) != 2 {
		t.Fatalf("tree %v, diagnostics %v", tree, ds)
	}
	rule := tree.Items[0].(*Rule)
	not := rule.Must.(*NotPred)
	group := not.X.(*ParenPred)
	or := group.X.(*BinaryPred)
	and := or.Y.(*BinaryPred)
	under := and.Y.(*UnderPred)
	ex := tree.Items[1].(*Exemption)
	for _, check := range []struct {
		span source.Span
		want string
	}{
		{tree.Sp, src},
		{tree.Schema.Sp, "1.0"},
		{rule.Sp, ruleText},
		{not.Sp, "not (a or b and under(to, app::codec))"},
		{group.Sp, "(a or b and under(to, app::codec))"},
		{or.Sp, "a or b and under(to, app::codec)"},
		{and.Sp, "b and under(to, app::codec)"},
		{under.Sp, "under(to, app::codec)"},
		{under.Path.Sp, "app::codec"},
		{under.Path.Segs[1].Sp, "codec"},
		{rule.Because.Sp, `"한\n"`},
		{ex.Sp, exemptionText},
		{ex.Site.Sp, "param app::fn 02"},
		{ex.Site.Index.Sp, "02"},
	} {
		if check.span.File != file {
			t.Errorf("span for %q points to a different file", check.want)
		}
		if got := src[check.span.Start:check.span.End]; got != check.want {
			t.Errorf("span text %q, want %q", got, check.want)
		}
	}
	if rule.Because.Kind != "text" || rule.Because.Text != `"한\n"` ||
		ex.Site.Index.Kind != "int" || ex.Site.Index.Text != "02" {
		t.Errorf("literal spellings or kinds: %v, %v", rule.Because, ex.Site.Index)
	}
}

func TestPolicyRecoveryAndLexDiagnostics(t *testing.T) {
	src := `schema 1.0; select a = ( x ; select b = Decl;
exempt r at trust app::f k {A, } because "x";
exempt r at param app::f 0x2 because "x";
exempt r at decl app::f because 9;
rule r every b must true because "unfinished`
	file := &source.File{Path: "p.rules", Bytes: []byte(src)}
	tree, ds := Parse(file)
	if tree == nil || len(tree.Items) != 1 || tree.Items[0].(*Selector).ID.Name != "b" {
		t.Fatalf("recovered tree %v", tree)
	}
	want := []struct {
		code, at string
	}{
		{"RULE.0012", "( x"},
		{"RULE.0010", "} because"},
		{"RULE.0010", "0x2"},
		{"RULE.0012", "9;"},
		{"LEX.0007", `"unfinished`},
		{"RULE.0012", ""},
	}
	if len(ds) != len(want) {
		t.Fatalf("diagnostics %v", ds)
	}
	for i, w := range want {
		offset := len(src)
		if w.at != "" {
			offset = strings.Index(src, w.at)
		}
		if got := ds[i].Span.(diag.Span).Start; ds[i].Code != w.code || got != offset {
			t.Errorf("diagnostic %d: %s at %d, want %s at %d", i, ds[i].Code, got, w.code, offset)
		}
	}
	_, lexical := lex.Lex(file)
	if !reflect.DeepEqual(lexical, ds[4:5]) {
		t.Errorf("lexical diagnostics changed: %v, want %v", ds[4:5], lexical)
	}
}
