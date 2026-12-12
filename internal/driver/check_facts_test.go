package driver

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
)

// J6, S32, J11, J17: the adapter supplies facts for Rust modules, which
// the Pert loader cannot see, and is called only after pin verification.
func TestFactSourcePlanValidation(t *testing.T) {
	tc := fixtureToolchain(t)
	const entry = "app::os::decoder_abi"
	const target = "aarch64-apple-darwin"
	for _, test := range []struct {
		name, kind, planEntry, module, declKind, deadline string
		missingLock, failedSource                         bool
		outcome, code, message                            string
	}{
		{name: "library", kind: "static_library", module: entry, outcome: "satisfied"},
		{name: "absent-entry", kind: "static_library", module: "app::other", outcome: "invalid_invocation", code: "PLAN.0014", message: "names absent entry module"},
		{name: "foreign-entry", kind: "static_library", planEntry: "dep::abi", module: "dep::abi", outcome: "invalid_invocation", code: "PLAN.0014"},
		{name: "executable", kind: "executable", module: entry, declKind: "fn", outcome: "satisfied"},
		{name: "missing-main", kind: "executable", module: entry, declKind: "const", outcome: "invalid_invocation", code: "PLAN.0014", message: "has no main function"},
		{name: "unknown-fixture-deadline", deadline: "app/fixtures/absent", outcome: "invalid_invocation", code: "PLAN.0016"},
		{name: "function-test-deadline", deadline: entry + "::example", outcome: "satisfied"},
		{name: "missing-lock", kind: "static_library", missingLock: true, outcome: "missing_prerequisite", code: "PLAN.0020"},
		{name: "failed-fact-source", kind: "static_library", failedSource: true, outcome: "violated", code: "TOOL.0011"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "src", "os"), 0o755); err != nil {
				t.Fatal(err)
			}
			const rustPath = "src/os/decoder_abi.rs"
			writeFile(t, filepath.Join(dir, rustPath), "fn main() {}\n")
			p := strings.TrimSuffix(fixturePlan, "}")
			if test.kind != "" {
				entryID := test.planEntry
				if entryID == "" {
					entryID = entry
				}
				p += `,"products":[{"name":"record","kind":"` + test.kind + `","entry":"` + entryID + `"}]`
			}
			if test.deadline != "" {
				p += `,"tests":{"deadlines":{"` + test.deadline + `":100}}`
			}
			writeFile(t, filepath.Join(dir, "build.plan.json"), p+"}")
			if !test.missingLock {
				writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
			}
			calls := 0
			r := CheckWith(dir, Options{FactSource: func(gotDir, gotTarget string) (*facts.Set, []diag.Occurrence, error) {
				calls++
				if gotDir != dir || gotTarget != target {
					t.Fatalf("unexpected fact request for %s, target %s", gotDir, gotTarget)
				}
				if test.failedSource {
					return nil, nil, errors.New("failed to read facts")
				}
				set := &facts.Set{Target: target}
				if test.module != "" {
					set.Modules = []facts.Module{{ID: test.module, Path: "app/" + rustPath}}
				}
				if test.declKind != "" {
					set.Decls = []facts.Decl{{ID: entry + "::main", Module: entry, Kind: test.declKind}}
				}
				return set, nil, nil
			}})
			if r.Outcome != test.outcome || (test.code == "" && len(r.Diagnostics) != 0) ||
				(test.code != "" && (len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != test.code ||
					!strings.Contains(r.Diagnostics[0].Msg, test.message))) {
				t.Errorf("outcome %s, diagnostics %v; want %s, %q", r.Outcome, r.Diagnostics, test.outcome, test.code)
			}
			wantCalls := 1
			if test.missingLock || test.code == "PLAN.0016" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Errorf("fact source called %d times, want %d", calls, wantCalls)
			}
		})
	}
}

