package check

import (
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
	"pert/internal/syntax"
)

func TestNoallocShortestWitnessThroughRecursion(t *testing.T) {
	prog := program(t, map[string]string{"app::a": `
@unsafe_call("foreign")
@authority(none)
extern(C, "lib") fn foreign() -> u8;
@noalloc
fn root() -> u8 {
    _ = longer();
    _ = (z)();
    return a();
}
fn longer() -> u8 { return z(); }
fn a() -> u8 { return foreign(); }
fn z() -> u8 { _ = root(); return foreign(); }
`})
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	if ds := Resolve(prog); len(ds) != 0 {
		t.Fatalf("resolve: %v", ds)
	}
	rs, ds := Noalloc(prog)
	root := rs[1]
	if root.Func.Name() != "root" || !root.Declared || root.Status != "unknown" || len(root.Witness) != 3 {
		t.Fatalf("root: %+v", root)
	}
	if len(ds) != 1 || ds[0].Code != "COST.0002" || ds[0].Span != diag.FromSource(root.Func.Fn.Sp) || len(ds[0].Related) != 3 {
		t.Fatalf("diagnostics: %+v", ds)
	}
	want := []struct{ kind, owner, callee, source string }{
		{"call", "app::a::root", "app::a::z", "(z)()"},
		{"call", "app::a::z", "app::a::foreign", "foreign()"},
		{"unavailable", "app::a::foreign", "", "@unsafe_call(\"foreign\")\n@authority(none)\nextern(C, \"lib\") fn foreign() -> u8;"},
	}
	for i, w := range root.Witness {
		got := string(w.Span.File.Bytes[w.Span.Start:w.Span.End])
		if e := want[i]; w.Kind != e.kind || w.Owner != e.owner || w.Callee != e.callee || got != e.source {
			t.Errorf("step %d: %+v at %q, want %+v", i, w, got, e)
		}
		if related := ds[0].Related[i]; related != (diag.Related{Role: w.Kind, Span: diag.FromSource(w.Span)}) {
			t.Errorf("related step %d: %+v", i, related)
		}
	}
}

func TestNoallocDependencyContracts(t *testing.T) {
	const assumed = `@assume_noalloc("foreign summary")
@unsafe_call("foreign")
@authority(none)
pub extern(C, "lib") fn assumed() -> u8;`
	const promised = `@noalloc
fn promised() -> u8 { return lib::broken(1); }`
	const broken = `@noalloc
pub fn broken(x: u8) -> u8 { drop(x); return 1; }`
	prog, app, dep := noallocDependencyProgram(t, `
import dep::lib;
`+promised+`
fn run() -> u8 { return lib::assumed(); }
`, broken+"\n"+assumed)

	callerStep := WitnessStep{noallocSpan(t, app, "lib::broken(1)"), "unavailable", "app::a::promised", "dep::lib::broken"}
	brokenStep := WitnessStep{noallocSpan(t, dep, "drop(x)"), "unavailable", "dep::lib::broken", ""}
	foreignCall := WitnessStep{noallocSpan(t, app, "lib::assumed()"), "call", "app::a::run", "dep::lib::assumed"}
	foreignStep := WitnessStep{noallocSpan(t, dep, assumed), "unavailable", "dep::lib::assumed", ""}
	rs, ds := NoallocTarget(prog, macTarget)
	checkDependencyResults(t, prog, rs, []facts.Contract{
		{Owner: "app::a::promised", Declared: true, Status: "unknown"},
		{Owner: "app::a::run", Status: "trust_dependent"},
		{Owner: "dep::lib::broken", Declared: true, Status: "unknown"},
		{Owner: "dep::lib::assumed", Status: "trust_dependent"},
	}, map[string][]WitnessStep{
		"app::a::promised":  {callerStep},
		"app::a::run":       {foreignCall, foreignStep},
		"dep::lib::broken":  {brokenStep},
		"dep::lib::assumed": {foreignStep},
	})
	if len(ds) != 2 {
		t.Fatalf("diagnostics: %+v, want a caller and a dependency COST.0002", ds)
	}
	checkDependencyCost(t, ds[0], "COST.0002", "app::a::promised", noallocSpan(t, app, promised), callerStep)
	checkDependencyCost(t, ds[1], "COST.0002", "dep::lib::broken", noallocSpan(t, dep, broken), brokenStep)
}

func noallocDependencyProgram(t *testing.T, appSource, depSource string) (*Program, *source.File, *source.File) {
	t.Helper()
	prog := program(t, map[string]string{"app::a": appSource})
	dep := program(t, map[string]string{"dep::lib": depSource}).Packages[0]
	dep.Name = "dep"
	depFile := dep.Modules[0].Src
	depFile.Path = "dep/src/lib.pert"
	prog.Packages = append(prog.Packages, dep)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	if ds := Resolve(prog); len(ds) != 0 {
		t.Fatalf("resolve: %v", ds)
	}
	return prog, prog.Packages[0].Modules[0].Src, depFile
}

