package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

const (
	kvlogRows  = "src/index/rows.pert"
	kvlogStore = "src/store/log.pert"
	kvlogAPI   = "src/query/api.pert"

	kvlogIndex   = "kvlog::index::rows"
	kvlogHelper  = kvlogIndex + "::slot_for_key"
	kvlogLatest  = kvlogIndex + "::latest"
	kvlogLookup  = "kvlog::store::log::lookup_byte"
	kvlogQuery   = "kvlog::query::api::lookup_byte"
	kvlogExtra   = "kvlog::query::api::extra"
	kvlogRequest = "alloc_bytes(a, 1usize, 0u8)"
)

// C7, C9, C10, C32, C46, P13, P16, P30, P31, V4, V34: each mutation
// starts from the standalone example and gets its own lock.
func TestKvlogContracts(t *testing.T) {
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	verified := func(subject string) string {
		return kvlogRuleError("kvlog::verified", subject, "decl "+subject)
	}
	trust := func(kind string) string {
		return kvlogRuleError("kvlog::trust", kvlogIndex, "trust "+kvlogHelper+" "+kind)
	}
	cases := []struct {
		name        string
		edit        func(*testing.T, string)
		outcome     string
		exit        int
		queryStatus string
		subjects    int
		errors      []string
	}{
		{name: "clean", outcome: "satisfied", exit: 0, queryStatus: "verified", subjects: 1},
		{name: "allocating_helper", edit: kvlogAllocate, outcome: "violated", exit: 1, subjects: 1,
			errors: []string{verified(kvlogQuery)}},
		{name: "unannotated_query", edit: func(t *testing.T, dir string) {
			kvlogEdit(t, dir, kvlogAPI, "@noalloc\npub fn lookup_byte(", "pub fn lookup_byte(", 1)
		}, outcome: "violated", exit: 1, subjects: 1, errors: []string{verified(kvlogQuery)}},
		{name: "trusted_helper", edit: kvlogTrust, outcome: "violated", exit: 1,
			queryStatus: "trust_dependent", subjects: 1,
			errors: []string{verified(kvlogQuery), trust("trusted_fn"), trust("foreign_call")}},
		{name: "extra_public_query", edit: func(t *testing.T, dir string) {
			kvlogEdit(t, dir, kvlogAPI, "\n@test\n", "\npub fn extra() {}\n\n@test\n", 1)
		}, outcome: "violated", exit: 1, subjects: 2, errors: []string{verified(kvlogExtra)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Join(examplesDir, "kvlog"))); err != nil {
				t.Fatal(err)
			}
			if tc.edit != nil {
				tc.edit(t, dir)
			}
			if p := Plan(dir, []string{"--write-lock"}); p.Outcome != "resolved" {
				t.Fatalf("plan --write-lock: got %s, want resolved; diagnostics: %+v", p.Outcome, p.Diagnostics)
			}

			r := Check(dir)
			if exit := result.ExitStatus(r.Outcome); r.Outcome != tc.outcome || exit != tc.exit {
				t.Errorf("check: got %s (%d), want %s (%d)", r.Outcome, exit, tc.outcome, tc.exit)
			}
			checkKvlogSubjects(t, r, tc.subjects)
			want := kvlogRuleErrors(t, dir, tc.errors)
			if tc.name == "allocating_helper" {
				want = append(want, kvlogAllocationErrors(t, dir)...)
			}
			checkKvlogErrors(t, r, want)
			if tc.queryStatus != "" {
				kvlogWitness(t, dir, kvlogQuery, tc.queryStatus)
			}
		})
	}
}

func kvlogEdit(t *testing.T, dir, path, old, replacement string, count int) {
	t.Helper()
	source := kvlogRead(t, dir, path)
	if got := strings.Count(source, old); got != count {
		t.Fatalf("%s: found %d matches for %q, want %d", path, got, old, count)
	}
	writeFile(t, filepath.Join(dir, path), strings.ReplaceAll(source, old, replacement))
}

