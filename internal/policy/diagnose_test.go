package policy

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
)

func TestDiagnoseTrustFact(t *testing.T) {
	occ, _, _ := diagnose(t, rules, violating())
	for _, o := range occ {
		if o.Witness != "trust app::ui::f unchecked_op" {
			continue
		}
		want := []string{"sites", "app::ui::f", "unchecked_op", "{}", ""}
		if !slices.Equal(o.Fact, want) {
			t.Errorf("fact = %q, want %q", o.Fact, want)
		}
		if o.Span != diag.FromSource(sp(uiFile, 30, 40)) ||
			!slices.Equal(o.Related, []diag.Related{{Role: "site", Span: diag.FromSource(sp(uiFile, 70, 80))}}) {
			t.Errorf("trust sites: %+v", o)
		}
		return
	}
	t.Fatal("missing trust occurrence")
}

func TestDiagnoseEdgeFacts(t *testing.T) {
	set := &facts.Set{
		Target:    "one",
		Decls:     []facts.Decl{{ID: "app::ui::f", Module: "app::ui"}},
		Calls:     []facts.Call{{Owner: "app::ui::f", Site: sp(uiFile, 20, 30)}},
		Contracts: []facts.Contract{{Owner: "app::ui::f", Declared: true, Status: "verified"}},
		Params:    []facts.Param{{Owner: "app::ui::f", Index: 10, Type: "T", Authority: []string{"Stdin", "Network"}, ExposesIO: true}},
	}
	const src = `schema 1.0;
select ui = Decl where under(app::ui);
rule params exemptible every ui must not exists(params, exposes_io) because "reason\ntext" repair "fix\ttext";
rule contract every ui must not exists(contract, declared) because "contract";
rule calls every ui must not exists(calls, to == unknown) because "calls";
`
	occ, _, codes := diagnose(t, src, set)
	if codes != "RULE.0001 RULE.0001 RULE.0001" {
		t.Fatalf("codes = %q", codes)
	}
	want := [][]string{
		{"calls", "app::ui::f", "unknown"},
		{"contract", "app::ui::f", "true", "verified"},
		{"params", "app::ui::f", "10", "T", "{Stdin, Network}", "true"},
	}
	for i, o := range occ {
		if !slices.Equal(o.Fact, want[i]) || o.ID != "" || o.Sev != diag.Error || o.Target != set.Target {
			t.Errorf("occurrence %d = %+v", i, o)
		}
	}
	for _, o := range occ[1:] {
		if o.Span != (diag.Unavailable{Reason: "site"}) || o.At != "" || len(o.Related) != 0 {
			t.Errorf("site-less edge = %+v", o)
		}
	}
	if o := occ[2]; o.Because != "reason\ntext" || o.Repair != "fix\ttext" || o.Exempt != "exemptible" {
		t.Errorf("param occurrence = %+v", o)
	}
	_, ex, codes := diagnose(t, src+`exempt params at param app::ui::f 010 because "covered";`, set)
	if codes != "RULE.0001 RULE.0001" || len(ex) != 1 || ex[0].Witness != "param app::ui::f 10" {
		t.Errorf("codes = %q, exempted = %+v", codes, ex)
	}
}

func TestDiagnoseExemptionsAcrossTargets(t *testing.T) {
	const src = `schema 1.0;
select ui = Module where under(app::ui);
rule layers exemptible every ui must not exists(imports, true) because "layers";
exempt layers at import app::ui -> ext::lib because "reason";
exempt app::layers at import app::ui -> ext::missing because "stale";
`
	files := diagnosisFiles(t, src)
	makeSet := func(target string, sites ...source.Span) *facts.Set {
		set := &facts.Set{Target: target, Modules: []facts.Module{{ID: "app::ui"}}}
		for _, site := range sites {
			set.Imports = append(set.Imports, facts.Import{Owner: "app::ui", To: "ext::lib", Site: site})
		}
		return set
	}
	firstSite, secondSite := sp(uiFile, 70, 80), sp(uiFile, 30, 40)
	sets := []*facts.Set{makeSet("z"), makeSet("b", firstSite), makeSet("a", firstSite, secondSite)}
	occ, ex := Diagnose("app", files, diagnosisTargets(files, sets...))
	if len(occ) != 3 || len(ex) != 2 {
		t.Fatalf("occurrences = %+v, exempted = %+v", occ, ex)
	}
	for i, o := range occ {
		if o.Code != "RULE.0004" || o.Target != sets[i].Target || o.Rule != "app::layers" {
			t.Errorf("occurrence %d = %+v", i, o)
		}
	}
	for i, sites := range [][]source.Span{{firstSite}, {secondSite, firstSite}} {
		e := ex[i]
		if e.Target != sets[i+1].Target || e.Rule != "app::layers" || e.Witness != "import app::ui -> ext::lib" ||
			e.Exemption != files[0].Items[2] || !slices.Equal(e.Sites, sites) {
			t.Errorf("exempted %d = %+v", i, e)
		}
	}
}

