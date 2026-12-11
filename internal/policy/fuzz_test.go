package policy

import (
	"strconv"
	"testing"
	"time"

	"pert/internal/facts"
	"pert/internal/source"
	"pert/internal/testutil"
)

// FuzzParse checks that policy parsing terminates without panicking.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"schema 1.0; select a = Module where under(app::x);",
		"schema 1.0; rule r every a must not exists(imports, under(to, app::os)) because \"x\";",
		"schema 1.0; exempt r at trust app::f k {A} because \"x\";",
		"schema 1.0; select a = Decl where (not (x", "schema", "schema 1.0; exempt r at call a -> ",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		done := make(chan struct{})
		go func() {
			Parse(&source.File{Path: "p.rules", Bytes: []byte(s)})
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("no termination on %q", s)
		}
	})
}

func FuzzEvaluate(f *testing.F) {
	const rules = `schema 1.0;
select modules = Module;
select decls = Decl;
rule imports_rule every modules must not exists(imports, to == app::os) because "imports";
rule calls_rule every decls must not exists(calls, to == app::os::f1) because "calls";
rule params_rule every decls must not exists(params, exposes_io) because "parameters";
rule contract_rule every decls must exists(contract, declared and status == verified) because "contracts";
rule trust_rule every modules must not exists(sites, true) because "trust";
`
	// These seeds exercise both empty selections and all five fact edges.
	seed := []byte{0x7f, 0x40, 0x12, 0x0f, 0x23, 0x55}
	f.Add([]byte(rules), []byte{})
	f.Add([]byte(rules), seed)
	testutil.FuzzFixtures(f, "*.rules", func(_ string, data []byte) { f.Add(data, seed) })
	f.Fuzz(func(t *testing.T, data, input []byte) {
		file, ds := Parse(&source.File{Path: "policy.rules", Bytes: data})
		if len(ds) != 0 {
			return
		}
		files := []*File{file}
		if len(Check("app", files)) != 0 {
			return
		}
		Evaluate("app", files, generatedFacts(input))
	})
}

// generatedFacts varies checked fact rows, unsure subjects and incomplete
// edges (P8, P11-P14, P24), with bounded size for each input.
func generatedFacts(input []byte) *facts.Set {
	set := &facts.Set{Incomplete: make(map[facts.EdgeKey]bool)}
	modules := []string{"app::codec::hot", "app::os", "app::ui", "shop::domain", "shop::store"}
	paths := []string{"src/codec/hot.pert", "src/os.pert", "src/ui.pert", "src/domain.pert", "src/store.pert"}
	input = input[:min(len(input), 24)]
	modules = modules[:min(len(input), len(modules))]
	for i, id := range modules {
		set.Modules = append(set.Modules, facts.Module{ID: id, Path: paths[i], Uncertain: input[i]&0x80 != 0})
	}
	for i, flags := range input {
		module := i % len(modules)
		id := modules[module]
		decl := id + "::f" + strconv.Itoa(i)
		visibility := facts.Visibilities[i%len(facts.Visibilities)]
		set.Decls = append(set.Decls, facts.Decl{
			ID: decl, Module: id, Kind: "fn", Visibility: visibility, Exported: visibility == "pub",
			Signature: "fn()", HasSignature: flags&0x40 != 0, Uncertain: flags&0x80 != 0,
		})
		site := source.Span{File: &source.File{Path: paths[module], Bytes: input}, Start: i, End: i + 1}
		if flags&1 != 0 {
			to := modules[(i+1)%len(modules)]
			set.Imports = append(set.Imports, facts.Import{Owner: id, To: to, Site: site})
		}
		if flags&2 != 0 {
			var to string
			if flags&0x40 != 0 {
				next := (i + 1) % len(input)
				to = modules[next%len(modules)] + "::f" + strconv.Itoa(next)
			}
			set.Calls = append(set.Calls, facts.Call{Owner: decl, To: to, Site: site})
		}
		if flags&4 != 0 {
			io := flags&0x40 != 0
			var authority []string
			if io {
				authority = []string{"Stdin"}
			}
			set.Params = append(set.Params, facts.Param{Owner: decl, Type: "u32", Authority: authority, ExposesIO: io})
		}
		if flags&8 != 0 {
			status := facts.NoallocStatus[int(flags>>4)%len(facts.NoallocStatus)]
			set.Contracts = append(set.Contracts, facts.Contract{Owner: decl, Declared: flags&0x40 != 0, Status: status})
		}
		if flags&16 != 0 {
			kind := facts.TrustKinds[int(flags>>5)%len(facts.TrustKinds)]
			set.Trusts = append(set.Trusts, facts.Trust{Owner: decl, Kind: kind, Assumptions: "fixture", Site: site})
		}
		if flags&32 != 0 {
			for _, edge := range []string{"params", "calls", "contract", "sites"} {
				set.Incomplete[facts.EdgeKey{Edge: edge, Owner: decl}] = true
			}
			for _, edge := range []string{"imports", "sites"} {
				set.Incomplete[facts.EdgeKey{Edge: edge, Owner: id}] = true
			}
		}
	}
	return set
}
