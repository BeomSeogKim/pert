package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/golden"
	"pert/internal/plan"
	"pert/internal/result"
)

// milestoneDigest is the D18 source digest of a milestone source file.
func milestoneDigest(t *testing.T, pkg, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(milestoneDir, pkg, rel))
	if err != nil {
		t.Fatal(err)
	}
	return plan.FileDigest(b)
}

// D14, D18–D21, F5, V4, V19, V24–V25: every answered or explained form on
// the milestone package, through the renderer the command uses. The
// mutant carries a check error, so its facts show D21's uncertainty.
func TestQueryGoldens(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	abi := milestoneDigest(t, "mutant", "src/os/decoder_abi.pert")
	at := func(offset string) []string {
		return []string{"--path", "app/src/os/decoder_abi.pert", "--digest", abi, "--offset", offset}
	}
	// V15: take the occurrence IDs from the check result that holds them.
	var typeError, fixtureWitness string
	checked := Check(filepath.Join(milestoneDir, "mutant"))
	for _, d := range checked.Diagnostics {
		if d.Code == "TYPE.0001" {
			typeError = d.ID
		}
	}
	for _, item := range checked.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture) {
		if fixtureWitness == "" && len(item.Diagnostics) != 0 {
			fixtureWitness = item.Diagnostics[0].ID
		}
	}
	if typeError == "" || fixtureWitness == "" {
		t.Fatalf("mutant check lacks the expected occurrences: %v", checked.Diagnostics)
	}
	cases := []struct {
		name, pkg, command, outcome string
		args                        []string
		json                        bool
	}{
		{"facts-decl", "mutant", "query", "answered", []string{"facts", "app::codec::hot::decode"}, true},
		{"facts-module", "mutant", "query", "answered", []string{"facts", "app::os::bad"}, false},
		{"definition-id", "mutant", "query", "answered", []string{"definition", "app::os::example::header_size"}, false},
		{"definition-at", "mutant", "query", "answered", append([]string{"definition"}, at("520")...), false},
		{"symbol-at", "mutant", "query", "answered", append([]string{"symbol-at"}, at("520")...), false},
		{"callers", "mutant", "query", "answered", []string{"callers", "app::codec::hot::decode"}, false},
		{"callers-clean", "clean", "query", "answered", []string{"callers", "app::codec::hot::decode"}, false},
		{"callee-at", "mutant", "query", "answered", append([]string{"callee-at"}, at("516")...), false},
		{"parameter-authority", "mutant", "query", "answered", []string{"parameter-authority", "app::os::decoder_abi::decode_c"}, false},
		{"noalloc-witness", "mutant", "query", "answered", []string{"noalloc-witness", "app::os::decoder_abi::decode_c"}, false},
		{"trusted-sites", "clean", "query", "answered", []string{"trusted-sites", "app"}, true},
		{"absent", "mutant", "query", "absent", []string{"facts", "app::codec::hot::missing"}, false},
		{"unavailable", "mutant", "query", "unavailable", []string{"references", "app::codec::hot::decode"}, true},
		{"stale", "mutant", "query", "invalid_invocation", []string{"symbol-at", "--path", "app/src/os/decoder_abi.pert", "--digest", milestoneDigest(t, "clean", "src/codec/hot.pert"), "--offset", "520"}, false},
		{"explain-code", "mutant", "explain", "explained", []string{"TYPE.0001"}, true},
		{"explain-occurrence", "mutant", "explain", "explained", []string{typeError}, true},
		{"explain-fixture-occurrence", "mutant", "explain", "explained", []string{fixtureWitness}, false},
		{"explain-other-config", "mutant", "explain", "absent", []string{"--config", "release", typeError}, false},
		{"explain-absent-code", "mutant", "explain", "absent", []string{"TYPE.9999"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(milestoneDir, tc.pkg)
			var r *result.Result
			if tc.command == "query" {
				r = Query(dir, tc.args)
			} else {
				r = Explain(dir, tc.args)
			}
			if r.Outcome != tc.outcome {
				t.Fatalf("outcome %s, want %s; diagnostics %v", r.Outcome, tc.outcome, r.Diagnostics)
			}
			for stage := range r.ElapsedMS {
				r.ElapsedMS[stage] = 0 // V3: observed durations are not golden.
			}
			var text bytes.Buffer
			if err := WriteLookupText(&text, r); err != nil {
				t.Fatal(err)
			}
			golden.Check(t, filepath.Join("testdata", "query", tc.name+".txt"), text.Bytes())
			if tc.json {
				var b bytes.Buffer
				if err := r.WriteJSON(&b); err != nil {
					t.Fatal(err)
				}
				golden.Check(t, filepath.Join("testdata", "query", tc.name+".json"), b.Bytes())
			}
		})
	}
}

