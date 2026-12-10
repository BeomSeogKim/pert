package check

import (
	"os"
	"strings"
	"testing"

	"pert/internal/facts"
)

func noallocOf(t *testing.T, mods map[string]string) (map[string]NoallocResult, string) {
	t.Helper()
	prog := program(t, mods)
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	Resolve(prog)
	rs, ds := Noalloc(prog)
	m := map[string]NoallocResult{}
	for _, r := range rs {
		m[r.Func.Module.Path+"::"+r.Func.Name()] = r
	}
	var c []string
	for _, d := range ds {
		c = append(c, d.Code)
	}
	return m, strings.Join(c, " ")
}

func TestGivenNoallocMilestone(t *testing.T) {
	hot, _ := os.ReadFile("../syntax/testdata/hot.pert")
	abi, _ := os.ReadFile("../syntax/testdata/abi.pert")
	mods := map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)}
	rs, c := noallocOf(t, mods)
	if c != "" {
		t.Fatalf("diagnostics %q", c)
	}
	if r := rs["app::codec::hot::decode"]; !r.Declared || r.Status != "verified" {
		t.Errorf("decode %+v", r)
	}
	if r := rs["app::os::decoder_abi::decode_c"]; !r.Declared || r.Status != "trust_dependent" {
		t.Errorf("decode_c %+v", r)
	}
	prog := program(t, mods)
	Collect(prog)
	Resolve(prog)
	set := Facts(prog, "aarch64-apple-darwin")
	if set.Incomplete[facts.EdgeKey{Edge: "contract", Owner: "app::codec::hot::decode"}] {
		t.Error("contract edges are complete now")
	}
	found := false
	for _, ct := range set.Contracts {
		if ct.Owner == "app::codec::hot::decode" && ct.Declared && ct.Status == "verified" {
			found = true
		}
	}
	if !found {
		t.Errorf("contracts %+v", set.Contracts)
	}
}

func TestGivenNoallocCases(t *testing.T) {
	cases := []struct {
		mods   map[string]string
		fn     string
		status string
		codes  string
	}{
		{map[string]string{"app::a": "@noalloc\nfn f() -> u8 { return g(); }\nfn g() -> u8 { return 1; }"}, "app::a::f", "verified", ""},
		{map[string]string{"app::a": "@noalloc\nfn f() -> u8 { return f(); }"}, "app::a::f", "verified", ""},
		{map[string]string{"app::a": "import app::b;\n@noalloc\nfn f() -> u8 { return b::g(); }", "app::b": "pub fn g() -> u8 { return 1; }"}, "app::a::f", "unknown", "COST.0002"},
		{map[string]string{"app::a": "import app::b;\n@noalloc\nfn f() -> u8 { return b::g(); }", "app::b": "@noalloc\npub fn g() -> u8 { return 1; }"}, "app::a::f", "verified", ""},
		{map[string]string{"app::a": "@unsafe_call(\"p\")\n@authority(none)\nextern(C, \"libc\") fn h() -> u8;\n@noalloc\nfn f() -> u8 { return h(); }"}, "app::a::f", "unknown", "COST.0002"},
		{map[string]string{"app::a": "@unsafe_call(\"p\")\n@authority(none)\n@assume_noalloc(\"pure\")\nextern(C, \"libc\") fn h() -> u8;\n@noalloc\nfn f() -> u8 { return h(); }"}, "app::a::f", "trust_dependent", ""},
		{map[string]string{"app::a": "fn f() -> u8 { return 1; }"}, "app::a::f", "verified", ""},
	}
	for i, c := range cases {
		rs, codes := noallocOf(t, c.mods)
		if r := rs[c.fn]; r.Status != c.status || codes != c.codes {
			t.Errorf("case %d: got %s %q, want %s %q", i, r.Status, codes, c.status, c.codes)
		}
	}
}
