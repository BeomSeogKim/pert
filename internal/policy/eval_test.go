package policy

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/facts"
	"pert/internal/source"
)

func TestEvaluateKleene(t *testing.T) {
	set := &facts.Set{Decls: []facts.Decl{{ID: "app::f", Module: "app"}}}
	// The fixture has no signature evidence, so this comparison is unknown.
	atoms := []string{"true", "(not true)", "(signature == present)"}
	statuses := []Status{Satisfied, Violated, Indeterminate}
	and := [][]Status{
		{Satisfied, Violated, Indeterminate},
		{Violated, Violated, Violated},
		{Indeterminate, Violated, Indeterminate},
	}
	or := [][]Status{
		{Satisfied, Satisfied, Satisfied},
		{Satisfied, Violated, Indeterminate},
		{Satisfied, Indeterminate, Indeterminate},
	}
	assertStatus := func(predicate string, want Status) {
		t.Helper()
		text := fmt.Sprintf("schema 1.0; select all = Decl; rule r every all must %s because \"reason\";", predicate)
		f, ds := Parse(&source.File{Bytes: []byte(text)})
		if len(ds) != 0 {
			t.Fatalf("parse %q: %v", predicate, ds)
		}
		subject := Evaluate("app", []*File{f}, set)[0].Subjects[0]
		if subject.Status != want {
			t.Errorf("%s: got %v, want %v", predicate, subject.Status, want)
		}
	}
	for i, x := range atoms {
		for j, y := range atoms {
			assertStatus(x+" and "+y, and[i][j])
			assertStatus(x+" or "+y, or[i][j])
		}
	}
	for i, want := range []Status{Violated, Satisfied, Indeterminate} {
		assertStatus("not "+atoms[i], want)
		assertStatus(atoms[i], statuses[i])
	}
}