// D19, D21, V4: a kind whose evidence the toolchain does not produce is
// unavailable, with the reason in its row, and never an empty answer.
func TestQueryUnavailableKinds(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	dir := filepath.Join(milestoneDir, "clean")
	for _, args := range [][]string{
		{"references", "app::codec::hot::decode"},
		{"type-at", "--path", "app/src/codec/hot.pert", "--digest", milestoneDigest(t, "clean", "src/codec/hot.pert"), "--offset", "0"},
		{"view-loans", "app::codec::hot::decode"},
		{"releases", "app::codec::hot::decode"},
		{"test-ids"},
		{"std", "load_be"},
		{"ir", "app::codec::hot::decode"},
		{"asm", "app::codec::hot::decode"},
	} {
		r := Query(dir, args)
		e := r.Evidence.(queryEvidence)
		if r.Outcome != "unavailable" || r.End.Complete || len(e.Rows) != 1 || e.Rows[0].ID != unavailable("not_observable") {
			t.Errorf("query %v: outcome %s, end %+v, rows %+v", args, r.Outcome, r.End, e.Rows)
		}
	}
}

// D18, V4, TOOL.0001: a kind outside D19 and a selector of the wrong form
// are invalid invocations.
func TestQueryInvalidInvocations(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	dir := filepath.Join(milestoneDir, "clean")
	for _, args := range [][]string{
		{}, {"diagnostics"}, {"facts"}, {"facts", "a", "b"}, {"test-ids", "app"},
		{"facts", "--path", "app/src/codec/hot.pert"}, {"facts", "--config", "fast", "app"},
		{"facts", "--target", "x86_64-unknown-linux-gnu", "app::codec::hot"},
		{"symbol-at", "app::codec::hot::decode"},
		{"references", "--path", "app/src/codec/hot.pert", "--digest", "sha256:00", "--offset", "0"},
	} {
		r := Query(dir, args)
		if r.Outcome != "invalid_invocation" || result.ExitStatus(r.Outcome) != 2 {
			t.Errorf("query %v: outcome %s", args, r.Outcome)
		}
	}
	for _, args := range [][]string{{}, {"TYPE.1"}, {"--config", "release", "TYPE.0001"}, {"occ:x"}} {
		if r := Explain(dir, args); r.Outcome != "invalid_invocation" {
			t.Errorf("explain %v: outcome %s", args, r.Outcome)
		}
	}
}

// V4, V19, D22: the first three rows of V4 come from the check of the plan;
// a target that check did not reach leaves the query unavailable.
func TestQueryPlanOutcomes(t *testing.T) {
	fixtureToolchain(t)
	for _, tc := range []struct{ dir, query, explain string }{
		{"deps", "internal_failure", "internal_failure"},
		{"badplan", "invalid_invocation", "invalid_invocation"},
		{"nolock", "missing_prerequisite", "missing_prerequisite"},
		{"syntax", "unavailable", "absent"},
	} {
		dir := filepath.Join("testdata", tc.dir)
		q := Query(dir, []string{"facts", "app"})
		if q.Outcome != tc.query || q.End.Complete {
			t.Errorf("%s: query outcome %s, end %+v", tc.dir, q.Outcome, q.End)
		}
		e := Explain(dir, []string{"occ:sha256:" + strings.Repeat("0", 64)})
		if e.Outcome != tc.explain {
			t.Errorf("%s: explain outcome %s", tc.dir, e.Outcome)
		}
		if tc.query == "internal_failure" {
			qf, ef := q.Evidence.(queryEvidence).Failure, e.Evidence.(explainEvidence).Failure
			if qf == nil || ef == nil || qf.Replay != "pert query facts app" || ef.Replay != "pert explain occ:sha256:"+strings.Repeat("0", 64) {
				t.Errorf("%s: failure evidence %+v, %+v", tc.dir, qf, ef)
			}
		}
		if tc.query == "unavailable" {
			rows := q.Evidence.(queryEvidence).Rows
			if len(rows) != 1 || rows[0].ID != unavailable("stage_not_reached") {
				t.Errorf("%s: rows %+v", tc.dir, rows)
			}
		}
	}
}
