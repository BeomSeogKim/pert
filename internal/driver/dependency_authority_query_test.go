package driver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
)

const authorityQueryTarget = "aarch64-apple-darwin"

const authorityRootSource = "import dep::lib;\n\n" + authorityPrivateField + "\n"
const authorityPrivateField = "fn private_field(value: read lib::Wrapped) { _ = value; }"
const authorityDirect = "fn direct(out: read Stdout, alloc: read Allocator) { _ = out; _ = alloc; }"
const authorityNested = "fn nested(grants: read Grants) { _ = grants; }"
const authorityBuffer = "fn buffer(bytes: read Buffer) { _ = bytes; }"
const authorityPartial = "fn partial(out: read Stdout, bytes: read Buffer) -> u8 { _ = out; _ = bytes; return false; }"
const authorityDependencySource = `struct Hidden { output: Stdout }
pub struct Wrapped { hidden: Hidden }
struct Grants {
    clock: Clock,
    output: Stdout,
    repeated: Stdout,
    alloc: Allocator,
    files: FilesRead
}

` + authorityDirect + "\n" + authorityNested + "\n" + authorityBuffer + "\n"

type authorityParam struct {
	typ    string
	grants []string
	io     bool
}

// A1, A5, F6, D29, P11, P14, P24, P28 and V24.
func TestDependencyParameterAuthorityQueries(t *testing.T) {
	const rootPath, depPath = "app/src/lib.pert", "dep/src/lib.pert"
	out := authorityParam{"Stdout", []string{"Stdout"}, true}
	alloc := authorityParam{"Allocator", []string{"Allocator"}, false}
	buffer := authorityParam{"Buffer", []string{}, false}
	nested := authorityParam{"Grants", []string{"Allocator", "Stdout", "FilesRead", "Clock"}, true}
	wrapped := authorityParam{"lib::Wrapped", []string{"Stdout"}, true}

	dir, scope := authorityQueryFixture(t, "app", "dep", map[string]string{
		rootPath: authorityRootSource, depPath: authorityDependencySource,
	}, nil)
	partialSource := authorityDependencySource + authorityPartial + "\n"
	typeError := diag.FromSource(authorityQuerySpan(t, depPath, partialSource, "false"))
	failedDir, failedScope := authorityQueryFixture(t, "app", "dep", map[string]string{
		rootPath: authorityRootSource, depPath: partialSource,
	}, &typeError)

	for _, tc := range []struct {
		name, dir, scope, owner, path, source, decl string
		params                                      []authorityParam
		issue                                       *diag.Span
		complete                                    bool
	}{
		{"direct", dir, scope, "dep::lib::direct", depPath, authorityDependencySource, authorityDirect, []authorityParam{out, alloc}, nil, true},
		{"nested_dedup_order", dir, scope, "dep::lib::nested", depPath, authorityDependencySource, authorityNested, []authorityParam{nested}, nil, true},
		{"private_dependency_field", dir, scope, "app::lib::private_field", rootPath, authorityRootSource, authorityPrivateField, []authorityParam{wrapped}, nil, true},
		{"buffer", dir, scope, "dep::lib::buffer", depPath, authorityDependencySource, authorityBuffer, []authorityParam{buffer}, nil, true},
		{"partial", failedDir, failedScope, "dep::lib::partial", depPath, partialSource, authorityPartial, []authorityParam{out, buffer}, &typeError, false},
		{"checked_sibling", failedDir, failedScope, "dep::lib::direct", depPath, partialSource, authorityDirect, []authorityParam{out, alloc}, &typeError, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := tc.owner
			span := diag.FromSource(authorityQuerySpan(t, tc.path, tc.source, tc.decl))
			module := owner[:strings.LastIndex(owner, "::")]
			decl := authorityQueryDecl(owner, module, "private")
			status := "verified"
			if !tc.complete {
				decl["incomplete"] = []string{"calls", "contract", "params", "sites"}
				status = "unknown"
			}
			params := make([]queryRow, 0, len(tc.params))
			for index, param := range tc.params {
				params = append(params, queryRow{ID: owner, Span: authorityQueryUnavailable, Data: map[string]any{
					"table": "Param", "owner": owner, "index": index,
					"type": "(NamedType Path=" + param.typ + ")", "authority": param.grants, "exposes_io": param.io,
				}})
			}
			factRows := append([]queryRow{{ID: owner, Span: span, Data: decl}}, params...)
			factRows = append(factRows, queryRow{ID: owner, Span: authorityQueryUnavailable, Data: map[string]any{
				"table": "Contract", "owner": owner, "declared": false, "status": status,
			}})
			t.Run("parameter-authority", func(t *testing.T) {
				assertAuthorityQuery(t, tc.dir, tc.scope, "parameter-authority", owner, tc.complete, tc.issue, params)
			})
			t.Run("facts", func(t *testing.T) {
				assertAuthorityQuery(t, tc.dir, tc.scope, "facts", owner, tc.complete, tc.issue, factRows)
			})
		})
	}
}

