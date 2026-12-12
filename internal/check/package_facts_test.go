package check

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
)

func assembledFactsProgram(t *testing.T, app string, modules map[string]string) *Program {
	t.Helper()
	prog := program(t, map[string]string{"app::a": app})
	dep := program(t, modules).Packages[0]
	dep.Name = "dep"
	for _, mod := range dep.Modules {
		mod.Src.Path = "dep" + mod.Src.Path[len("app"):]
	}
	prog.Packages = append(prog.Packages, dep)
	return prog
}

// P9, P11-P14, P26, P28, P29, G26, X29: an ordinary view includes private
// and unreachable dependency subjects and keeps each trust site local.
func TestPackageFactsRows(t *testing.T) {
	const appSame = `fn same(x: u8) -> u8 { return x; }`
	const appRun = `@trusted("root evidence")
fn run() -> u8 {
    let x = same(1u8);
    let y = lib::run(x);
    return lib::assumed(y);
}`
	const foreign = `@assume_noalloc("foreign summary")
@unsafe_call("C boundary")
@authority(none)
pub extern(C, "lib") fn assumed(x: u8) -> u8;`
	const depSame = `fn same(x: u8) -> u8 { return support::bump(x); }`
	const depRun = `@trusted("dependency evidence")
pub fn run(x: u8) -> u8 {
    let y = same(x);
    return assumed(y);
}`
	const bump = `pub(package) fn bump(x: u8) -> u8 { return x + 1u8; }`
	const unused = `const TOKEN: u8 = 1u8;`
	prog := assembledFactsProgram(t, "import dep::lib;\n"+appSame+"\n"+appRun, map[string]string{
		"dep::lib": `import dep::support;
@test import dep::support as test_support;
` + foreign + "\n" + depSame + "\n" + depRun + `
@test
fn filtered() { _ = test_support::bump(0u8); _ = run(0u8); }
`,
		"dep::support": bump,
		"dep::unused":  unused,
	})
	findings := Collect(prog)
	findings = append(findings, Resolve(prog)...)
	findings = append(findings, DeclTypesTarget(prog, macTarget)...)
	findings = append(findings, Bodies(prog, 64)...)
	if len(findings) != 0 {
		t.Fatalf("check findings: %+v", findings)
	}
	app := prog.Packages[0].Modules[0].Src
	lib, support, unreachable := prog.Packages[1].Modules[0].Src, prog.Packages[1].Modules[1].Src, prog.Packages[1].Modules[2].Src
	const (
		u8Type    = "(NamedType Path=u8)"
		nullBasis = "[null,null,null]"
		depBasis  = `["dep::lib::assumed","foreign summary",null]`
	)
	got := Facts(prog, macTarget)
	want := &facts.Set{
		Target: macTarget,
		Modules: []facts.Module{
			{ID: "app::a", Path: "app/src/a.pert"},
			{ID: "dep::lib", Path: "dep/src/lib.pert"},
			{ID: "dep::support", Path: "dep/src/support.pert"},
			{ID: "dep::unused", Path: "dep/src/unused.pert"},
		},
		Decls: []facts.Decl{
			{ID: "app::a::same", Module: "app::a", Kind: "fn", Visibility: "private", Span: noallocSpan(t, app, appSame)},
			{ID: "app::a::run", Module: "app::a", Kind: "fn", Visibility: "private", Span: noallocSpan(t, app, appRun)},
			{ID: "dep::lib::assumed", Module: "dep::lib", Kind: "extern_fn", Visibility: "pub", Span: noallocSpan(t, lib, foreign)},
			{ID: "dep::lib::same", Module: "dep::lib", Kind: "fn", Visibility: "private", Span: noallocSpan(t, lib, depSame)},
			{ID: "dep::lib::run", Module: "dep::lib", Kind: "fn", Visibility: "pub", Span: noallocSpan(t, lib, depRun)},
			{ID: "dep::support::bump", Module: "dep::support", Kind: "fn", Visibility: "package", Span: noallocSpan(t, support, bump)},
			{ID: "dep::unused::TOKEN", Module: "dep::unused", Kind: "const", Visibility: "private", Span: noallocSpan(t, unreachable, unused)},
		},
		Params: []facts.Param{
			{Owner: "app::a::same", Type: u8Type},
			{Owner: "dep::lib::assumed", Type: u8Type},
			{Owner: "dep::lib::run", Type: u8Type},
			{Owner: "dep::lib::same", Type: u8Type},
			{Owner: "dep::support::bump", Type: u8Type},
		},
		Imports: []facts.Import{
			{Owner: "app::a", To: "dep::lib", Site: noallocSpan(t, app, "import dep::lib;")},
			{Owner: "dep::lib", To: "dep::support", Site: noallocSpan(t, lib, "import dep::support;")},
		},
		Calls: []facts.Call{
			{Owner: "app::a::run", To: "app::a::same", Site: noallocSpan(t, app, "same(1u8)")},
			{Owner: "app::a::run", To: "dep::lib::run", Site: noallocSpan(t, app, "lib::run(x)")},
			{Owner: "app::a::run", To: "dep::lib::assumed", Site: noallocSpan(t, app, "lib::assumed(y)")},
			{Owner: "dep::lib::run", To: "dep::lib::same", Site: noallocSpan(t, lib, "same(x)")},
			{Owner: "dep::lib::run", To: "dep::lib::assumed", Site: noallocSpan(t, lib, "assumed(y)")},
			{Owner: "dep::lib::same", To: "dep::support::bump", Site: noallocSpan(t, lib, "support::bump(x)")},
		},
		Contracts: []facts.Contract{
			{Owner: "app::a::same", Status: "verified"},
			{Owner: "app::a::run", Status: "unknown"},
			{Owner: "dep::lib::assumed", Status: "trust_dependent"},
			{Owner: "dep::lib::same", Status: "unknown"},
			{Owner: "dep::lib::run", Status: "unknown"},
			{Owner: "dep::support::bump", Status: "verified"},
		},
		Trusts: []facts.Trust{
			{Owner: "app::a::run", Kind: "trusted_fn", Site: noallocSpan(t, app, appRun), Assumptions: nullBasis},
			{Owner: "app::a::run", Kind: "foreign_call", Site: noallocSpan(t, app, "lib::assumed(y)"), Assumptions: depBasis},
			{Owner: "dep::lib::run", Kind: "trusted_fn", Site: noallocSpan(t, lib, depRun), Assumptions: nullBasis},
			{Owner: "dep::lib::run", Kind: "foreign_call", Site: noallocSpan(t, lib, "assumed(y)"), Assumptions: depBasis},
		},
		Incomplete: map[facts.EdgeKey]bool{},
	}
	for _, rows := range []struct {
		name      string
		got, want any
	}{
		{"modules", got.Modules, want.Modules}, {"decls", got.Decls, want.Decls},
		{"params", got.Params, want.Params}, {"imports", got.Imports, want.Imports},
		{"calls", got.Calls, want.Calls}, {"contracts", got.Contracts, want.Contracts},
		{"trusts", got.Trusts, want.Trusts}, {"incomplete", got.Incomplete, want.Incomplete},
	} {
		if !reflect.DeepEqual(rows.got, rows.want) {
			t.Errorf("%s: got %+v, want %+v", rows.name, rows.got, rows.want)
		}
	}
}

