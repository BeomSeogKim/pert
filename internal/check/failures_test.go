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
@noalloc fn independent(cb: fn() -> u8) -> u8 { _ = cb(); return failed(); }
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

func TestNoallocTypedDependencyContracts(t *testing.T) {
	const allocatingCaller = `@noalloc fn allocating(a: read Allocator) -> u8 { return lib::allocating(a); }`
	const independentCaller = `@noalloc fn independent(cb: fn() -> u8) -> u8 { _ = cb(); return lib::failed(); }`
	const allocating = `@noalloc pub fn allocating(a: read Allocator) -> u8 {
    match alloc_bytes(a, 10usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} }
    return 1u8;
}`
	const failed = `@noalloc pub fn failed() -> u8 { return false; }`
	prog, app, dep := noallocDependencyProgram(t, `import dep::lib;
@noalloc fn clean() -> u8 { return lib::clean(); }
`+allocatingCaller+`
@noalloc fn blocked() -> u8 { return lib::failed(); }
`+independentCaller, `@noalloc pub fn clean() -> u8 { return 1u8; }
`+allocating+"\n"+failed)
	if ds := DeclTypesTarget(prog, macTarget); len(ds) != 0 {
		t.Fatalf("declaration types: %+v", ds)
	}
	findings := prog.TargetFindings(Bodies(prog, 64), macTarget)
	if len(findings) != 1 || findings[0].Code != "TYPE.0001" || findings[0].Sev != diag.Error ||
		findings[0].Target != macTarget || findings[0].Span != diag.FromSource(noallocSpan(t, dep, "false")) {
		t.Fatalf("type diagnostics: %+v, want only TYPE.0001 at the dependency's false return value", findings)
	}
	prog.RecordCheckFailures(findings)

	callerStep := WitnessStep{noallocSpan(t, app, "lib::allocating(a)"), "unavailable", "app::a::allocating", "dep::lib::allocating"}
	blockedStep := WitnessStep{noallocSpan(t, app, "lib::failed()"), "unavailable", "app::a::blocked", "dep::lib::failed"}
	independentStep := WitnessStep{noallocSpan(t, app, "cb()"), "unavailable", "app::a::independent", ""}
	allocatingStep := WitnessStep{noallocSpan(t, dep, "alloc_bytes(a, 10usize, 0u8)"), "allocation", "dep::lib::allocating", ""}
	failedStep := WitnessStep{noallocSpan(t, dep, failed), "unavailable", "dep::lib::failed", ""}
	rs, ds := NoallocTarget(prog, macTarget)
	checkDependencyResults(t, prog, rs, []facts.Contract{
		{Owner: "app::a::clean", Declared: true, Status: "verified"},
		{Owner: "app::a::allocating", Declared: true, Status: "unknown"},
		{Owner: "app::a::blocked", Declared: true, Status: "unknown"},
		{Owner: "app::a::independent", Declared: true, Status: "unknown"},
		{Owner: "dep::lib::clean", Declared: true, Status: "verified"},
		{Owner: "dep::lib::allocating", Declared: true, Status: "may_allocate"},
		{Owner: "dep::lib::failed", Declared: true, Status: "unknown"},
	}, map[string][]WitnessStep{
		"app::a::allocating":   {callerStep},
		"app::a::blocked":      {blockedStep},
		"app::a::independent":  {independentStep},
		"dep::lib::allocating": {allocatingStep},
		"dep::lib::failed":     {failedStep},
	}, "dep::lib::failed")
	if len(ds) != 3 {
		t.Fatalf("diagnostics: %+v, want COST only for both allocating functions and the independent call", ds)
	}
	checkDependencyCost(t, ds[0], "COST.0002", "app::a::allocating", noallocSpan(t, app, allocatingCaller), callerStep)
	checkDependencyCost(t, ds[1], "COST.0002", "app::a::independent", noallocSpan(t, app, independentCaller), independentStep)
	checkDependencyCost(t, ds[2], "COST.0001", "dep::lib::allocating", noallocSpan(t, dep, allocating), allocatingStep)
}
