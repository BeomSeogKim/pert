package check

import (
	"reflect"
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
	prog := program(t, map[string]string{"app::a": `
import dep::lib;
@noalloc
fn promised() -> u8 { return lib::broken(1); }
fn run() -> u8 { return lib::assumed(); }
`})
	dep := program(t, map[string]string{"dep::lib": `
@noalloc
pub fn broken(x: u8) -> u8 { drop(x); return 1; }
@assume_noalloc("foreign summary")
@unsafe_call("foreign")
@authority(none)
pub extern(C, "lib") fn assumed() -> u8;
`}).Packages[0]
	dep.Name = "dep"
	dep.Modules[0].Src.Path = "dep/src/lib.pert"
	prog.Packages = append(prog.Packages, dep)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	if ds := Resolve(prog); len(ds) != 0 {
		t.Fatalf("resolve: %v", ds)
	}
	rs, ds := Noalloc(prog)
	if len(rs) != 2 || len(ds) != 1 || ds[0].Code != "COST.0002" {
		t.Fatalf("results: %+v, diagnostics: %+v", rs, ds)
	}
	if r := rs[0]; r.Status != "unknown" || len(r.Witness) != 1 || r.Witness[0].Callee != "dep::lib::broken" || r.Witness[0].Kind != "unavailable" {
		t.Errorf("broken promise: %+v", r)
	}
	if r := rs[1]; r.Status != "trust_dependent" || len(r.Witness) != 2 || r.Witness[1].Owner != "dep::lib::assumed" {
		t.Errorf("foreign assumption: %+v", r)
	}
	want := []facts.Contract{
		{Owner: "app::a::promised", Declared: true, Status: "unknown"},
		{Owner: "app::a::run", Status: "trust_dependent"},
	}
	if got := Facts(prog, "aarch64-apple-darwin").Contracts; !reflect.DeepEqual(got, want) {
		t.Errorf("contracts %+v, want %+v", got, want)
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
