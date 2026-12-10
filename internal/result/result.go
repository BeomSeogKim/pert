// Package result holds the result envelope of every command (chapter 16,
// V1 and V4).
package result

import (
	"encoding/json"
	"io"

	"pert/internal/diag"
)

// End is the "end" object of the envelope.
type End struct {
	Complete bool   `json:"complete"`
	Errors   int    `json:"errors"`
	Reports  int    `json:"reports"`
	Omitted  int    `json:"omitted"`
	More     string `json:"more,omitempty"` // only if Omitted > 0
}

// Result is the envelope. Field order is the key order of V1. A field typed
// any holds either its value or a diag.Unavailable; no field is ever nil
// when written (V1).
type Result struct {
	Schema        string             `json:"schema"`
	Command       any                `json:"command"`
	Selectors     []string           `json:"selectors"`
	Outcome       string             `json:"outcome"`
	PlanID        any                `json:"plan_id"`
	InputHash     any                `json:"input_hash"`
	Configuration any                `json:"configuration"`
	Toolchain     any                `json:"toolchain"`
	RuleSet       any                `json:"rule_set"`
	Policy        any                `json:"policy"`
	Format        string             `json:"format"`
	Targets       []any              `json:"targets"`
	Diagnostics   []diag.Occurrence  `json:"diagnostics"`
	Evidence      any                `json:"evidence"`
	End           End                `json:"end"`
	ElapsedMS     map[string]float64 `json:"elapsed_ms"`
}

// New returns a result for a command with every unresolved field marked
// unavailable for the given reason.
func New(command string, selectors []string, reason string) *Result {
	u := diag.Unavailable{Reason: reason}
	if selectors == nil {
		selectors = []string{}
	}
	return &Result{
		Schema: "1.0", Command: command, Selectors: selectors,
		Outcome: "internal_failure", // until a command sets it: never success
		PlanID:  u, InputHash: u, Configuration: u, Toolchain: u, RuleSet: u,
		Policy: u, Format: "unavailable", Targets: []any{},
		Diagnostics: []diag.Occurrence{}, Evidence: map[string]any{},
		End: End{Complete: true}, ElapsedMS: map[string]float64{},
	}
}

// WriteJSON writes the result and one LF (V1).
func (r *Result) WriteJSON(w io.Writer) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ExitStatus is the exit status of an outcome (V4, X14). An outcome not in
// the table is an internal failure.
func ExitStatus(outcome string) int {
	switch outcome {
	case "resolved", "satisfied", "built", "exited_zero", "passed",
		"measured", "inconclusive", "compared", "canonical", "answered",
		"explained", "shown":
		return 0
	case "violated", "build_failed", "exited_nonzero", "trapped", "abnormal",
		"timeout", "failed", "checksum_mismatch", "syntax_error",
		"not_canonical", "absent":
		return 1
	case "invalid_invocation", "missing_prerequisite", "launch_failed",
		"incomplete", "unavailable":
		return 2
	}
	return 3
}