// P9, J22–J25: hand-built fact rows for the milestone clean package and
// its rule fixtures yield the same policy, rule and item records as the
// Pert checker's own rows.
func TestCheckWithFactSource(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	owner := filepath.Join(milestoneDir, "clean")
	const target = "aarch64-apple-darwin"

	files := make(map[string]*source.File)
	span := func(logical string, start, end int) source.Span {
		f := files[logical]
		if f == nil {
			data, err := os.ReadFile(filepath.Join(owner, filepath.FromSlash(strings.TrimPrefix(logical, "app/"))))
			if err != nil {
				t.Fatal(err)
			}
			f = &source.File{Path: logical, Bytes: data}
			files[logical] = f
		}
		return source.Span{File: f, Start: start, End: end}
	}
	none := "[null,null,null]"
	hot, abi := "app/src/codec/hot.pert", "app/src/os/decoder_abi.pert"
	sets := map[string]func() *facts.Set{
		".": func() *facts.Set {
			return &facts.Set{
				Modules: []facts.Module{{ID: "app::codec::hot", Path: hot}, {ID: "app::os::decoder_abi", Path: abi}},
				Decls: []facts.Decl{
					{ID: "app::codec::hot::DecodeError", Module: "app::codec::hot", Kind: "enum", Visibility: "pub", Span: span(hot, 0, 53)},
					{ID: "app::codec::hot::decode", Module: "app::codec::hot", Kind: "fn", Visibility: "pub", Span: span(hot, 55, 589)},
					{ID: "app::os::decoder_abi::decode_c", Module: "app::os::decoder_abi", Kind: "fn", Visibility: "private", Exported: true, Span: span(abi, 25, 861)},
				},
				Params: []facts.Param{
					{Owner: "app::codec::hot::decode", Index: 0, Type: "Bytes"},
					{Owner: "app::codec::hot::decode", Index: 1, Type: "u32"},
					{Owner: "app::os::decoder_abi::decode_c", Index: 0, Type: "RawPtr<u8>"},
					{Owner: "app::os::decoder_abi::decode_c", Index: 1, Type: "usize"},
					{Owner: "app::os::decoder_abi::decode_c", Index: 2, Type: "u32"},
					{Owner: "app::os::decoder_abi::decode_c", Index: 3, Type: "RawPtr<RawPtr<u8>>"},
					{Owner: "app::os::decoder_abi::decode_c", Index: 4, Type: "RawPtr<usize>"},
				},
				Imports: []facts.Import{{Owner: "app::os::decoder_abi", To: "app::codec::hot", Site: span(abi, 0, 23)}},
				Calls:   []facts.Call{{Owner: "app::os::decoder_abi::decode_c", To: "app::codec::hot::decode", Site: span(abi, 514, 539)}},
				Contracts: []facts.Contract{
					{Owner: "app::codec::hot::decode", Declared: true, Status: "verified"},
					{Owner: "app::os::decoder_abi::decode_c", Declared: true, Status: "trust_dependent"},
				},
				Trusts: []facts.Trust{
					{Site: span(abi, 25, 861), Owner: "app::os::decoder_abi::decode_c", Kind: "trusted_fn", Assumptions: none},
					{Site: span(abi, 477, 502), Owner: "app::os::decoder_abi::decode_c", Kind: "unchecked_op", Assumptions: none},
					{Site: span(abi, 573, 600), Owner: "app::os::decoder_abi::decode_c", Kind: "unchecked_op", Assumptions: none},
					{Site: span(abi, 588, 599), Owner: "app::os::decoder_abi::decode_c", Kind: "unchecked_op", Assumptions: none},
					{Site: span(abi, 614, 640), Owner: "app::os::decoder_abi::decode_c", Kind: "unchecked_op", Assumptions: none},
				},
			}
		},
		"fixtures/layers/pass": func() *facts.Set {
			p := "app/fixtures/layers/pass/src/codec/layers.pert"
			return &facts.Set{
				Modules:   []facts.Module{{ID: "app::codec::layers", Path: p}},
				Decls:     []facts.Decl{{ID: "app::codec::layers::local", Module: "app::codec::layers", Kind: "fn", Visibility: "private", Span: span(p, 0, 13)}},
				Contracts: []facts.Contract{{Owner: "app::codec::layers::local", Status: "verified"}},
			}
		},
		"fixtures/layers/fail": func() *facts.Set {
			p, q := "app/fixtures/layers/fail/src/codec/layers.pert", "app/fixtures/layers/fail/src/os/example.pert"
			return &facts.Set{
				Modules: []facts.Module{{ID: "app::codec::layers", Path: p}, {ID: "app::os::example", Path: q}},
				Decls: []facts.Decl{
					{ID: "app::codec::layers::header_size", Module: "app::codec::layers", Kind: "fn", Visibility: "private", Span: span(p, 93, 155)},
					{ID: "app::os::example::header_size", Module: "app::os::example", Kind: "const", Visibility: "pub", Span: span(q, 0, 33)},
				},
				Imports:   []facts.Import{{Owner: "app::codec::layers", To: "app::os::example", Site: span(p, 0, 24)}},
				Contracts: []facts.Contract{{Owner: "app::codec::layers::header_size", Status: "verified"}},
			}
		},
		"fixtures/hot/pass": func() *facts.Set {
			p := "app/fixtures/hot/pass/src/codec/hot.pert"
			return &facts.Set{
				Modules:   []facts.Module{{ID: "app::codec::hot", Path: p}},
				Decls:     []facts.Decl{{ID: "app::codec::hot::decode", Module: "app::codec::hot", Kind: "fn", Visibility: "pub", Span: span(p, 0, 27)}},
				Contracts: []facts.Contract{{Owner: "app::codec::hot::decode", Declared: true, Status: "verified"}},
			}
		},
		"fixtures/hot/fail": func() *facts.Set {
			p := "app/fixtures/hot/fail/src/codec/hot.pert"
			return &facts.Set{
				Modules:   []facts.Module{{ID: "app::codec::hot", Path: p}},
				Decls:     []facts.Decl{{ID: "app::codec::hot::decode", Module: "app::codec::hot", Kind: "fn", Visibility: "pub", Span: span(p, 0, 18)}},
				Contracts: []facts.Contract{{Owner: "app::codec::hot::decode", Status: "verified"}},
			}
		},
		"fixtures/trust/pass": func() *facts.Set {
			p := "app/fixtures/trust/pass/src/codec/trust.pert"
			return &facts.Set{
				Modules:   []facts.Module{{ID: "app::codec::trust", Path: p}},
				Decls:     []facts.Decl{{ID: "app::codec::trust::safe", Module: "app::codec::trust", Kind: "fn", Visibility: "private", Span: span(p, 0, 12)}},
				Contracts: []facts.Contract{{Owner: "app::codec::trust::safe", Status: "verified"}},
			}
		},
		"fixtures/trust/fail": func() *facts.Set {
			p := "app/fixtures/trust/fail/src/codec/trust.pert"
			return &facts.Set{
				Modules:   []facts.Module{{ID: "app::codec::trust", Path: p}},
				Decls:     []facts.Decl{{ID: "app::codec::trust::trusted", Module: "app::codec::trust", Kind: "fn", Visibility: "private", Span: span(p, 0, 100)}},
				Contracts: []facts.Contract{{Owner: "app::codec::trust::trusted", Status: "verified"}},
				Trusts:    []facts.Trust{{Site: span(p, 0, 100), Owner: "app::codec::trust::trusted", Kind: "trusted_fn", Assumptions: none}},
			}
		},
	}

	called := make(map[string]bool)
	supply := func(pkgDir, got string) (*facts.Set, []diag.Occurrence, error) {
		rel, err := filepath.Rel(owner, pkgDir)
		build := sets[filepath.ToSlash(rel)]
		if err != nil || build == nil || got != target {
			t.Fatalf("unexpected fact request for %s, target %s", pkgDir, got)
		}
		called[filepath.ToSlash(rel)] = true
		set := build()
		set.Target = target
		set.Incomplete = map[facts.EdgeKey]bool{}
		return set, nil, nil
	}

	records := func(opts Options) (string, string) {
		r := CheckWith(owner, opts)
		var text bytes.Buffer
		if err := r.WriteText(&text); err != nil {
			t.Fatal(err)
		}
		var kept []string
		for _, line := range strings.Split(text.String(), "\n") {
			kind, _, _ := strings.Cut(line, "\t")
			if kind == "policy" || kind == "rule" || kind == "item" {
				kept = append(kept, line)
			}
		}
		return r.Outcome, strings.Join(kept, "\n")
	}
	wantOutcome, want := records(Options{})
	gotOutcome, got := records(Options{FactSource: supply})
	if len(called) != len(sets) {
		t.Errorf("fact source served %d of %d packages", len(called), len(sets))
	}
	if gotOutcome != wantOutcome {
		t.Errorf("outcome %q, want %q", gotOutcome, wantOutcome)
	}
	if got != want {
		t.Errorf("records differ\n got:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(want, `kind="rule_fixture"`) || strings.Count(want, "\nrule\t") != 3 {
		t.Errorf("unexpected Pert records:\n%s", want)
	}
}
