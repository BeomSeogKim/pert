package policy

import (
	"sort"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
)

func parse(s string) (*File, string) {
	f, ds := Parse(&source.File{Path: "app/rules/decoder.rules", Bytes: []byte(s)})
	var c []string
	for _, d := range ds {
		c = append(c, d.Code)
	}
	sort.Strings(c)
	return f, strings.Join(c, " ")
}

const milestone = `schema 1.0;

select codec   = Module where under(app::codec);
select api     = Decl where kind == fn and visibility == pub
                        and under(app::codec);
select outside = Module where not under(app::os);

rule layers every codec must not exists(imports, under(to, app::os))
    because "Keep the decoder independent of the C adapter";

rule hot every api must exists(contract,
        declared and status in {verified, trust_dependent})
    because "Bound decoder allocations";

rule trust every outside must not exists(sites, true)
    because "Keep trusted sites in the C adapter";
`

func TestGivenMilestone(t *testing.T) {
	f, c := parse(milestone)
	if c != "" || f == nil {
		t.Fatalf("diagnostics %q", c)
	}
	want := []string{
		`(Selector ID=codec Relation=Module Where=(UnderPred Path=app::codec))`,
		`(Selector ID=api Relation=Decl Where=(BinaryPred Op=and X=(BinaryPred Op=and X=(EqPred Field=kind Value=fn) Y=(EqPred Field=visibility Value=pub)) Y=(UnderPred Path=app::codec)))`,
		`(Selector ID=outside Relation=Module Where=(NotPred X=(UnderPred Path=app::os)))`,
		`(Rule ID=layers Every=codec Must=(NotPred X=(ExistsPred Edge=imports P=(UnderPred Field=to Path=app::os))) Because="Keep the decoder independent of the C adapter")`,
		`(Rule ID=hot Every=api Must=(ExistsPred Edge=contract P=(BinaryPred Op=and X=(FieldPred Field=declared) Y=(InPred Field=status Values=[verified trust_dependent]))) Because="Bound decoder allocations")`,
		`(Rule ID=trust Every=outside Must=(NotPred X=(ExistsPred Edge=sites P=(TruePred))) Because="Keep trusted sites in the C adapter")`,
	}
	if f.Schema == nil || f.Schema.Text != "1.0" || len(f.Items) != len(want) {
		t.Fatalf("got %s", syntax.Dump(f))
	}
	for i, w := range want {
		if got := syntax.Dump(f.Items[i]); got != w {
			t.Errorf("item %d:\ngot  %s\nwant %s", i, got, w)
		}
	}
	r := f.Items[4].(*Rule)
	if got := milestone[r.Sp.Start:r.Sp.End]; !strings.HasPrefix(got, "rule hot every") ||
		!strings.HasSuffix(got, `"Bound decoder allocations";`) {
		t.Errorf("rule span %q", got)
	}
	if f.Sp.Start != 0 || f.Sp.End != len(milestone) {
		t.Errorf("file span %v", f.Sp)
	}
}