func TestEvaluateSelectors(t *testing.T) {
	set := &facts.Set{Decls: []facts.Decl{
		{ID: "app::possible", Module: "app", Signature: "chosen"},
		{ID: "app::picked", Module: "app", Signature: "chosen", HasSignature: true},
		{ID: "app::other", Module: "app", Signature: "other", HasSignature: true},
		{ID: "app::maybe", Module: "app", Signature: "chosen", HasSignature: true, Uncertain: true},
	}}
	rules, ds := Parse(&source.File{Bytes: []byte(`schema 1.0;
select all = Decl;
select derived = Decl where in_selector(selected) optional;
rule z every derived must not true because "reason";
rule a every all must in_selector(selected) because "reason";
`)})
	if len(ds) > 0 {
		t.Fatal(ds)
	}
	selectors, ds := Parse(&source.File{Bytes: []byte(`schema 1.0;
select selected = Decl where signature == chosen;
`)})
	if len(ds) > 0 {
		t.Fatal(ds)
	}

	got := Evaluate("app", []*File{rules, selectors}, set)
	if len(got) != 2 || got[0].ID != "app::a" || got[1].ID != "app::z" || got[0].Rule != rules.Items[3] {
		t.Fatalf("unexpected rule results: %+v", got)
	}

	for i, wantSubjects := range [][]Subject{
		{
			{ID: "app::maybe", Uncertain: true, Status: Indeterminate},
			{ID: "app::other", Status: Violated},
			{ID: "app::picked", Status: Satisfied},
			{ID: "app::possible", Status: Indeterminate},
		},
		{
			{ID: "app::maybe", Uncertain: true, Status: Indeterminate},
			{ID: "app::picked", Status: Violated},
			{ID: "app::possible", Uncertain: true, Status: Indeterminate},
		},
	} {
		result := got[i]
		if result.Empty || result.NoCertain || len(result.Subjects) != len(wantSubjects) {
			t.Fatalf("unexpected result: %+v", result)
		}
		for j, subject := range result.Subjects {
			want := wantSubjects[j]
			if subject.ID != want.ID || subject.Status != want.Status || subject.Uncertain != want.Uncertain {
				t.Errorf("%s: got %+v, want %+v", result.ID, subject, want)
			}
			if subject.Status != Violated && len(subject.Witnesses) != 0 {
				t.Errorf("%s: unexpected witnesses for %s: %+v", result.ID, subject.ID, subject.Witnesses)
			}
		}
	}

	const policy = `schema 1.0;
select optional_maybe = Decl where signature == chosen and id == app::possible optional;
rule only every optional_maybe must not true because "reason";
`
	const want = `app::only empty=false nocertain=false
  app::possible 2 uncertain=true
`
	if got := eval(t, policy, set); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestEvaluateParamCallAndContractWitnesses(t *testing.T) {
	set := &facts.Set{
		Decls: []facts.Decl{{ID: "app::ui::f", Module: "app::ui", Exported: true}},
		Params: []facts.Param{
			{Owner: "app::ui::f", Index: 0, ExposesIO: false},
			{Owner: "app::ui::f", Index: 2, ExposesIO: true},
			{Owner: "app::ui::f", Index: 1, ExposesIO: true},
			{Owner: "app::other", Index: 0, ExposesIO: true},
		},
		Calls: []facts.Call{
			{Owner: "app::ui::f", Site: sp(uiFile, 80, 90)},
			{Owner: "app::ui::f", To: "app::ui2::g", Site: sp(uiFile, 55, 65)},
			{Owner: "app::ui::f", To: "app::ui::g", Site: sp(uiFile, 40, 50)},
			{Owner: "app::other", Site: sp(hotFile, 1, 4)},
		},
		Contracts: []facts.Contract{{Owner: "app::ui::f", Declared: true, Status: "verified"}},
		Incomplete: map[facts.EdgeKey]bool{
			{Edge: "calls", Owner: "app::ui::f"}: true,
		},
	}
	const policy = `schema 1.0;
select api = Decl where exported;
rule edges every api must
 (not (exists(params, exposes_io and under(app::ui))) and
 not exists(calls, to in {app::absent::f, unknown})) and
 not exists(calls, to == unknown) and
 not exists(calls, under(to, app::ui)) and
 not exists(contract, declared) and (not true or not true) and not true
 because "reason";
rule incomplete every api must exists(calls, to == app::missing::f) because "reason";
rule unknown_under every api must exists(calls, under(to, app::missing)) because "reason";
`
	const want = `app::edges empty=false nocertain=false
  app::ui::f 1 uncertain=false
    "call app::ui::f -> app::ui::g" edge="calls" app/src/ui.pert:40-50
    "call app::ui::f -> unknown" edge="calls" app/src/ui.pert:80-90
    "contract app::ui::f" edge="contract"
    "decl app::ui::f" edge=""
    "param app::ui::f 1" edge="params"
    "param app::ui::f 2" edge="params"
app::incomplete empty=false nocertain=false
  app::ui::f 2 uncertain=false
app::unknown_under empty=false nocertain=false
  app::ui::f 2 uncertain=false
`
	if got := eval(t, policy, set); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	// P24: unknown rows contribute unknown even with no incomplete marker.
	set.Incomplete = nil
	if got := eval(t, policy, set); got != want {
		t.Errorf("complete set with unknown row: got\n%s\nwant\n%s", got, want)
	}

	set.Calls = set.Calls[1:]
	const absence = `schema 1.0;
select api = Decl;
rule check every api must not exists(calls, to == app::missing::f) because "reason";
`
	if got := eval(t, absence, set); !strings.Contains(got, "  app::ui::f 0 uncertain=false\n") {
		t.Errorf("complete set with no matching row: %s", got)
	}
	set.Incomplete = map[facts.EdgeKey]bool{{Edge: "calls", Owner: "app::ui::f"}: true}
	if got := eval(t, absence, set); !strings.Contains(got, "  app::ui::f 2 uncertain=false\n") {
		t.Errorf("incomplete set with no matching row: %s", got)
	}
}

func TestEvaluateTrustWitnesses(t *testing.T) {
	const first = `["app::os::foreign","basis \"quote\"",null]`
	const second = `["app::os::foreign","basis <&>",null]`
	set := &facts.Set{
		Modules: []facts.Module{{ID: "app::ui"}},
		Decls:   []facts.Decl{{ID: "app::ui::f", Module: "app::ui"}},
		Trusts: []facts.Trust{
			{Owner: "app::ui::f", Kind: "foreign_call", Authority: []string{"Stdin", "Network"}, Assumptions: first, Site: sp(uiFile, 8, 10)},
			{Owner: "app::ui::f", Kind: "foreign_call", Authority: []string{"Stdin", "Network"}, Assumptions: second, Site: sp(uiFile, 30, 40)},
			{Owner: "app::ui::f", Kind: "foreign_call", Assumptions: first, Site: sp(uiFile, 20, 30)},
			{Owner: "app::ui::f", Kind: "foreign_call", Authority: []string{"Stdin", "Network"}, Assumptions: first, Site: sp(hotFile, 50, 60)},
			{Owner: "app::ui::f", Kind: "foreign_call", Authority: []string{"Stdin", "Network"}, Assumptions: first, Site: sp(&source.File{Path: uiFile.Path}, 8, 10)},
			{Owner: "app::ui::f", Kind: "unchecked_op", Authority: []string{"Stdin"}, Site: sp(uiFile, 1, 5)},
		},
	}
	const policy = `schema 1.0;
select modules = Module;
select declarations = Decl;
rule a every modules must not exists(sites, true) because "reason";
rule b every declarations must not exists(sites, true) because "reason";
`
	const edges = `    "trust app::ui::f foreign_call {Stdin, Network} \"[\\\"app::os::foreign\\\",\\\"basis <&>\\\",null]\"" edge="sites" app/src/ui.pert:30-40
    "trust app::ui::f foreign_call {Stdin, Network} \"[\\\"app::os::foreign\\\",\\\"basis \\\\\\\"quote\\\\\\\"\\\",null]\"" edge="sites" app/src/codec/hot.pert:50-60 app/src/ui.pert:8-10
    "trust app::ui::f foreign_call {}" edge="sites" app/src/ui.pert:20-30
    "trust app::ui::f unchecked_op" edge="sites" app/src/ui.pert:1-5
`
	const want = "app::a empty=false nocertain=false\n  app::ui 1 uncertain=false\n" + edges +
		"app::b empty=false nocertain=false\n  app::ui::f 1 uncertain=false\n" + edges
	if got := eval(t, policy, set); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestQuoteAssumptions(t *testing.T) {
	input := "<&>\x00\b\t\n\f\r\x1f\x7f\u2028\u2029\\n\\u003c\""
	want := `"<&>\u0000\u0008\u0009\u000a\u000c\u000d\u001f\u007f` + "\u2028\u2029" + `\\n\\u003c\""`
	if got := quoteAssumptions(input); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEvaluateUnrecognizedEnum(t *testing.T) {
	set := &facts.Set{Decls: []facts.Decl{
		{ID: "app::f", Module: "app", Kind: "new_kind"},
	}}
	const policy = `schema 1.0;
select all = Decl;
rule check every all must not kind in {fn, extern_fn} because "reason";
`
	const want = `app::check empty=false nocertain=false
  app::f 2 uncertain=false
`
	if got := eval(t, policy, set); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
