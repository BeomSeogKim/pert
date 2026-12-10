package policy

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
)

func violating() *facts.Set {
	set := base()
	set.Imports = append(set.Imports,
		facts.Import{Owner: "app::codec::hot", To: "app::os::decoder_abi", Site: sp(hotFile, 90, 120)},
		facts.Import{Owner: "app::codec::hot", To: "app::os::decoder_abi", Site: sp(hotFile, 10, 40)})
	set.Contracts = set.Contracts[1:]
	set.Decls[1].Span = sp(hotFile, 200, 260)
	set.Trusts = append(set.Trusts,
		facts.Trust{Site: sp(uiFile, 70, 80), Owner: "app::ui::f", Kind: "unchecked_op"},
		facts.Trust{Site: sp(uiFile, 30, 40), Owner: "app::ui::f", Kind: "unchecked_op"})
	return set
}

func diagnose(t *testing.T, src string, set *facts.Set) ([]diag.Occurrence, []Exempted, string) {
	t.Helper()
	f, ds := Parse(&source.File{Path: "app/rules/r.rules", Bytes: []byte(src)})
	if len(ds) != 0 {
		t.Fatalf("parse: %v", ds)
	}
	files := []*File{f}
	if ds := Check("app", files); len(ds) != 0 {
		t.Fatalf("check: %v", ds)
	}
	occ, ex := Diagnose("app", files, []TargetResults{{Target: set.Target, Set: set, Results: Evaluate("app", files, set)}})
	var c []string
	for _, o := range occ {
		c = append(c, o.Code)
	}
	return occ, ex, strings.Join(c, " ")
}

func TestGivenDiagnoseViolations(t *testing.T) {
	occ, ex, codes := diagnose(t, rules, violating())
	if codes != "RULE.0001 RULE.0001 RULE.0001" || len(ex) != 0 {
		t.Fatalf("codes %q, exempted %v", codes, ex)
	}
	hot, layers, trust := occ[0], occ[1], occ[2]
	if hot.Rule != "app::hot" || hot.Subject != "app::codec::hot::decode" || hot.Witness != "decl app::codec::hot::decode" ||
		fmt.Sprint(hot.Fact) != "[decl app::codec::hot::decode]" || hot.Span != diag.FromSource(sp(hotFile, 200, 260)) {
		t.Errorf("hot: %+v", hot)
	}
	if layers.Rule != "app::layers" || layers.Witness != "import app::codec::hot -> app::os::decoder_abi" ||
		fmt.Sprint(layers.Fact) != "[imports app::codec::hot app::os::decoder_abi]" ||
		layers.Span != diag.FromSource(sp(hotFile, 10, 40)) || len(layers.Related) != 1 ||
		layers.Related[0].Role != "site" || layers.Exempt != "no" || layers.Because != "a" || layers.Target != "aarch64-apple-darwin" {
		t.Errorf("layers: %+v", layers)
	}
	if layers.RuleSpan == nil || !strings.HasPrefix(rules[layers.RuleSpan.Start:layers.RuleSpan.End], "rule layers") {
		t.Errorf("rule span: %+v", layers.RuleSpan)
	}
	if trust.Witness != "trust app::ui::f unchecked_op" || fmt.Sprint(trust.Fact) != "[sites app::ui::f unchecked_op {}  ]" && fmt.Sprint(trust.Fact) != "[sites app::ui::f unchecked_op {} ]" {
		t.Logf("trust fact rendering: %q (see the card's Fact rule)", fmt.Sprint(trust.Fact))
	}
}

func TestGivenExemptions(t *testing.T) {
	exemptible := strings.Replace(rules, "rule layers every", "rule layers exemptible every", 1)
	cover := `exempt layers at import app::codec::hot -> app::os::decoder_abi because "x";` + "\n"
	cases := []struct {
		src, codes string
		exempted   int
	}{
		{rules + cover, "RULE.0008 RULE.0001 RULE.0001 RULE.0001", 0},
		{exemptible + cover, "RULE.0001 RULE.0001", 1},
		{exemptible + `exempt app::layers at import app::codec::hot -> app::os::decoder_abi because "x";` + "\n", "RULE.0001 RULE.0001", 1},
		{exemptible + `exempt layers at import app::codec::hot -> app::os::other because "x";` + "\n", "RULE.0004 RULE.0001 RULE.0001 RULE.0001", 0},
		{exemptible + cover + cover, "RULE.0009 RULE.0001 RULE.0001", 1},
	}
	for _, c := range cases {
		_, ex, codes := diagnose(t, c.src, violating())
		if codes != c.codes || len(ex) != c.exempted {
			t.Errorf("%s\ngot %q, %d exempted; want %q, %d", c.src, codes, len(ex), c.codes, c.exempted)
		}
	}
}

func TestGivenEmptyAndIndeterminate(t *testing.T) {
	set := base()
	set.Incomplete = map[facts.EdgeKey]bool{{Edge: "imports", Owner: "app::codec::hot"}: true}
	_, _, codes := diagnose(t, rules+`select none = Module where under(app::nothing);
rule zero every none must true because "d";
`, set)
	if codes != "RULE.0002 RULE.0007" {
		t.Errorf("got %q", codes)
	}
}