func TestGivenForms(t *testing.T) {
	cases := []struct{ src, want string }{
		{`select a = Module where under(app::x) optional;`,
			`(Selector ID=a Relation=Module Where=(UnderPred Path=app::x) Optional=true)`},
		{`select a = Decl;`, `(Selector ID=a Relation=Decl)`},
		{`rule r exemptible every a must in_selector(b) or not (true and x) because "b" repair "r";`,
			`(Rule ID=r Exemptible=true Every=a Must=(BinaryPred Op=or X=(InSelectorPred ID=b) Y=(NotPred X=(ParenPred X=(BinaryPred Op=and X=(TruePred) Y=(FieldPred Field=x))))) Because="b" Repair="r")`},
		{`rule r every a must a or b or c and d because "x";`,
			`(Rule ID=r Every=a Must=(BinaryPred Op=or X=(BinaryPred Op=or X=(FieldPred Field=a) Y=(FieldPred Field=b)) Y=(BinaryPred Op=and X=(FieldPred Field=c) Y=(FieldPred Field=d))) Because="x")`},
		{`rule r every a must not exists(calls, to == app::process::exit) because "x";`,
			`(Rule ID=r Every=a Must=(NotPred X=(ExistsPred Edge=calls P=(EqPred Field=to Value=app::process::exit))) Because="x")`},
		{`rule r every a must s in {x,} because "x";`,
			`(Rule ID=r Every=a Must=(InPred Field=s Values=[x]) Because="x")`},
		{`exempt app::trust at trust app::os::abi::decode_c foreign_call {Stdout} because "x";`,
			`(Exemption Rule=app::trust Site=(Site Head=trust Owner=app::os::abi::decode_c Kind=foreign_call HasAuth=true Authority=[Stdout]) Because="x")`},
		{`exempt t at trust app::f unchecked_op {} because "x";`,
			`(Exemption Rule=t Site=(Site Head=trust Owner=app::f Kind=unchecked_op HasAuth=true) Because="x")`},
		{`exempt t at trust app::f trusted_fn because "x";`,
			`(Exemption Rule=t Site=(Site Head=trust Owner=app::f Kind=trusted_fn) Because="x")`},
		{`exempt layers at call app::a::f -> unknown because "y";`,
			`(Exemption Rule=layers Site=(Site Head=call Owner=app::a::f ToUnknown=true) Because="y")`},
		{`exempt layers at call app::a::f -> app::b::g because "y";`,
			`(Exemption Rule=layers Site=(Site Head=call Owner=app::a::f To=app::b::g) Because="y")`},
		{`exempt layers at import app::x -> app::y because "y";`,
			`(Exemption Rule=layers Site=(Site Head=import Owner=app::x To=app::y) Because="y")`},
		{`exempt p at param app::a::f 2 because "z";`,
			`(Exemption Rule=p Site=(Site Head=param Owner=app::a::f Index=2) Because="z")`},
		{`exempt p at contract app::f because "z";`,
			`(Exemption Rule=p Site=(Site Head=contract Owner=app::f) Because="z")`},
		{`exempt p at decl app::f because "z";`,
			`(Exemption Rule=p Site=(Site Head=decl Owner=app::f) Because="z")`},
		{`exempt p at module app::m because "z";`,
			`(Exemption Rule=p Site=(Site Head=module Owner=app::m) Because="z")`},
	}
	for _, c := range cases {
		f, codes := parse("schema 1.0;\n// comment\n/// doc\n" + c.src)
		if codes != "" || f == nil || len(f.Items) != 1 {
			t.Errorf("%s: %q", c.src, codes)
			continue
		}
		if got := syntax.Dump(f.Items[0]); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", c.src, got, c.want)
		}
	}
}

func TestGivenErrors(t *testing.T) {
	cases := []struct {
		src   string
		codes string
		items int // -1: Parse returns nil
	}{
		{`schema 2.0; select a = Decl;`, "RULE.0011", -1},
		{`schema 1.00; select a = Decl;`, "", 1},
		{`schema 1.1;`, "RULE.0011", -1},
		{`select a = Module;`, "RULE.0012", -1},
		{`schema 1;`, "RULE.0012", -1},
		{`schema 1.0`, "RULE.0012", -1},
		{`schema 1.0; select a = Module where ;`, "RULE.0012", 0},
		{`schema 1.0; select a = ; rule r every a must true because "x"; select b = Decl where kind == ;`, "RULE.0012 RULE.0012", 1},
		{`schema 1.0; select a = Module where kind in {};`, "RULE.0012", 0},
		{`schema 1.0; select a = Module where x != y;`, "RULE.0012", 0},
		{`schema 1.0; select a = Module where kind == 'c';`, "RULE.0012", 0},
		{`schema 1.0; select a = Module where (x;`, "RULE.0012", 0},
		{`schema 1.0; rule r every a must true;`, "RULE.0012", 0},
		{`schema 1.0; exempt r at banana x because "a";`, "RULE.0010", 0},
		{`schema 1.0; exempt r at param app::f x because "a"; select a = Decl;`, "RULE.0010", 1},
		{`schema 1.0; exempt r at trust app::f k {A, } because "a";`, "RULE.0010", 0},
		{`schema 1.0; rule r every a must true because "x`, "LEX.0007 RULE.0012", 0},
	}
	for _, c := range cases {
		f, codes := parse(c.src)
		items := -1
		if f != nil {
			items = len(f.Items)
		}
		if codes != c.codes || items != c.items {
			t.Errorf("%s: got %q, %d items; want %q, %d", c.src, codes, items, c.codes, c.items)
		}
	}
}

func TestGivenDiagOrder(t *testing.T) {
	_, ds := Parse(&source.File{Path: "p.rules", Bytes: []byte(`schema 1.0; select a = ; select b = ;`)})
	if len(ds) != 2 || ds[0].Span.(diag.Span).Start >= ds[1].Span.(diag.Span).Start {
		t.Errorf("diagnostics %v", ds)
	}
}