const authorityForeign = `@assume_noalloc("The observer returns without allocating.")
@unsafe_call("The host provides the observer.")
@authority(none)
@assume_abi("The host declares authority_observe as void(uint8_t).")
extern(C, "authority_observe") fn assumed_foreign(event: u8);`

const authorityTrustedHelper = `@trusted("The observer follows its declared contract.")
@noalloc
pub fn slot_for_key() { assumed_foreign(1u8); }`

const authorityQDecl = "@noalloc\npub fn lookup_byte() { log::lookup_byte(); }"

// WP2/T284's Q -> S -> L -> H path, with L's ordinary C32 binding.
// A11-A13, A17, A32-A34, P26, D24 and V24.
func TestDependencyTrustedSitesQueries(t *testing.T) {
	const q, h, f = "kvlog::query::api::lookup_byte", "slots::index::rows::slot_for_key", "slots::index::rows::assumed_foreign"
	const qPath, hPath = "kvlog/src/query/api.pert", "slots/src/index/rows.pert"
	qSource := "import kvlog::store::log;\n\n" + authorityQDecl + "\n"
	hSource := authorityForeign + "\n\n" + authorityTrustedHelper + "\n"
	dir, scope := authorityQueryFixture(t, "kvlog", "slots", map[string]string{
		qPath:                              qSource,
		"kvlog/src/control/lookalike.pert": "@trusted(\"Wrong owner.\")\nfn slot_for_key() {}\n@unsafe_call(\"Wrong foreign.\")\n@authority(none)\n@assume_abi(\"Other signature.\")\nextern(C, \"other_observer\") fn assumed_foreign(event: u8);\n",
		"kvlog/src/store/log.pert":         "import kvlog::index::rows;\n@noalloc\npub(package) fn lookup_byte() { rows::latest(); }\n",
		"kvlog/src/index/rows.pert":        "import slots::index::rows as slots_rows;\n@noalloc\npub(package) fn latest() {\n    let find: fn() = (slots_rows::slot_for_key);\n    find();\n}\n",
		hPath:                              hSource,
	}, nil)

	t.Run("reaches_dependency", func(t *testing.T) {
		call := diag.FromSource(authorityQuerySpan(t, qPath, qSource, "log::lookup_byte()"))
		assertAuthorityQuery(t, dir, scope, "facts", q, true, nil, []queryRow{
			{ID: q, Span: diag.FromSource(authorityQuerySpan(t, qPath, qSource, authorityQDecl)), Data: authorityQueryDecl(q, "kvlog::query::api", "pub")},
			{ID: q, Span: call, Data: map[string]any{
				"table": "Call", "owner": q, "to": "kvlog::store::log::lookup_byte", "site": call,
			}},
			{ID: q, Span: authorityQueryUnavailable, Data: map[string]any{
				"table": "Contract", "owner": q, "declared": true, "status": "trust_dependent",
			}},
		})
	})
	t.Run("caller_local_only", func(t *testing.T) {
		assertAuthorityQuery(t, dir, scope, "trusted-sites", q, true, nil, []queryRow{
			{ID: q, Span: authorityQueryUnavailable, Data: map[string]any{"unique_sites": 0, "unknown_foreign_bodies": 0}},
		})
	})
	t.Run("dependency_obligations", func(t *testing.T) {
		assertAuthorityQuery(t, dir, scope, "trusted-sites", h, true, nil, []queryRow{
			{ID: h + " trusted_fn", Span: diag.FromSource(authorityQuerySpan(t, hPath, hSource, authorityTrustedHelper)), Data: map[string]any{
				"owner": h, "kind": "trusted_fn", "assumptions": "[null,null,null]",
				"obligations": []map[string]any{{
					"attribute": "trusted", "provisions": []string{"A11"}, "text": "The observer follows its declared contract.",
				}},
			}},
			{ID: h + " foreign_call #0", Span: diag.FromSource(authorityQuerySpan(t, hPath, hSource, "assumed_foreign(1u8)")), Data: map[string]any{
				"owner": h, "kind": "foreign_call", "callee": f,
				"assumptions": `["slots::index::rows::assumed_foreign","The observer returns without allocating.","The host declares authority_observe as void(uint8_t)."]`,
				"obligations": []map[string]any{{
					"attribute": "unsafe_call", "provisions": []string{"A12", "A13"}, "text": "The host provides the observer.",
				}},
			}},
			{ID: h, Span: authorityQueryUnavailable, Data: map[string]any{"unique_sites": 2, "unknown_foreign_bodies": 1}},
		})
	})
}

