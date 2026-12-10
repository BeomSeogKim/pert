package result

import (
	"bytes"
	"strings"
	"testing"

	"pert/internal/diag"
)

func TestTargetAndFailureRecords(t *testing.T) {
	notRequested := diag.Unavailable{Reason: "not_requested"}
	notReached := diag.Unavailable{Reason: "stage_not_reached"}
	stages := Stages{
		Check: Stage{Outcome: "unavailable", Reason: "stage_not_reached", Artifact: notReached},
		Emit:  Stage{Outcome: "not_requested", Artifact: notRequested},
		Link:  Stage{Outcome: "not_requested", Artifact: notRequested},
		Exec:  Stage{Outcome: "not_requested", Artifact: notRequested},
	}
	r := New("check", nil, "stage_not_reached")
	r.Targets = []any{
		Target{Target: "x86_64-apple-darwin", Product: notRequested, Build: notReached, Runner: notRequested, Stages: stages},
		Target{Target: "aarch64-apple-darwin", Product: "two", Build: notReached, Runner: notRequested, Stages: stages},
		Target{Target: "aarch64-apple-darwin", Product: "one", Build: notReached, Runner: notRequested, Stages: stages},
	}
	r.Diagnostics = []diag.Occurrence{{
		ID: "occ:1", Code: "TOOL.0011", Sev: diag.Error, Target: "x86_64-apple-darwin",
		Span: diag.Unavailable{Reason: "internal_failure"}, Msg: "worker failed",
	}}
	r.Evidence = CheckEvidence{Items: []any{}, Failure: &Failure{
		Stage: "check", Fingerprint: "worker-failure", Target: "x86_64-apple-darwin",
		Flags: notRequested, Replay: "pert check",
	}}
	r.ElapsedMS["check"] = 1

	var compact bytes.Buffer
	if err := r.WriteText(&compact); err != nil {
		t.Fatal(err)
	}
	const detail = "\tbuild={\"unavailable\":\"stage_not_reached\"}\trunner={\"unavailable\":\"not_requested\"}" +
		"\tcheck=[\"unavailable\",\"stage_not_reached\"]\temit=[\"not_requested\",{\"unavailable\":\"not_requested\"}]" +
		"\tlink=[\"not_requested\",{\"unavailable\":\"not_requested\"}]\texec=[\"not_requested\",{\"unavailable\":\"not_requested\"}]\n"
	want := "target\ttarget=\"aarch64-apple-darwin\"\tproduct=\"one\"" + detail +
		"target\ttarget=\"aarch64-apple-darwin\"\tproduct=\"two\"" + detail +
		"target\ttarget=\"x86_64-apple-darwin\"\tproduct={\"unavailable\":\"not_requested\"}" + detail +
		"diag\tcode=\"TOOL.0011\"\ttargets=[\"x86_64-apple-darwin\"]\tspan={\"unavailable\":\"internal_failure\"}\tmsg=\"worker failed\"\tid=[\"occ:1\"]\n" +
		"failure\tstage=\"check\"\tfingerprint=\"worker-failure\"\ttarget=\"x86_64-apple-darwin\"\tflags={\"unavailable\":\"not_requested\"}\treplay=\"pert check\"\n" +
		"time\tstage=\"check\"\tms=1\n"
	if !strings.Contains(compact.String(), want) {
		t.Errorf("text got\n%s\nwant consecutive records\n%s", &compact, want)
	}

	var raw bytes.Buffer
	if err := r.WriteJSON(&raw); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"targets":[{"target":"x86_64-apple-darwin","product":{"unavailable":"not_requested"}`,
		`"stages":{"check":{"outcome":"unavailable","reason":"stage_not_reached","artifact":{"unavailable":"stage_not_reached"}},` +
			`"emit":{"outcome":"not_requested","artifact":{"unavailable":"not_requested"}}`,
		`"evidence":{"items":[],"failure":{"stage":"check","fingerprint":"worker-failure",` +
			`"target":"x86_64-apple-darwin","flags":{"unavailable":"not_requested"},"replay":"pert check"}}`,
	} {
		if !strings.Contains(raw.String(), want) {
			t.Errorf("JSON got %s, want to contain %s", &raw, want)
		}
	}
}

func TestCheckEvidenceWithoutFailure(t *testing.T) {
	r := New("check", nil, "not_requested")
	r.Outcome = "satisfied"
	r.Evidence = CheckEvidence{Items: []any{}}
	var raw bytes.Buffer
	if err := r.WriteJSON(&raw); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw.String(), `"evidence":{"items":[]}`) {
		t.Errorf("got %s, want evidence with only items", &raw)
	}
}
