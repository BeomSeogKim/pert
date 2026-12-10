package check

import (
	"os"
	"strings"
	"testing"

	"pert/internal/facts"
)

func milestoneFacts(t *testing.T) (*Program, *facts.Set) {
	t.Helper()
	hot, _ := os.ReadFile("../syntax/testdata/hot.pert")
	abi, _ := os.ReadFile("../syntax/testdata/abi.pert")
	prog := program(t, map[string]string{"app::codec::hot": string(hot), "app::os::decoder_abi": string(abi)})
	if ds := Collect(prog); len(ds) != 0 {
		t.Fatalf("collect: %v", ds)
	}
	for _, d := range Resolve(prog) {
		if d.Code != "NAME.0009" {
			t.Fatalf("resolve: %v", d)
		}
	}
	return prog, Facts(prog, "aarch64-apple-darwin")
}

func TestGivenFactsMilestone(t *testing.T) {
	prog, set := milestoneFacts(t)
	if set.Target != "aarch64-apple-darwin" || len(set.Modules) != 2 || set.Modules[0].ID != "app::codec::hot" ||
		set.Modules[0].Path != "app/src/codec/hot.pert" {
		t.Errorf("modules %+v", set.Modules)
	}
	decls := map[string]facts.Decl{}
	for _, d := range set.Decls {
		decls[d.ID] = d
	}
	dec := decls["app::codec::hot::decode"]
	if dec.Kind != "fn" || dec.Visibility != "pub" || dec.Exported || dec.Module != "app::codec::hot" {
		t.Errorf("decode %+v", dec)
	}
	src := string(prog.Packages[0].Modules[0].Src.Bytes)
	if !strings.HasPrefix(src[dec.Span.Start:dec.Span.End], "@noalloc") {
		t.Errorf("decode span starts %q", src[dec.Span.Start:min(dec.Span.End, dec.Span.Start+20)])
	}
	if c := decls["app::os::decoder_abi::decode_c"]; !c.Exported || c.Kind != "fn" {
		t.Errorf("decode_c %+v", c)
	}
	if e := decls["app::codec::hot::DecodeError"]; e.Kind != "enum" || e.Visibility != "pub" {
		t.Errorf("DecodeError %+v", e)
	}
	if len(set.Imports) != 1 || set.Imports[0].Owner != "app::os::decoder_abi" || set.Imports[0].To != "app::codec::hot" {
		t.Errorf("imports %+v", set.Imports)
	}
	abiSrc := string(prog.Packages[0].Modules[1].Src.Bytes)
	if site := set.Imports[0].Site; !strings.HasPrefix(abiSrc[site.Start:site.End], "import") || !strings.HasSuffix(abiSrc[site.Start:site.End], ";") {
		t.Errorf("import site %q", abiSrc[site.Start:site.End])
	}
	kinds := map[string]int{}
	for _, tr := range set.Trusts {
		if tr.Owner != "app::os::decoder_abi::decode_c" {
			t.Errorf("trust owner %s", tr.Owner)
		}
		kinds[tr.Kind]++
	}
	if kinds["trusted_fn"] != 1 || kinds["unchecked_op"] < 3 || kinds["foreign_call"] != 0 {
		t.Errorf("trust kinds %v", kinds)
	}
	called := false
	for _, c := range set.Calls {
		if c.Owner == "app::os::decoder_abi::decode_c" && c.To == "app::codec::hot::decode" {
			called = true
		}
	}
	if !called {
		t.Errorf("calls %+v", set.Calls)
	}
	contracts := map[string]facts.Contract{}
	for _, c := range set.Contracts {
		contracts[c.Owner] = c
		if set.Incomplete[facts.EdgeKey{Edge: "contract", Owner: c.Owner}] {
			t.Errorf("%s contract is incomplete", c.Owner)
		}
	}
	for owner, status := range map[string]string{
		"app::codec::hot::decode": "verified", "app::os::decoder_abi::decode_c": "trust_dependent",
	} {
		if c := contracts[owner]; !c.Declared || c.Status != status {
			t.Errorf("contract %+v, want declared %s", c, status)
		}
	}
}