var authorityQueryUnavailable = diag.Unavailable{Reason: "not_observable"}

func authorityQueryDecl(owner, module, visibility string) map[string]any {
	return map[string]any{
		"table": "Decl", "id": owner, "module": module, "kind": "fn",
		"visibility": visibility, "exported": false, "signature": authorityQueryUnavailable,
	}
}

func authorityQuerySpan(t *testing.T, path, text, site string) source.Span {
	t.Helper()
	start := strings.Index(text, site)
	if start < 0 || strings.Count(text, site) != 1 {
		t.Fatalf("%s must contain exactly one %q", path, site)
	}
	return source.Span{File: &source.File{Path: path}, Start: start, End: start + len(site)}
}

func authorityQueryFixture(t *testing.T, root, dep string, files map[string]string, issue *diag.Span) (string, string) {
	t.Helper()
	fixtureToolchain(t)
	parent := t.TempDir()
	rootDir := filepath.Join(parent, root)
	for _, pkg := range []string{root, dep} {
		var dependencies string
		if pkg == root {
			dependencies = fmt.Sprintf(`,"dependencies":{%q:{"path":%q}}`, dep, "../"+dep)
		}
		files[pkg+"/build.plan.json"] = fmt.Sprintf(
			`{"schema":"1.0","package":%q,"targets":[{"id":%q}],"toolchain":"test"%s}`,
			pkg, authorityQueryTarget, dependencies)
	}
	dependencyInputs := map[string]string{}
	for path, text := range files {
		abs := filepath.Join(parent, path)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, abs, text)
		data, err := os.ReadFile(abs)
		if err != nil || string(data) != text {
			t.Fatalf("fixture %s differs from its source (%v)", path, err)
		}
		digest := plan.FileDigest([]byte(text))
		t.Logf("input %s %s", path, digest)
		if strings.HasPrefix(path, dep+"/") {
			dependencyInputs[path] = digest
		}
	}
	created := Plan(rootDir, []string{"--write-lock"})
	if created.Outcome != "resolved" || result.ExitStatus(created.Outcome) != 0 || len(created.Diagnostics) != 0 {
		t.Fatalf("plan --write-lock: %s %+v", created.Outcome, created.Diagnostics)
	}
	lockPath := filepath.Join(rootDir, "build.lock.json")
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	lock, findings := plan.ParseLock(&source.File{Path: root + "/build.lock.json", Bytes: data})
	if len(findings) != 0 {
		t.Fatalf("parse generated lock: %+v", findings)
	}
	wantDigest := plan.TreeDigest(dependencyInputs)
	pin := lock.Dependencies[dep]
	if len(lock.Dependencies) != 1 || pin.Path != "../"+dep || pin.Digest != wantDigest {
		t.Fatalf("lock dependency: got %+v, want %s at ../%s", lock.Dependencies, wantDigest, dep)
	}
	t.Logf("lock %s, dependency %s %s", plan.FileDigest(data), dep, wantDigest)
	t.Cleanup(func() {
		after, err := os.ReadFile(lockPath)
		if err != nil || !bytes.Equal(after, data) {
			t.Errorf("check or query changed the lock (%v)", err)
		}
	})
	checked := Check(rootDir)
	outcome, exit := "satisfied", 0
	if issue != nil {
		outcome, exit = "violated", 1
	}
	if checked.Outcome != outcome || result.ExitStatus(checked.Outcome) != exit {
		t.Fatalf("check: got %s %+v, want %s (%d)", checked.Outcome, checked.Diagnostics, outcome, exit)
	}
	if issue == nil && len(checked.Diagnostics) != 0 {
		t.Fatalf("check diagnostics: %+v, want none", checked.Diagnostics)
	}
	if issue != nil && (len(checked.Diagnostics) != 1 || checked.Diagnostics[0].Code != "TYPE.0001" ||
		checked.Diagnostics[0].Sev != diag.Error || checked.Diagnostics[0].Target != authorityQueryTarget ||
		checked.Diagnostics[0].Span != *issue) {
		t.Fatalf("check diagnostics: %+v, want only TYPE.0001 at %v", checked.Diagnostics, issue)
	}
	planID, ok := created.PlanID.(string)
	if !ok || !strings.HasPrefix(planID, "sha256:") || checked.PlanID != planID || checked.InputHash != created.InputHash {
		t.Fatalf("lock/check plan identities: %v/%v and inputs %v/%v", created.PlanID, checked.PlanID, created.InputHash, checked.InputHash)
	}
	return rootDir, planID + " " + authorityQueryTarget + " debug"
}

