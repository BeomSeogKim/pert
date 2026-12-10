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

// Stage records one target stage and its artifact (V13).
type Stage struct {
	Outcome  string `json:"outcome"`
	Reason   string `json:"reason,omitempty"`
	Artifact any    `json:"artifact"`
}

// Stages records the four stages of a target (V13).
type Stages struct {
	Check Stage `json:"check"`
	Emit  Stage `json:"emit"`
	Link  Stage `json:"link"`
	Exec  Stage `json:"exec"`
}

// Target holds the result for one target and product (G14, V13).
type Target struct {
	Target  string `json:"target"`
	Product any    `json:"product"`
	Build   any    `json:"build"`
	Runner  any    `json:"runner"`
	Stages  Stages `json:"stages"`
}

// Failure records internal failure evidence (D22, V19).
type Failure struct {
	Stage       string `json:"stage"`
	Fingerprint string `json:"fingerprint"`
	Target      any    `json:"target"`
	Flags       any    `json:"flags"`
	Replay      any    `json:"replay"`
}

// CheckEvidence holds the evidence of a check result (V19).
type CheckEvidence struct {
	Items   any      `json:"items"`
	Failure *Failure `json:"failure,omitempty"`
}

// PlanEvidence holds the evidence of a plan result: the plan view (V19,
// V23), and the failure of an internal failure.
type PlanEvidence struct {
	Plan    any      `json:"plan"`
	Failure *Failure `json:"failure,omitempty"`
}

// BuildEvidence holds the evidence of a build result: the products whose
// link succeeded (V31), or an internal failure (V19).
type BuildEvidence struct {
	Products []Product `json:"products,omitempty"`
	Failure  *Failure  `json:"failure,omitempty"`
}

// Product is the record of one static library (A25, V31).
type Product struct {
	Target          string   `json:"target"`
	Product         string   `json:"product"`
	Path            string   `json:"path"`
	Digest          string   `json:"digest"`
	ABI             string   `json:"abi"`
	ExternalSymbols []string `json:"external_symbols"`
	NativeLibraries []string `json:"native_libraries"`
	CompilerHelpers []string `json:"compiler_helpers"`
}

// CheckFixture records the evidence available for a rule fixture (V19, V20).
type CheckFixture struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	SelectedBy  string            `json:"selected_by"`
	Target      string            `json:"target"`
	Outcome     string            `json:"outcome"`
	Reason      string            `json:"reason,omitempty"`
	Entered     bool              `json:"entered"`
	DeadlineMS  int               `json:"deadline_ms"`
	Stdout      diag.Unavailable  `json:"stdout"`
	Stderr      diag.Unavailable  `json:"stderr"`
	Occurrences []string          `json:"occurrences"`
	Diagnostics []diag.Occurrence `json:"diagnostics"`
}

// Policy is the V11–V12 policy evidence.
type Policy struct {
	Identity   string     `json:"identity"`
	Expected   any        `json:"expected"`
	Baseline   string     `json:"baseline"`
	RuleResult string     `json:"rule_result"`
	Report     string     `json:"report"`
	Exemptions int        `json:"exemptions"`
	Rules      []Rule     `json:"rules"`
	Exempted   []Exempted `json:"exempted"`
}

type Rule struct {
	Rule       string `json:"rule"`
	Target     string `json:"target"`
	Outcome    string `json:"outcome"`
	Subjects   int    `json:"subjects"`
	Uncertain  int    `json:"uncertain"`
	Violations int    `json:"violations"`
	Exempted   int    `json:"exempted"`
}

type Exempted struct {
	Rule    string      `json:"rule"`
	Target  string      `json:"target"`
	Witness string      `json:"witness"`
	Spans   []diag.Span `json:"spans"`
	Because string      `json:"because"`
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
		Schema: "1.1", Command: command, Selectors: selectors,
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
	case "invalid_invocation", "missing_prerequisite", "unsupported",
		"launch_failed", "incomplete", "unavailable":
		return 2
	}
	return 3
}