func kvlogRead(t *testing.T, dir, path string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

func kvlogAllocate(t *testing.T, dir string) {
	const params = "(table: read [usize; KEY_COUNT], key: usize)"
	for _, name := range []string{"slot_for_key", "latest"} {
		kvlogEdit(t, dir, kvlogRows, "fn "+name+params,
			"fn "+name+"(table: read [usize; KEY_COUNT], a: read Allocator, key: usize)", 1)
	}
	kvlogEdit(t, dir, kvlogRows, "\n    if key >= KEY_COUNT {", `
    match `+kvlogRequest+` {
        Ok(bytes) => { drop(move(bytes)); },
        Err(_) => {}
    }
    if key >= KEY_COUNT {`, 1)
	kvlogEdit(t, dir, kvlogRows, "fn(read [usize; KEY_COUNT], usize)",
		"fn(read [usize; KEY_COUNT], read Allocator, usize)", 1)
	kvlogEdit(t, dir, kvlogRows, "(find)(table, key)", "(find)(table, a, key)", 1)

	kvlogEdit(t, dir, kvlogStore, "fn lookup_byte(log: read Log, key:",
		"fn lookup_byte(log: read Log, a: read Allocator, key:", 1)
	kvlogEdit(t, dir, kvlogStore, "rows::latest(log.index, key)", "rows::latest(log.index, a, key)", 1)
	kvlogEdit(t, dir, kvlogStore, "lookup_byte(log, ", "lookup_byte(log, a, ", 8)

	kvlogEdit(t, dir, kvlogAPI, "fn lookup_byte(store: read log::Log, key:",
		"fn lookup_byte(store: read log::Log, a: read Allocator, key:", 1)
	kvlogEdit(t, dir, kvlogAPI, "lookup_byte(store, ", "lookup_byte(store, a, ", 4)
}

func kvlogTrust(t *testing.T, dir string) {
	const helper = "fn slot_for_key(table: read [usize; KEY_COUNT], key: usize) -> usize {"
	kvlogEdit(t, dir, kvlogRows, helper, `@assume_noalloc("The observer returns without allocating.")
@unsafe_call("The fixture assumes the observer symbol is provided by the host.")
@authority(none)
@assume_abi("The host declares kvlog_contract_observe as void(uint8_t).")
extern(C, "kvlog_contract_observe") fn observe_lookup(event: u8);

@trusted("The host supplies the observer under its declared contract.")
`+helper+`
    observe_lookup(1u8);`, 1)
}

func checkKvlogSubjects(t *testing.T, r *result.Result, verified int) {
	t.Helper()
	p, ok := r.Policy.(result.Policy)
	if !ok {
		t.Errorf("check policy: got %+v, want a policy result", r.Policy)
		return
	}
	for id, want := range map[string]int{"kvlog::verified": verified, "kvlog::trust": 3} {
		var got []int
		for _, rule := range p.Rules {
			if rule.Rule == id && rule.Target == darwinARM64 {
				got = append(got, rule.Subjects)
			}
		}
		if !slices.Equal(got, []int{want}) {
			t.Errorf("%s subjects on %s: got counts %v, want [%d]", id, darwinARM64, got, want)
		}
	}
}

func kvlogRuleError(rule, subject, witness string) string {
	return fmt.Sprintf("RULE.0001 %s %s %s witness=%q", darwinARM64, rule, subject, witness)
}

func kvlogCostError(code, target, function string, decl any, terminal diag.Related) string {
	return fmt.Sprintf("%s %s %s at %+v terminal=%+v", code, target, function, decl, terminal)
}

func kvlogRuleErrors(t *testing.T, dir string, errors []string) []string {
	t.Helper()
	var want []string
	for _, errorText := range errors {
		path, start, end := kvlogAPI, "@noalloc\npub fn lookup_byte(", "\n}"
		switch {
		case strings.Contains(errorText, "decl "+kvlogExtra):
			start, end = "pub fn extra() {}", ""
		case strings.Contains(errorText, "decl "+kvlogQuery):
			source := kvlogRead(t, dir, path)
			if !strings.Contains(source, start) {
				start = "pub fn lookup_byte("
			}
		case strings.Contains(errorText, "trusted_fn"):
			path, start = kvlogRows, "@trusted(\"The host supplies the observer under its declared contract.\")\nfn slot_for_key("
		case strings.Contains(errorText, "foreign_call"):
			path, start, end = kvlogRows, "observe_lookup(1u8)", ""
		default:
			t.Fatalf("no primary span for %s", errorText)
		}
		source := kvlogRead(t, dir, path)
		span := kvlogSpan(t, path, source, start)
		if end != "" {
			offset := strings.Index(source[span.End:], end)
			if offset < 0 {
				t.Fatalf("%s: no declaration end for %s", path, start)
			}
			span.End += offset + len(end)
		}
		want = append(want, fmt.Sprintf("%s at %+v", errorText, span))
	}
	return want
}

func checkKvlogErrors(t *testing.T, r *result.Result, want []string) {
	t.Helper()
	var got []string
	for _, d := range r.Diagnostics {
		if d.Sev == diag.Report {
			continue
		}
		switch d.Code {
		case "COST.0001", "COST.0002":
			message, _ := strings.CutPrefix(d.Msg, "@noalloc function ")
			function, _, _ := strings.Cut(message, " ")
			var terminal diag.Related
			if len(d.Related) > 0 {
				terminal = d.Related[len(d.Related)-1]
			}
			got = append(got, kvlogCostError(d.Code, d.Target, function, d.Span, terminal))
		default:
			got = append(got, fmt.Sprintf("%s %s %s %s witness=%q at %+v", d.Code, d.Target, d.Rule, d.Subject, d.Witness, d.Span))
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) || r.End.Errors != len(want) || r.End.Omitted != 0 {
		t.Errorf("check error multiset (errors=%d, omitted=%d, want errors=%d and omitted=0):\ngot  %q\nwant %q\ndiagnostics: %+v",
			r.End.Errors, r.End.Omitted, len(want), got, want, r.Diagnostics)
	}
}

func kvlogAllocationErrors(t *testing.T, dir string) []string {
	t.Helper()
	var errors []string
	for _, cost := range []struct {
		code, id, path, decl, status, kind, terminal, owner, callee string
	}{
		{"COST.0001", kvlogLatest, kvlogRows, "pub fn latest(", "may_allocate",
			"allocation", kvlogRequest, kvlogHelper, ""},
		{"COST.0002", kvlogLookup, kvlogStore, "pub(package) fn lookup_byte(", "unknown",
			"unavailable", "rows::latest(log.index, a, key)", kvlogLookup, kvlogLatest},
		{"COST.0002", kvlogQuery, kvlogAPI, "pub fn lookup_byte(", "unknown",
			"unavailable", "log::lookup_byte(store, a, key, offset)", kvlogQuery, kvlogLookup},
	} {
		source := kvlogRead(t, dir, cost.path)
		decl := kvlogSpan(t, cost.path, source, "@noalloc\n"+cost.decl)
		bodyEnd := strings.Index(source[decl.End:], "\n}")
		if bodyEnd < 0 {
			t.Fatalf("%s: no declaration end for %s", cost.path, cost.id)
		}
		decl.End += bodyEnd + len("\n}")
		terminal := kvlogSpan(t, cost.path, source, cost.terminal)
		errors = append(errors, kvlogCostError(cost.code, darwinARM64, cost.id, decl,
			diag.Related{Role: cost.kind, Span: terminal}))

		witness := kvlogWitness(t, dir, cost.id, cost.status)
		step := map[string]any{"kind": cost.kind, "span": terminal, "owner": cost.owner}
		if cost.callee != "" {
			step["callee"] = cost.callee
		}
		want := []map[string]any{step}
		if cost.id == kvlogLatest {
			call := kvlogSpan(t, kvlogRows, source, "(find)(table, a, key)")
			want = append([]map[string]any{{"kind": "call", "span": call, "owner": kvlogLatest, "callee": kvlogHelper}}, want...)
		}
		if !reflect.DeepEqual(witness, want) {
			t.Errorf("%s witness: got %+v, want %+v", cost.id, witness, want)
		}
	}
	return errors
}

func kvlogSpan(t *testing.T, path, source, snippet string) diag.Span {
	t.Helper()
	if count := strings.Count(source, snippet); count != 1 {
		t.Fatalf("%s: found %d spans for %q, want 1", path, count, snippet)
	}
	start := strings.Index(source, snippet)
	return diag.Span{Path: "kvlog/" + path, Start: start, End: start + len(snippet)}
}

func kvlogWitness(t *testing.T, dir, id, status string) []map[string]any {
	t.Helper()
	q := Query(dir, []string{"noalloc-witness", id})
	got, ok := q.Evidence.(queryEvidence)
	if q.Outcome != "answered" || !ok || len(got.Rows) != 1 {
		t.Errorf("%s noalloc-witness: got %s %+v, want one answered row; diagnostics: %+v",
			id, q.Outcome, q.Evidence, q.Diagnostics)
		return nil
	}
	row := got.Rows[0]
	if row.ID != id || row.Data["declared"] != true || row.Data["status"] != status {
		t.Errorf("%s noalloc-witness: got ID %v data %+v, want declared=true status=%s",
			id, row.ID, row.Data, status)
	}
	witness, ok := row.Data["witness"].([]map[string]any)
	if !ok {
		t.Errorf("%s noalloc-witness: got witness %+v, want an ordered array of steps", id, row.Data["witness"])
	}
	return witness
}
