package check

import (
	"fmt"
	"reflect"
	"testing"

	"pert/internal/facts"
)

func factsOf(t *testing.T, mods map[string]string) (*Program, *facts.Set) {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	for _, d := range Resolve(prog) {
		if d.Code != "NAME.0009" {
			t.Fatalf("resolve: %v", d)
		}
	}
	return prog, Facts(prog, "t")
}

func spanText(prog *Program, mod int, start, end int) string {
	return string(prog.Packages[0].Modules[mod].Src.Bytes[start:end])
}

func TestFactsAbiCounts(t *testing.T) {
	prog, set := milestoneFacts(t)
	var ops []string
	for _, tr := range set.Trusts {
		if tr.Kind == "unchecked_op" {
			ops = append(ops, spanText(prog, 1, tr.Site.Start, tr.Site.End))
		}
	}
	// raw_store(out, ...) starts before the raw_data call it contains.
	want := []string{"raw_read_bytes(src, size)", "raw_store(out, raw_data(v))", "raw_data(v)", "raw_store(out_len, len(v))"}
	if !reflect.DeepEqual(ops, want) {
		t.Errorf("unchecked ops %q", ops)
	}
	for _, tr := range set.Trusts {
		if tr.Assumptions != "[null,null,null]" || len(tr.Authority) != 0 {
			t.Errorf("trust %+v", tr)
		}
		if tr.Kind == "trusted_fn" && spanText(prog, 1, tr.Site.Start, tr.Site.End)[:9] != "@noalloc\n" {
			t.Errorf("trusted_fn site")
		}
	}
	if len(set.Params) != 5+2 {
		t.Errorf("params %+v", set.Params)
	}
	if p := set.Params[2]; p.Owner != "app::codec::hot::decode" && p.Type == "" {
		t.Errorf("param %+v", p)
	}
	// Calls of intrinsics, variants and conversions are not rows.
	for _, c := range set.Calls {
		if c.To == "" && c.Owner == "app::os::decoder_abi::decode_c" {
			t.Errorf("unexpected unknown call %+v", c)
		}
	}
	for _, c := range set.Calls {
		if c.Owner == "app::codec::hot::decode" {
			t.Errorf("hot::decode calls only intrinsics and variants: %+v", c)
		}
	}
}

func TestFactsAuthorityParams(t *testing.T) {
	_, set := factsOf(t, map[string]string{"app::m": `
fn run(out: write Stdout, clock: Clock, n: u32, files: FilesRead) { }
`})
	if len(set.Params) != 4 {
		t.Fatalf("params %+v", set.Params)
	}
	want := []struct {
		auth []string
		io   bool
		typ  string
	}{{[]string{"Stdout"}, true, "(NamedType Path=Stdout)"}, {[]string{"Clock"}, false, "(NamedType Path=Clock)"},
		{nil, false, "(NamedType Path=u32)"}, {[]string{"FilesRead"}, true, "(NamedType Path=FilesRead)"}}
	for i, w := range want {
		p := set.Params[i]
		if p.Index != i || p.Owner != "app::m::run" || len(p.Authority) != len(w.auth) || len(w.auth) > 0 && p.Authority[0] != w.auth[0] || p.ExposesIO != w.io || p.Type != w.typ {
			t.Errorf("param %d %+v", i, p)
		}
	}
}