// G10, P24, P28, P30, P31, X29: a semantic failure preserves known rows
// and marks only its owner and module on the affected target. Completed
// COST errors and ordinary-view exclusions add no incomplete edge sets.
func TestPackageFactsIncomplete(t *testing.T) {
	const caller = `@noalloc fn allocate(a: read Allocator) { lib::allocate(a); }`
	const allocating = `@noalloc pub fn allocate(a: read Allocator) {
    match alloc_bytes(a, 1usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} }
}`
	const failed = `@noalloc fn failed(x: u8) -> u8 {
    let n = helper(x);
    if target::os == target::Os::Linux { _ = helper(2u8); return false; }
    return n;
}`
	prog, app, dep := noallocDependencyProgram(t, "import dep::lib;\n"+caller, allocating+"\n"+failed+`
fn helper(x: u8) -> u8 { return x; }
@test fn filtered() { let n: u8 = true; _ = n; }
`)
	if ds := DeclTypes(prog); len(ds) != 0 {
		t.Fatalf("declaration types: %+v", ds)
	}
	body := Bodies(prog, 64)
	if unchecked := prog.SelectTargetArms([]string{macTarget, linuxTarget}); len(unchecked) != 0 {
		t.Fatalf("unchecked arms: %+v", unchecked)
	}
	mac := prog.TargetFindings(body, macTarget)
	linux := prog.TargetFindings(body, linuxTarget)
	if !slices.Equal(occurrenceCodes(mac), []string{"TYPE.0001@" + macTarget}) ||
		!slices.Equal(occurrenceCodes(linux), []string{"TYPE.0001@" + linuxTarget, "TYPE.0001@" + linuxTarget}) ||
		mac[0].Span != diag.FromSource(noallocSpan(t, dep, "true")) ||
		linux[0].Span != diag.FromSource(noallocSpan(t, dep, "false")) ||
		linux[1].Span != diag.FromSource(noallocSpan(t, dep, "true")) {
		t.Fatalf("body diagnostics: macOS %+v, Linux %+v", mac, linux)
	}
	prog.RecordCheckFailures(append(mac, linux...))
	const owner = "dep::lib::failed"
	macCalls := []facts.Call{
		{Owner: "app::a::allocate", To: "dep::lib::allocate", Site: noallocSpan(t, app, "lib::allocate(a)")},
		{Owner: owner, To: "dep::lib::helper", Site: noallocSpan(t, dep, "helper(x)")},
	}
	linuxCalls := append(slices.Clone(macCalls), facts.Call{Owner: owner, To: "dep::lib::helper", Site: noallocSpan(t, dep, "helper(2u8)")})
	for _, tc := range []struct {
		target, status string
		calls          []facts.Call
		incomplete     map[facts.EdgeKey]bool
	}{
		{macTarget, "verified", macCalls, nil},
		{linuxTarget, "unknown", linuxCalls, map[facts.EdgeKey]bool{
			{Edge: "calls", Owner: owner}:        true,
			{Edge: "params", Owner: owner}:       true,
			{Edge: "contract", Owner: owner}:     true,
			{Edge: "sites", Owner: owner}:        true,
			{Edge: "imports", Owner: "dep::lib"}: true,
			{Edge: "sites", Owner: "dep::lib"}:   true,
		}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			_, costs := NoallocTarget(prog, tc.target)
			if !slices.Equal(occurrenceCodes(costs), []string{"COST.0002@" + tc.target, "COST.0001@" + tc.target}) ||
				costs[0].Span != diag.FromSource(noallocSpan(t, app, caller)) ||
				costs[1].Span != diag.FromSource(noallocSpan(t, dep, allocating)) {
				t.Fatalf("allocation diagnostics: %+v", costs)
			}
			set := Facts(prog, tc.target)
			if !slices.Equal(set.Calls, tc.calls) {
				t.Errorf("calls: got %+v, want %+v", set.Calls, tc.calls)
			}
			if !maps.Equal(set.Incomplete, tc.incomplete) {
				t.Errorf("incomplete edges: got %v, want %v", set.Incomplete, tc.incomplete)
			}
			wantDecl := facts.Decl{ID: owner, Module: "dep::lib", Kind: "fn", Visibility: "private", Span: noallocSpan(t, dep, failed)}
			if !slices.Contains(set.Decls, wantDecl) {
				t.Errorf("missing known declaration %+v in %+v", wantDecl, set.Decls)
			}
			wantParams := []facts.Param{
				{Owner: "app::a::allocate", Type: "(NamedType Path=Allocator)", Authority: []string{"Allocator"}},
				{Owner: "dep::lib::allocate", Type: "(NamedType Path=Allocator)", Authority: []string{"Allocator"}},
				{Owner: owner, Type: "(NamedType Path=u8)"},
				{Owner: "dep::lib::helper", Type: "(NamedType Path=u8)"},
			}
			if !reflect.DeepEqual(set.Params, wantParams) {
				t.Errorf("params: got %+v, want %+v", set.Params, wantParams)
			}
			wantContracts := []facts.Contract{
				{Owner: "app::a::allocate", Declared: true, Status: "unknown"},
				{Owner: "dep::lib::allocate", Declared: true, Status: "may_allocate"},
				{Owner: owner, Declared: true, Status: tc.status},
				{Owner: "dep::lib::helper", Status: "verified"},
			}
			if !slices.Equal(set.Contracts, wantContracts) {
				t.Errorf("contracts: got %+v, want %+v", set.Contracts, wantContracts)
			}
		})
	}
}