func authorityDecode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return value
}

func authorityJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertAuthorityQuery(t *testing.T, dir, scope, kind, owner string, complete bool, issue *diag.Span, want []queryRow) {
	t.Helper()
	r := Query(dir, []string{kind, owner})
	if r.Outcome != "answered" || result.ExitStatus(r.Outcome) != 0 {
		t.Errorf("query outcome %s (%d), want answered (0); diagnostics: %+v", r.Outcome, result.ExitStatus(r.Outcome), r.Diagnostics)
	}
	wantEnd := result.End{Complete: complete}
	if issue != nil {
		wantEnd.Errors = 1
	}
	assertRows := func(t *testing.T, got []map[string]any) {
		t.Helper()
		if len(got) != len(want) {
			t.Errorf("row count %d, want %d; got %v", len(got), len(want), got)
		}
		for i := 0; i < min(len(got), len(want)); i++ {
			expected := want[i]
			expected.Kind, expected.Scope = kind, scope
			fields := authorityDecode[map[string]any](t, authorityJSON(t, expected))
			gotData, _ := got[i]["data"].(map[string]any)
			wantData := fields["data"].(map[string]any)
			for key, expectedValue := range wantData {
				if !reflect.DeepEqual(gotData[key], expectedValue) {
					t.Errorf("row %d (%v) data.%s = %s, want %s", i, expected.ID, key, authorityJSON(t, gotData[key]), authorityJSON(t, expectedValue))
				}
			}
			if len(gotData) != len(wantData) {
				t.Errorf("row %d data = %s, want %s", i, authorityJSON(t, gotData), authorityJSON(t, wantData))
			}
			for _, key := range []string{"kind", "id", "span", "scope"} {
				if !reflect.DeepEqual(got[i][key], fields[key]) {
					t.Errorf("row %d %s = %v, want %v", i, key, got[i][key], fields[key])
				}
			}
			if len(got[i]) != len(fields) {
				t.Errorf("row %d fields = %v, want %v", i, got[i], fields)
			}
		}
	}
	assertDiagnostics := func(t *testing.T, got []map[string]any, compact bool) {
		t.Helper()
		if len(got) != wantEnd.Errors {
			t.Errorf("diagnostics = %v, want %d errors", got, wantEnd.Errors)
			return
		}
		if issue == nil {
			return
		}
		want := map[string]any{"code": "TYPE.0001", "span": issue}
		if compact {
			want["targets"] = []string{authorityQueryTarget}
		} else {
			want["sev"], want["target"] = "error", authorityQueryTarget
		}
		for key, expected := range authorityDecode[map[string]any](t, authorityJSON(t, want)) {
			if !reflect.DeepEqual(got[0][key], expected) {
				t.Errorf("diagnostic %s = %v, want %v", key, got[0][key], expected)
			}
		}
		if compact {
			if sev, present := got[0]["sev"]; present {
				t.Errorf("compact error severity = %v, want omitted", sev)
			}
		}
	}
	t.Run("json", func(t *testing.T) {
		var buf bytes.Buffer
		if err := r.WriteJSON(&buf); err != nil {
			t.Fatal(err)
		}
		got := authorityDecode[struct {
			Command, Outcome string
			Selectors        []string
			End              result.End
			Diagnostics      []map[string]any
			Evidence         struct{ Rows []map[string]any }
		}](t, buf.Bytes())
		if got.Command != "query" || got.Outcome != "answered" || !reflect.DeepEqual(got.Selectors, []string{kind, owner}) || got.End != wantEnd {
			t.Errorf("JSON envelope: %s %s %v %+v, want query answered %v %+v", got.Command, got.Outcome, got.Selectors, got.End, []string{kind, owner}, wantEnd)
		}
		assertDiagnostics(t, got.Diagnostics, false)
		assertRows(t, got.Evidence.Rows)
	})
	t.Run("text", func(t *testing.T) {
		var buf bytes.Buffer
		if err := WriteLookupText(&buf, r); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(buf.String(), "\n")
		if lines[0] != "result 1.1 query answered" {
			t.Errorf("header = %q, want result 1.1 query answered", lines[0])
		}
		var rows, diagnostics []map[string]any
		var gotEnd map[string]any
		for _, line := range lines[1:] {
			tag, payload, _ := strings.Cut(line, "\t")
			switch tag {
			case "row", "diag", "end", "plan":
			default:
				continue
			}
			fields := map[string]any{}
			for _, field := range strings.Split(payload, "\t") {
				key, value, ok := strings.Cut(field, "=")
				if _, duplicate := fields[key]; !ok || duplicate {
					t.Fatalf("malformed compact %s record: %q", tag, line)
				}
				fields[key] = authorityDecode[any](t, []byte(value))
			}
			switch tag {
			case "row":
				rows = append(rows, fields)
			case "diag":
				diagnostics = append(diagnostics, fields)
			case "end":
				gotEnd = fields
			case "plan":
				if want := []any{kind, owner}; !reflect.DeepEqual(fields["selectors"], want) {
					t.Errorf("compact selectors = %v, want %v", fields["selectors"], want)
				}
			}
		}
		if want := authorityDecode[map[string]any](t, authorityJSON(t, wantEnd)); !reflect.DeepEqual(gotEnd, want) {
			t.Errorf("compact end = %v, want %v", gotEnd, want)
		}
		assertDiagnostics(t, diagnostics, true)
		assertRows(t, rows)
	})
}
