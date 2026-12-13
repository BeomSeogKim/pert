package driver

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

// C47, C52, D3 and V33–V35: both wire formats preserve the selected path
// and report every reached allocation basis, including through a cycle.
func TestNoallocWitnessAssumptions(t *testing.T) {
	fixtureToolchain(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "build.plan.json"), `{
		"schema":"1.0", "package":"app", "toolchain":"test",
		"targets":[{"id":"aarch64-apple-darwin"}]
	}`)
	const query = `@noalloc fn query() { lib::h(true); }`
	const overridden = `@noalloc fn overridden(cb: fn()) { query(); cb(); }`
	const verified = `@noalloc fn verified() {}`
	const root = "import app::lib;\n" + query + "\n" + overridden + "\n" + verified + "\n"
	const alpha = `@assume_noalloc("α \"proof\"") @unsafe_call("call contract") @authority(none) @assume_abi("alpha ABI")
extern(C, "alpha") fn alpha();`
	const beta = `@assume_noalloc("beta \\ proof") @unsafe_call("call contract") @authority(none) @assume_abi("beta ABI")
extern(C, "beta") fn beta();`
	const library = alpha + "\n" + beta + `
@assume_noalloc("unrelated") @unsafe_call("call contract") @authority(none) @assume_abi("decoy ABI")
extern(C, "decoy") fn decoy();
@noalloc @trusted("wrapper") pub fn h(flag: bool) {
    (beta)();
    if flag { recur(); }
}
@trusted("recursive wrapper") fn recur() {
    alpha();
    beta();
    h(false);
}
`
	writeSource(t, dir, "src/root.pert", root)
	writeSource(t, dir, "src/lib.pert", library)
	if p := Plan(dir, []string{"--write-lock"}); p.Outcome != "resolved" {
		t.Fatalf("plan --write-lock: %s; diagnostics: %+v", p.Outcome, p.Diagnostics)
	}

	span := func(path, source, snippet string) diag.Span {
		t.Helper()
		if strings.Count(source, snippet) != 1 {
			t.Fatalf("%s: expected one span for %q", path, snippet)
		}
		start := strings.Index(source, snippet)
		return diag.Span{Path: path, Start: start, End: start + len(snippet)}
	}
	const rootPath, libPath = "app/src/root.pert", "app/src/lib.pert"
	const queryID, hID, betaID = "app::root::query", "app::lib::h", "app::lib::beta"
	betaSpan := span(libPath, library, beta)
	assumptions := []map[string]any{
		{"owner": "app::lib::alpha", "span": span(libPath, library, alpha), "basis": `α "proof"`},
		{"owner": betaID, "span": betaSpan, "basis": `beta \ proof`},
	}
	betaTerminal := map[string]any{"kind": "unavailable", "owner": betaID, "span": betaSpan}
	cases := []struct {
		name, id, status     string
		span                 diag.Span
		declared             bool
		witness, assumptions []map[string]any
	}{
		{"verified", "app::root::verified", "verified", span(rootPath, root, verified), true,
			[]map[string]any{}, []map[string]any{}},
		{"recursive", queryID, "trust_dependent", span(rootPath, root, query), true,
			[]map[string]any{
				{"kind": "call", "owner": queryID, "callee": hID, "span": span(rootPath, root, "lib::h(true)")},
				{"kind": "call", "owner": hID, "callee": betaID, "span": span(libPath, library, "(beta)()")},
				betaTerminal,
			}, assumptions},
		{"overridden", "app::root::overridden", "unknown", span(rootPath, root, overridden), true,
			[]map[string]any{{"kind": "unavailable", "owner": "app::root::overridden", "span": span(rootPath, root, "cb()")}}, assumptions},
		{"foreign", betaID, "trust_dependent", betaSpan, false, []map[string]any{betaTerminal}, assumptions[1:]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Query(dir, []string{"noalloc-witness", tc.id})
			if r.Outcome != "answered" || result.ExitStatus(r.Outcome) != 0 || !r.End.Complete {
				t.Fatalf("query: %s, complete=%t; diagnostics: %+v", r.Outcome, r.End.Complete, r.Diagnostics)
			}
			planID, ok := r.PlanID.(string)
			if !ok || !strings.HasPrefix(planID, "sha256:") {
				t.Fatalf("query plan ID: %v", r.PlanID)
			}
			want := map[string]any{
				"kind": "noalloc-witness", "id": tc.id, "span": tc.span, "scope": planID + " aarch64-apple-darwin debug",
				"data": map[string]any{"declared": tc.declared, "status": tc.status, "witness": tc.witness, "assumptions": tc.assumptions},
			}
			checkNoallocWitnessRendering(t, r, want)
		})
	}
}

func checkNoallocWitnessRendering(t *testing.T, r *result.Result, want map[string]any) {
	t.Helper()
	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]any
	if err := json.Unmarshal(encoded, &expected); err != nil {
		t.Fatal(err)
	}

	var wire bytes.Buffer
	if err := r.WriteJSON(&wire); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Evidence struct{ Rows []map[string]any }
	}
	if err := json.Unmarshal(wire.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if rows := decoded.Evidence.Rows; len(rows) != 1 || !reflect.DeepEqual(rows[0], expected) {
		t.Errorf("JSON rows: got %+v, want [%+v]", rows, expected)
	}

	wire.Reset()
	if err := WriteLookupText(&wire, r); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	for _, line := range strings.Split(wire.String(), "\n") {
		if !strings.HasPrefix(line, "row\t") {
			continue
		}
		row := map[string]any{}
		for _, field := range strings.Split(line, "\t")[1:] {
			key, value, _ := strings.Cut(field, "=")
			var decoded any
			if err := json.Unmarshal([]byte(value), &decoded); err != nil {
				t.Fatalf("invalid compact field %q: %v", field, err)
			}
			if _, exists := row[key]; exists {
				t.Fatalf("duplicate compact field %q", key)
			}
			row[key] = decoded
		}
		rows = append(rows, row)
	}
	if len(rows) != 1 || !reflect.DeepEqual(rows[0], expected) {
		t.Errorf("compact rows: got %+v, want [%+v]", rows, expected)
	}
}