func noallocSpan(t *testing.T, file *source.File, snippet string) source.Span {
	t.Helper()
	start := strings.Index(string(file.Bytes), snippet)
	if start < 0 {
		t.Fatalf("missing %q in %s", snippet, file.Path)
	}
	return source.Span{File: file, Start: start, End: start + len(snippet)}
}

func checkDependencyResults(t *testing.T, prog *Program, results []NoallocResult, want []facts.Contract, witnesses map[string][]WitnessStep, incomplete ...string) {
	t.Helper()
	var got []facts.Contract
	for _, r := range results {
		owner := r.Func.Module.Path + "::" + r.Func.Name()
		got = append(got, facts.Contract{Owner: owner, Declared: r.Declared, Status: r.Status})
		if !slices.Equal(r.Witness, witnesses[owner]) {
			t.Errorf("%s witness %+v, want %+v", owner, r.Witness, witnesses[owner])
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("results %+v, want %+v", got, want)
	}
	set := Facts(prog, macTarget)
	if !slices.Equal(set.Contracts, want) {
		t.Errorf("contracts %+v, want %+v", set.Contracts, want)
	}
	var incompleteOwners []string
	for edge, marked := range set.Incomplete {
		if edge.Edge == "contract" && marked {
			incompleteOwners = append(incompleteOwners, edge.Owner)
		}
	}
	slices.Sort(incompleteOwners)
	if !slices.Equal(incompleteOwners, incomplete) {
		t.Errorf("incomplete contract owners %v, want %v", incompleteOwners, incomplete)
	}
}

func checkDependencyCost(t *testing.T, d diag.Occurrence, code, owner string, primary source.Span, witness ...WitnessStep) {
	t.Helper()
	if d.Code != code || d.Sev != diag.Error || d.Target != macTarget || d.Span != diag.FromSource(primary) ||
		!strings.HasPrefix(d.Msg, "@noalloc function "+owner+" ") {
		t.Errorf("diagnostic %+v, want %s for %s at %v", d, code, owner, diag.FromSource(primary))
	}
	var related []diag.Related
	for _, step := range witness {
		related = append(related, diag.Related{Role: step.Kind, Span: diag.FromSource(step.Span)})
	}
	if !slices.Equal(d.Related, related) {
		t.Errorf("%s diagnostic related spans %+v, want %+v", owner, d.Related, related)
	}
}

func TestNoallocAllocationPrecedence(t *testing.T) {
	// The card supplies no syntax that proves an allocation request at stage 0.
	// Exercise C27 directly with definite allocation evidence in the graph.
	mod := &Module{Path: "app::a"}
	span := source.Span{File: &source.File{Path: "app/src/a.pert"}}
	owner := &noallocNode{
		fn:    &Func{Module: mod, Fn: &syntax.FnDecl{}},
		id:    "app::a::owner",
		sites: []noallocSite{{span: span, status: noallocUnknown}},
	}
	importer := &noallocNode{fn: &Func{Module: &Module{Path: "app::b"}, Fn: &syntax.FnDecl{}}, id: "app::b::importer"}
	callee := &noallocNode{
		fn:       &Func{Module: mod, Fn: &syntax.FnDecl{}},
		id:       "app::a::callee",
		declared: true,
		sites:    []noallocSite{{span: span, status: noallocMayAllocate}},
		callers:  []noallocCall{{from: owner, span: span}, {from: importer, span: span}},
	}
	nodes := []*noallocNode{owner, importer, callee}
	propagateNoalloc(nodes)
	chooseNoallocWitnesses(nodes)
	if owner.status != noallocMayAllocate || owner.distance != 2 || owner.next != callee || callee.first.Kind != "allocation" {
		t.Errorf("owner: %+v, callee: %+v", owner, callee)
	}
	if importer.status != noallocUnknown || importer.distance != 1 || importer.first.Kind != "unavailable" {
		t.Errorf("importer: %+v", importer)
	}
}

func TestNoallocStageZeroSites(t *testing.T) {
	cases := []struct{ name, body, status, site string }{
		{"typed intrinsic and constructor", `fn f() -> Option<u8> { return Some(convert<u8>(1)); }`, "verified", ""},
		{"trusted body alone", `@trusted("local obligation") fn f() {}`, "verified", ""},
		{"trusted intrinsic", `@trusted("local obligation") fn f(p: RawPtr<u8>) { raw_store(p, 1); }`, "trust_dependent", "raw_store(p, 1)"},
		{"unknown takes precedence over trust", `@trusted("local obligation") fn f(p: RawPtr<u8>, x: u8) { raw_store(p, 1); drop(x); }`, "unknown", "drop(x)"},
		{"proof needs cleanup", `fn f(x: u8) { drop(x); }`, "unknown", "drop(x)"},
		{"allocation intrinsic", `fn f(a: Allocator) { _ = alloc_bytes(a, 10, 0); }`, "may_allocate", "alloc_bytes(a, 10, 0)"},
		{"allocation intrinsic empty", `fn f(a: Allocator) { _ = alloc_bytes(a, 0, 0); }`, "verified", ""},
		{"copy allocation intrinsic", `fn f(a: Allocator, src: Bytes) { _ = copy_bytes(a, src); }`, "may_allocate", "copy_bytes(a, src)"},
		{"buffer", `fn f(b: Buffer) { _ = b; }`, "verified", ""},
		{"wrapped buffer", `struct Buffers { value: Option<Buffer> } fn f(b: Buffers) { _ = b; }`, "verified", ""},
		{"function value", `fn g() {} fn f() { let cb = g; cb(); }`, "verified", ""}, // C32 (T162): a direct call to g
		{"function parameter", `fn f(cb: fn()) { cb(); }`, "unknown", "cb()"},
		{"function value formation", `fn g() {} fn f() -> fn() { return g; }`, "verified", ""},
		{"indirect call", `fn g() {} fn callback() -> fn() { return g; } fn f() { callback()(); }`, "unknown", "callback()()"},
		{"spawn", `fn worker() {} fn f(t: Threads) { thread::spawn(t, worker()) as _ {} else (_) {} }`, "may_allocate", "thread::spawn(t, worker()) as _ {} else (_) {}"},
		{"both branches", `fn f(x: u8) { if false { drop(x); } }`, "unknown", "drop(x)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs, codes := noallocOf(t, map[string]string{"app::a": tc.body})
			got := rs["app::a::f"]
			if got.Status != tc.status || codes != "" {
				t.Fatalf("status %q with diagnostics %q, want %s", got.Status, codes, tc.status)
			}
			if tc.site == "" {
				if len(got.Witness) != 0 {
					t.Errorf("unexpected witness: %+v", got.Witness)
				}
				return
			}
			kind := "unavailable"
			if tc.status == "may_allocate" {
				kind = "allocation"
			}
			if len(got.Witness) != 1 || got.Witness[0].Kind != kind {
				t.Fatalf("witness: %+v", got.Witness)
			}
			span := got.Witness[0].Span
			if text := string(span.File.Bytes[span.Start:span.End]); text != tc.site {
				t.Errorf("witness site %q, want %q", text, tc.site)
			}
		})
	}
}

