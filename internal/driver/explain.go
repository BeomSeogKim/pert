package driver

import (
	"regexp"
	"strings"

	"pert/internal/diag"
	"pert/internal/registry"
	"pert/internal/result"
)

// explainRecord is the V19 explain evidence. Trigger, Fails and Passes
// hold a text or a diag.Unavailable; Occurrence holds an occurrence or a
// diag.Unavailable.
type explainRecord struct {
	Code       string   `json:"code"`
	Status     string   `json:"status"`
	Successors []string `json:"successors"`
	Meaning    string   `json:"meaning"`
	Trigger    any      `json:"trigger"`
	Fails      any      `json:"fails"`
	Passes     any      `json:"passes"`
	Rules      []string `json:"rules"`
	Occurrence any      `json:"occurrence"`
}

// explainEvidence holds the V19 evidence of an explain result; Explain is
// an explainRecord or a diag.Unavailable.
type explainEvidence struct {
	Explain any             `json:"explain"`
	Failure *result.Failure `json:"failure,omitempty"`
}

var (
	codeSelector       = regexp.MustCompile(`^[A-Z]+\.[0-9]{4}$`)        // D1
	occurrenceSelector = regexp.MustCompile(`^occ:sha256:[0-9a-f]{64}$`) // V15, X28
)

// Explain runs pert explain: `explain CODE` reads the registry (D14, Q25),
// and `explain [--config C] OCCURRENCE` recomputes the check result of the
// package in dir that holds the occurrence (V15) and adds it.
func Explain(dir string, args []string) *result.Result {
	var selector string
	var checkArgs []string
	switch {
	case len(args) == 1:
		selector = args[0]
	case len(args) == 3 && args[0] == "--config" && (args[1] == "debug" || args[1] == "release"):
		selector, checkArgs = args[2], args[:2]
	}
	isCode, isOccurrence := codeSelector.MatchString(selector), occurrenceSelector.MatchString(selector)
	if !isCode && !isOccurrence || isCode && checkArgs != nil {
		r := result.New("explain", args, "invalid_invocation")
		r.Outcome = "invalid_invocation"
		r.Evidence = explainEvidence{Explain: unavailable("invalid_invocation")}
		r.End.Complete = false
		recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation",
			"Expected explain CODE, or explain [--config debug|release] OCCURRENCE."))
		return r
	}

	if isCode {
		r := result.New("explain", args, "not_requested")
		if record, ok := explainCode(selector); ok {
			r.Outcome = "explained"
			r.Evidence = explainEvidence{Explain: record}
			return r
		}
		return explainAbsent(r, "The registry has no code "+selector+".")
	}

	checked := Check(dir, checkArgs...)
	r := result.New("explain", args, "not_requested")
	r.PlanID, r.InputHash, r.Configuration = checked.PlanID, checked.InputHash, checked.Configuration
	r.Toolchain, r.RuleSet, r.Policy = checked.Toolchain, checked.RuleSet, checked.Policy
	r.Format, r.Targets, r.ElapsedMS = checked.Format, checked.Targets, checked.ElapsedMS
	switch checked.Outcome {
	case "internal_failure", "invalid_invocation", "missing_prerequisite":
		// V4: the result that would hold the occurrence does not exist.
		r.Outcome = checked.Outcome
		r.Diagnostics, r.End = checked.Diagnostics, checked.End
		r.End.Complete = false
		evidence := explainEvidence{Explain: unavailable(checked.Outcome)}
		if e, ok := checked.Evidence.(result.CheckEvidence); ok && e.Failure != nil {
			failure := *e.Failure
			failure.Replay = strings.Join(append([]string{"pert", "explain"}, args...), " ")
			evidence.Failure = &failure
		}
		r.Evidence = evidence
		return r
	}
	occurrence, found := findOccurrence(checked, selector)
	if !found {
		return explainAbsent(r, "The check result of this plan and configuration holds no occurrence "+selector+".")
	}
	record, ok := explainCode(occurrence.Code)
	if !ok {
		// Q27: keep an occurrence whose code the registry does not know.
		u := unavailable("not_observable")
		record = explainRecord{Code: occurrence.Code, Status: "active", Successors: []string{},
			Trigger: u, Fails: u, Passes: u, Rules: []string{}}
	}
	record.Occurrence = occurrence
	r.Outcome = "explained"
	r.Evidence = explainEvidence{Explain: record}
	return r
}

// explainCode returns the registry entry of a code (Q25). Registry 1.0
// holds one "Trigger or report meaning" text and no examples (Q24), so the
// trigger and both examples are unavailable rather than made up.
func explainCode(code string) (explainRecord, bool) {
	entry, ok := registry.Lookup(code)
	if !ok {
		return explainRecord{}, false
	}
	u := unavailable("not_observable")
	return explainRecord{
		Code: entry.Code, Status: "active", Successors: []string{}, Meaning: entry.Meaning,
		Trigger: u, Fails: u, Passes: u, Rules: append([]string{}, entry.Rules...),
		Occurrence: unavailable("not_requested"),
	}, true
}

func explainAbsent(r *result.Result, msg string) *result.Result {
	r.Outcome = "absent"
	r.Evidence = explainEvidence{Explain: unavailable("not_observable")}
	recordDiagnostics(r, nil, inputError("TOOL.0004", "not_observable", msg))
	return r
}

// findOccurrence searches the diagnostics of a result and those of its
// fixture items, which carry their own IDs (V15, V20).
func findOccurrence(r *result.Result, id string) (diag.Occurrence, bool) {
	for _, d := range r.Diagnostics {
		if d.ID == id {
			return d, true
		}
	}
	if e, ok := r.Evidence.(result.CheckEvidence); ok {
		items, _ := e.Items.([]result.CheckFixture)
		for _, item := range items {
			for _, d := range item.Diagnostics {
				if d.ID == id {
					return d, true
				}
			}
		}
	}
	return diag.Occurrence{}, false
}
