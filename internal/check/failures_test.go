package check

import (
	"maps"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
)

func recordFailures(prog *Program) {
	findings := Collect(prog)
	findings = append(findings, Resolve(prog)...)
	findings = append(findings, DeclTypes(prog)...)
	findings = append(findings, Bodies(prog, 64)...)
	prog.RecordCheckFailures(findings)
}

func TestFailedCheckingScopesFactSets(t *testing.T) {
	prog := program(t, map[string]string{
		"app::a": `import app::b;
@trusted("local evidence")
fn bad(unused: u8) -> u8 { b::callee(); return false; }
fn peer(unused: u8) {}`,
		"app::b":          `pub fn callee() {}`,
		"app::unresolved": `import app::missing;`,
		"app::unused":     `import app::b;`,
	})
	recordFailures(prog)
	set := Facts(prog, "t")
	want := map[facts.EdgeKey]bool{
		{Edge: "calls", Owner: "app::a::bad"}:       true,
		{Edge: "params", Owner: "app::a::bad"}:      true,
		{Edge: "contract", Owner: "app::a::bad"}:    true,
		{Edge: "sites", Owner: "app::a::bad"}:       true,
		{Edge: "imports", Owner: "app::a"}:          true,
		{Edge: "sites", Owner: "app::a"}:            true,
		{Edge: "imports", Owner: "app::unresolved"}: true,
	}
	if !maps.Equal(set.Incomplete, want) {
		t.Errorf("incomplete edges: %v, want %v", set.Incomplete, want)
	}
	if len(set.Decls) != 3 || set.Decls[0].ID != "app::a::bad" || set.Decls[0].Uncertain ||
		len(set.Params) != 2 || set.Params[0].Owner != "app::a::bad" ||
		len(set.Calls) != 1 || set.Calls[0].To != "app::b::callee" ||
		len(set.Trusts) != 1 || set.Trusts[0].Owner != "app::a::bad" ||
		len(set.Imports) != 2 || set.Imports[0].To != "app::b" || set.Imports[1].Owner != "app::unused" ||
		len(set.Contracts) != 3 || set.Contracts[0].Owner != "app::a::bad" || set.Contracts[0].Status != "unknown" {
		t.Errorf("known facts: %+v", set)
	}
}

func TestNoallocFailedPremise(t *testing.T) {
	prog := program(t, map[string]string{
		"app::a": `
@noalloc pub fn failed() -> u8 { return false; }
@noalloc fn via() -> u8 { return failed(); }
@noalloc fn independent() -> u8 { let cb: fn() -> u8 = via; _ = cb(); return failed(); }
`,
		"app::b": `import app::a;
@noalloc fn cross() -> u8 { return a::failed(); }
`,
	})
	recordFailures(prog)
	contracts, ds := Noalloc(prog)
	if len(contracts) != 4 {
		t.Fatalf("contracts: %+v", contracts)
	}
	for _, contract := range contracts {
		if contract.Status != "unknown" {
			t.Errorf("contract: %+v", contract)
		}
	}
	if len(ds) != 1 || ds[0].Code != "COST.0002" || ds[0].Span != diag.FromSource(contracts[2].Func.Fn.Sp) {
		t.Fatalf("allocation diagnostics: %+v", ds)
	}
	witness := contracts[2].Witness
	if len(witness) != 1 || spanText(prog, 0, witness[0].Span.Start, witness[0].Span.End) != "cb()" {
		t.Errorf("independent allocation witness: %+v", witness)
	}
}