// C1, C27, E10-E13: a trap writes a constant record and aborts without
// allocating, so each trapping operation leaves a promise verified.
func TestNoallocTrapsAreAllocationFree(t *testing.T) {
	bodies := map[string]string{
		"add":          `fn f(x: u8, y: u8) -> u8 { return x + y; }`,
		"sub":          `fn f(x: u8, y: u8) -> u8 { return x - y; }`,
		"mul":          `fn f(x: u8, y: u8) -> u8 { return x * y; }`,
		"div":          `fn f(x: u8, y: u8) -> u8 { return x / y; }`,
		"rem":          `fn f(x: u8, y: u8) -> u8 { return x % y; }`,
		"shl":          `fn f(x: u8, y: u8) -> u8 { return x << y; }`,
		"shr":          `fn f(x: u8, y: u8) -> u8 { return x >> y; }`,
		"compound":     `fn f(x: u8) -> u8 { var y = x; y += x; y <<= 1; return y; }`,
		"negate":       `fn f(x: i8) -> i8 { return -x; }`,
		"index":        `fn f(a: [u8; 4], i: usize) -> u8 { return a[i]; }`,
		"assert":       `fn f(x: u8) { assert(x == 1); }`,
		"assert_eq":    `fn f(x: u8) { assert_eq(x, 1); }`,
		"unreachable":  `fn f() { unreachable(); }`,
		"local callee": `fn f(x: u8) -> u8 { return g(x); } fn g(x: u8) -> u8 { return x + 1; }`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			rs, codes := noallocOf(t, map[string]string{"app::a": "@noalloc\n" + body})
			if got := rs["app::a::f"]; !got.Declared || got.Status != "verified" || len(got.Witness) != 0 || codes != "" {
				t.Errorf("%+v with diagnostics %q, want verified", got, codes)
			}
		})
	}
}

// C7: a trap-free callee of another module without @noalloc stays unknown.
func TestNoallocForeignModuleCalleeStaysUnknown(t *testing.T) {
	rs, codes := noallocOf(t, map[string]string{
		"app::codec": `pub fn decode(x: u8) -> u8 { return x + 1; }`,
		"app::hot":   "import app::codec;\n@noalloc\npub fn hot(x: u8) -> u8 { return codec::decode(x); }",
	})
	got := rs["app::hot::hot"]
	if got.Status != "unknown" || codes != "COST.0002" || len(got.Witness) != 1 ||
		got.Witness[0].Kind != "unavailable" || got.Witness[0].Callee != "app::codec::decode" {
		t.Errorf("%+v with diagnostics %q", got, codes)
	}
	if decode := rs["app::codec::decode"]; decode.Status != "verified" {
		t.Errorf("decode %+v", decode)
	}
}