func TestDiagnoseAmbiguousTrustExemption(t *testing.T) {
	const src = `schema 1.0;
select ui = Decl where under(app::ui);
rule trusted exemptible every ui must not exists(sites, true) because "trust";
exempt trusted at trust app::ui::f unchecked_op {Stdin,Network} because "reason";
exempt trusted at trust app::ui::f unchecked_op {} because "other edge";
`
	files := diagnosisFiles(t, src)
	makeSet := func(target string, assumptions ...string) *facts.Set {
		set := &facts.Set{Target: target, Decls: []facts.Decl{{ID: "app::ui::f", Module: "app::ui"}}}
		set.Trusts = append(set.Trusts, facts.Trust{
			Site: sp(uiFile, 20, 30), Owner: "app::ui::f", Kind: "unchecked_op",
		})
		for i, value := range assumptions {
			set.Trusts = append(set.Trusts, facts.Trust{
				Site: sp(uiFile, 50+i, 60+i), Owner: "app::ui::f", Kind: "unchecked_op",
				Authority: []string{"Stdin", "Network"}, Assumptions: value,
			})
		}
		return set
	}
	const baseID = "trust app::ui::f unchecked_op {Stdin, Network}"
	t.Run("one target", func(t *testing.T) {
		occ, ex := Diagnose("app", files, diagnosisTargets(files, makeSet("one", "B", "A")))
		if len(occ) != 3 || len(ex) != 1 || occ[0].Code != "RULE.0005" ||
			occ[1].Witness != baseID+` "A"` || occ[2].Witness != baseID+` "B"` {
			t.Fatalf("occurrences = %+v, exempted = %+v", occ, ex)
		}
	})
	t.Run("across targets", func(t *testing.T) {
		occ, ex := Diagnose("app", files, diagnosisTargets(files, makeSet("z", "A"), makeSet("a", "B")))
		if len(occ) != 4 || len(ex) != 2 || occ[0].Code != "RULE.0005" || occ[2].Code != "RULE.0005" ||
			occ[1].Witness != baseID || occ[3].Witness != baseID || occ[0].Target != "z" || occ[2].Target != "a" {
			t.Fatalf("occurrences = %+v, exempted = %+v", occ, ex)
		}
	})
}

func TestDiagnoseIndeterminateSubjectAndRule(t *testing.T) {
	const src = `schema 1.0;
select ui = Decl where under(app::ui);
rule uncertain every ui must not exists(sites, true) because "x";
`
	declSpan := sp(uiFile, 100, 120)
	set := &facts.Set{
		Target:     "one",
		Decls:      []facts.Decl{{ID: "app::ui::f", Module: "app::ui", Span: declSpan, Uncertain: true}},
		Incomplete: map[facts.EdgeKey]bool{{Edge: "sites", Owner: "app::ui::f"}: true},
	}
	occ, _, codes := diagnose(t, src, set)
	if codes != "RULE.0002 RULE.0002" {
		t.Fatalf("codes = %q", codes)
	}
	// P22, Q8: selection precedes the predicate, so an uncertain member's
	// membership is the missing evidence even with an incomplete edge set.
	if occ[0].Rule != "app::uncertain" || occ[0].Subject != "" || !slices.Equal(occ[0].Fact, []string{"uncertain", "ui"}) ||
		occ[1].Subject != "app::ui::f" || occ[1].Span != diag.FromSource(declSpan) ||
		!slices.Equal(occ[1].Fact, []string{"uncertain", "ui", "app::ui::f"}) {
		t.Errorf("occurrences = %+v", occ)
	}
}

func TestDiagnoseSubjectSpansUseTheSelectedRelation(t *testing.T) {
	const src = `schema 1.0;
select mods = Module where under(app::ui::f);
select decls = Decl where under(app::ui);
rule d every decls must not true because "decl";
rule m every mods must not true because "module";
rule unsure every mods must not exists(imports, true) because "module";
`
	const id = "app::ui::f"
	declSpan := sp(uiFile, 100, 120)
	set := &facts.Set{
		Target:     "one",
		Modules:    []facts.Module{{ID: id}},
		Decls:      []facts.Decl{{ID: id, Module: "app::ui", Span: declSpan}},
		Incomplete: map[facts.EdgeKey]bool{{Edge: "imports", Owner: id}: true},
	}
	occ, _, codes := diagnose(t, src, set)
	if codes != "RULE.0002 RULE.0001 RULE.0001" {
		t.Fatalf("codes = %q", codes)
	}
	moduleSpan := diag.Unavailable{Reason: "module"}
	if occ[0].Span != moduleSpan || occ[0].At != "" || !slices.Equal(occ[0].Fact, []string{"incomplete", "imports", id}) ||
		occ[1].Span != diag.FromSource(declSpan) || !slices.Equal(occ[1].Fact, []string{"decl", id}) ||
		occ[2].Span != moduleSpan || occ[2].At != "" || !slices.Equal(occ[2].Fact, []string{"module", id}) {
		t.Errorf("occurrences = %+v", occ)
	}
}

func diagnosisFiles(t *testing.T, src string) []*File {
	t.Helper()
	f, ds := Parse(&source.File{Path: "app/rules/r.rules", Bytes: []byte(src)})
	if len(ds) != 0 {
		t.Fatalf("parse: %v", ds)
	}
	files := []*File{f}
	if ds := Check("app", files); len(ds) != 0 {
		t.Fatalf("check: %v", ds)
	}
	return files
}

func diagnosisTargets(files []*File, sets ...*facts.Set) []TargetResults {
	var targets []TargetResults
	for _, set := range sets {
		targets = append(targets, TargetResults{Target: set.Target, Set: set, Results: Evaluate("app", files, set)})
	}
	return targets
}