func TestFactsKindsAndVisibility(t *testing.T) {
	_, set := factsOf(t, map[string]string{"app::m": `
pub struct S { a: u8 }
pub(package) enum E { A }
const K: u8 = 1;
@export("f_c")
extern(C, "c") fn f(x: u32) -> u32;
fn g() { }
`})
	got := []string{}
	for _, d := range set.Decls {
		got = append(got, fmt.Sprintf("%s:%s:%s:%v:%v", d.ID, d.Kind, d.Visibility, d.Exported, d.HasSignature))
	}
	want := []string{
		"app::m::S:struct:pub:false:false", "app::m::E:enum:package:false:false",
		"app::m::K:const:private:false:false", "app::m::f:extern_fn:private:true:false",
		"app::m::g:fn:private:false:false",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decls %q", got)
	}
	contracts := []facts.Contract{
		{Owner: "app::m::f", Status: "unknown"},
		{Owner: "app::m::g", Status: "verified"},
	}
	if !reflect.DeepEqual(set.Contracts, contracts) {
		t.Errorf("contracts %+v, want %+v", set.Contracts, contracts)
	}
	for _, c := range contracts {
		if set.Incomplete[facts.EdgeKey{Edge: "contract", Owner: c.Owner}] {
			t.Errorf("%s contract is incomplete", c.Owner)
		}
	}
	if set.Incomplete[facts.EdgeKey{Edge: "contract", Owner: "app::m::S"}] {
		t.Error("struct has no contract edge")
	}
}

func TestFactsForeignCallAndUnknown(t *testing.T) {
	prog, set := factsOf(t, map[string]string{"app::m": `
@assume_noalloc("libc \"puts\" does not allocate")
@assume_abi("C ABI\\stable")
extern(C, "c") fn puts(x: u32) -> u32;
extern(C, "c") fn bare(x: u32) -> u32;
fn helper(x: u32) -> u32 { return x; }
fn run(cb: fn(u32) -> u32) -> u32 {
    let a = puts(1);
    let b = bare(a);
    let c = helper(b);
    return cb(c);
}
`})
	var calls []string
	for _, c := range set.Calls {
		calls = append(calls, c.Owner+"->"+c.To+" "+spanText(prog, 0, c.Site.Start, c.Site.End))
	}
	want := []string{
		"app::m::run->app::m::puts puts(1)", "app::m::run->app::m::bare bare(a)",
		"app::m::run->app::m::helper helper(b)", "app::m::run-> cb(c)",
	}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("calls %q", calls)
	}
	if len(set.Trusts) != 2 {
		t.Fatalf("trusts %+v", set.Trusts)
	}
	if got := set.Trusts[0].Assumptions; got != `["app::m::puts","libc \"puts\" does not allocate","C ABI\\stable"]` {
		t.Errorf("assumptions %s", got)
	}
	if got := set.Trusts[1].Assumptions; got != `[null,null,null]` {
		t.Errorf("assumptions %s", got)
	}
	for _, tr := range set.Trusts {
		if tr.Kind != "foreign_call" || tr.Owner != "app::m::run" {
			t.Errorf("trust %+v", tr)
		}
	}
}

func TestFactsJSONText(t *testing.T) {
	if got := jsonText("a\"b\\c\n\x7fé"); got != `"a\"b\\c\u000a\u007f`+"é"+`"` {
		t.Errorf("jsonText %s", got)
	}
}

func TestFactsImportSiteWithAttribute(t *testing.T) {
	prog, set := factsOf(t, map[string]string{
		"app::a": "pub fn f() { }",
		"app::b": "// c\n@x\n// note\nimport app::a as z;\nfn g() { z::f(); }",
	})
	if len(set.Imports) != 1 {
		t.Fatalf("imports %+v", set.Imports)
	}
	if s := set.Imports[0].Site; spanText(prog, 1, s.Start, s.End) != "import app::a as z;" {
		t.Errorf("site %q", spanText(prog, 1, s.Start, s.End))
	}
}

func TestFactsOrderAndUnresolvedImport(t *testing.T) {
	_, set := factsOf(t, map[string]string{"app::m": `
fn b() { }
fn a() { b(); b(); }
`})
	if len(set.Calls) != 2 || set.Calls[0].Site.Start >= set.Calls[1].Site.Start {
		t.Errorf("calls %+v", set.Calls)
	}
	if len(set.Imports) != 0 || len(set.Trusts) != 0 {
		t.Errorf("rows %+v %+v", set.Imports, set.Trusts)
	}
}
