package driver

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/lex"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
)

// testItem is one V20 item of a test result. Trap is present only with
// the evidence of E13 and X7.
type testItem struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	SelectedBy  string            `json:"selected_by"`
	Target      string            `json:"target"`
	Outcome     string            `json:"outcome"`
	Reason      string            `json:"reason,omitempty"`
	Entered     bool              `json:"entered"`
	Trap        *testTrap         `json:"trap,omitempty"`
	DeadlineMS  int               `json:"deadline_ms"`
	Stdout      any               `json:"stdout"`
	Stderr      any               `json:"stderr"`
	Occurrences []string          `json:"occurrences"`
	Diagnostics []diag.Occurrence `json:"diagnostics"`
}

type testTrap struct {
	Kind        string   `json:"kind"`
	Span        any      `json:"span"`
	Termination string   `json:"termination"`
	Operands    []string `json:"operands,omitempty"` // X6: left then right, only for assert_eq.
}

type testStream struct {
	Digest string `json:"digest"`
	Bytes  int    `json:"bytes"`
}

type testEvidence struct {
	Items   []testItem      `json:"items"`
	Failure *result.Failure `json:"failure,omitempty"`
}

// testCase is one discovered X1 test or compile fixture (X9).
type testCase struct {
	id       string
	kind     string // "test" or "compile_fixture"
	fn       *syntax.FnDecl
	module   *check.Module
	trap     string // the expected kind of @test(trap = kind), or ""
	selector string
}

// X2, S2: a test ID names the package, a module and a function.
// J21, G25: a fixture ID is a package-qualified logical path.
func validTestSelector(id string) bool {
	if pkg, path, ok := strings.Cut(id, "/"); ok {
		return lex.IsIdent(pkg) && plan.ValidPath(path)
	}
	parts := strings.Split(id, "::")
	return len(parts) >= 3 && !slices.ContainsFunc(parts, func(part string) bool {
		return !lex.IsIdent(part)
	})
}

// Test checks the package, builds a test executable per target and
// runs the selected tests (X9-X11, V4, V19-V21).
func Test(dir string, args []string) *result.Result {
	config := "debug"
	var selectors []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--config" && i+1 < len(args) && (args[i+1] == "debug" || args[i+1] == "release"):
			config = args[i+1]
			i++
		case validTestSelector(a):
			selectors = append(selectors, a)
		default:
			r := result.New("test", args, "invalid_invocation")
			r.Outcome = "invalid_invocation"
			r.Evidence = testEvidence{Items: []testItem{}}
			r.End.Complete = false
			recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation",
				fmt.Sprintf("Expected test or fixture IDs and --config debug or --config release, found %q.", a)))
			return r
		}
	}

	c := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool),
	}
	outcome, findings := c.run()
	var cases []testCase
	if c.program != nil && outcome != "invalid_invocation" {
		var selection []diag.Occurrence
		cases, selection = selectTests(c.plan, c.program, selectors)
		for _, d := range selection {
			// J11, V4: a bad deadline invalidates the plan before checking
			// or running the selected items, if discovery was possible.
			if d.Code == "PLAN.0016" && c.format != "unavailable" {
				outcome = "invalid_invocation"
				cases = nil
				findings = append(findings, d)
			}
		}
		if outcome == "satisfied" {
			findings = append(findings, selection...)
		}
	}
	reason := "not_observable"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("test", args, reason)
	r.Configuration = config
	r.Outcome = outcome
	c.populateResult(r)
	if outcome == "invalid_invocation" {
		r.End.Complete = false
	}
	evidence := testEvidence{Items: []testItem{}}
	if outcome == "internal_failure" {
		evidence.Failure = &result.Failure{
			Stage: "dependencies", Fingerprint: "dependencies-unsupported",
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: replayInvocation("test", args),
		}
	}
	itemDiagnostics := map[string][]diag.Occurrence{}
	runnable := outcome == "satisfied"
	if runnable {
		r.Outcome = "passed"
	}
	for _, target := range sortedTargets(c.plan) {
		t := c.buildTarget(target.ID, "", reason)
		t.Product = unavailable("not_requested")
		var items []testItem
		if runnable {
			run := testRun{checkRun: &c, target: target, config: config, cases: cases, stages: &t.Stages}
			items, t.Runner = run.execute()
			if run.buildFinding != nil {
				findings = append(findings, *run.buildFinding)
				if run.buildFinding.Code == "TARGET.0004" {
					r.Outcome = worseOutcome(r.Outcome, "missing_prerequisite")
				} else {
					r.Outcome = worseOutcome(r.Outcome, "build_failed")
				}
			}
			for key, ds := range run.diagnostics {
				itemDiagnostics[key] = ds
			}
		} else {
			items = pendingTestItems(c.plan, cases, target.ID, "stage_not_reached")
		}
		evidence.Items = append(evidence.Items, items...)
		r.Targets = append(r.Targets, t)
	}
	slices.SortFunc(evidence.Items, func(a, b testItem) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Target, b.Target))
	})

	// V4: the first applicable row of the test outcomes after check.
	if runnable {
		failed := slices.ContainsFunc(findings, func(d diag.Occurrence) bool {
			return d.Code == "TEST.0002" || d.Code == "TEST.0003"
		})
		incomplete := false
		for _, item := range evidence.Items {
			switch item.Outcome {
			case "fail", "timeout":
				failed = true
			case "skipped", "unavailable":
				incomplete = true
			}
		}
		if failed {
			r.Outcome = worseOutcome(r.Outcome, "failed")
		} else if incomplete {
			r.Outcome = worseOutcome(r.Outcome, "incomplete")
		}
	}

	// V15, V30: an item's occurrences carry its fact and its ID in their
	// identity; D7 orders them with the other findings.
	ranked := rankOccurrences(r, "", scopeDiagnostics(findings, c.targets()))
	for i := range evidence.Items {
		item := &evidence.Items[i]
		for _, o := range rankOccurrences(r, item.ID, itemDiagnostics[item.ID+"\n"+item.Target]) {
			item.Occurrences = append(item.Occurrences, o.ID)
			ranked = append(ranked, o)
		}
	}
	slices.SortStableFunc(ranked, compareOccurrences)
	for _, o := range ranked {
		r.Diagnostics = append(r.Diagnostics, o.Occurrence)
		switch o.Sev {
		case diag.Error:
			r.End.Errors++
		case diag.Report:
			r.End.Reports++
		}
	}
	r.Evidence = evidence
	return r
}

// V4: the rows below check in table order; a later row never replaces an
// earlier one.
func worseOutcome(current, next string) string {
	order := []string{"missing_prerequisite", "build_failed", "failed", "incomplete", "passed"}
	if slices.Index(order, next) < slices.Index(order, current) {
		return next
	}
	return current
}

func sortedTargets(p *plan.Plan) []plan.Target {
	if p == nil {
		return nil
	}
	var targets []plan.Target
	for _, t := range p.Targets {
		if !slices.ContainsFunc(targets, func(u plan.Target) bool { return u.ID == t.ID }) {
			targets = append(targets, t)
		}
	}
	slices.SortFunc(targets, func(a, b plan.Target) int { return cmp.Compare(a.ID, b.ID) })
	return targets
}

// X9, X29: both commands discover the same set of selectable IDs.
func discoverTests(p *plan.Plan, prog *check.Program) []testCase {
	var discovered []testCase
	for _, m := range prog.Packages[0].Modules {
		for _, decl := range m.File.Decls {
			fn, ok := decl.(*syntax.FnDecl)
			if !ok {
				continue
			}
			for _, a := range fn.Attrs {
				if a.Name.Name != "test" {
					continue
				}
				tc := testCase{id: m.Path + "::" + fn.Name.Name, kind: "test", fn: fn, module: m}
				// K23: the checker accepts only `trap = kind` as an argument.
				if a.HasArgs && len(a.Args) == 1 {
					if kind, ok := a.Args[0].Value.(*syntax.PathExpr); ok && len(kind.Path.Segs) == 1 {
						tc.trap = kind.Path.Segs[0].Name
					}
				}
				discovered = append(discovered, tc)
				break
			}
		}
	}
	for _, f := range p.CompileFixtures {
		discovered = append(discovered, testCase{id: p.Package + "/" + f.Path, kind: "compile_fixture"})
	}
	slices.SortFunc(discovered, func(a, b testCase) int { return cmp.Compare(a.id, b.id) })
	return discovered
}

func selectTests(p *plan.Plan, prog *check.Program, selectors []string) ([]testCase, []diag.Occurrence) {
	discovered := discoverTests(p, prog)
	var ds []diag.Occurrence
	// J11: deadline overrides also apply to tests that were not selected.
	for _, id := range slices.Sorted(maps.Keys(p.Tests.Deadlines)) {
		if !slices.ContainsFunc(discovered, func(tc testCase) bool { return tc.id == id }) {
			ds = append(ds, inputError("PLAN.0016", "plan_error",
				fmt.Sprintf("Deadline override %q names no test or compile fixture ID.", id))...)
		}
	}
	if len(selectors) == 0 {
		if len(discovered) == 0 {
			return nil, append(ds, inputError("TEST.0003", "not_observable", "Test discovery found no test and no compile fixture.")...)
		}
		for i := range discovered {
			discovered[i].selector = "discovered"
		}
		return discovered, ds
	}
	var selected []testCase
	for _, s := range selectors {
		at := slices.IndexFunc(discovered, func(tc testCase) bool { return tc.id == s })
		switch {
		case at < 0:
			ds = append(ds, inputError("TEST.0002", "not_observable",
				fmt.Sprintf("Selector %q matches no test or compile fixture ID.", s))...)
		case discovered[at].selector == "":
			discovered[at].selector = s
			selected = append(selected, discovered[at])
		}
	}
	slices.SortFunc(selected, func(a, b testCase) int { return cmp.Compare(a.id, b.id) })
	return selected, ds
}

// J11: the deadline of an item.
func testDeadline(p *plan.Plan, id string) int {
	if ms, ok := p.Tests.Deadlines[id]; ok {
		return ms
	}
	return p.Tests.DeadlineMS
}

func pendingTestItems(p *plan.Plan, cases []testCase, target, reason string) []testItem {
	items := make([]testItem, 0, len(cases))
	for _, tc := range cases {
		items = append(items, newTestItem(p, tc, target, "unavailable", reason))
	}
	return items
}

func newTestItem(p *plan.Plan, tc testCase, target, outcome, reason string) testItem {
	return testItem{
		ID: tc.id, Kind: tc.kind, SelectedBy: tc.selector, Target: target,
		Outcome: outcome, Reason: reason, DeadlineMS: testDeadline(p, tc.id),
		Stdout: unavailable("not_requested"), Stderr: unavailable("not_requested"),
		Occurrences: []string{}, Diagnostics: []diag.Occurrence{},
	}
}

// itemFinding is an occurrence that states the result of one item (V30).
func itemFinding(code string, tc testCase, target, msg string) diag.Occurrence {
	d := diag.Occurrence{Code: code, Sev: diag.Error, Span: unavailable("not_observable"), Msg: msg}
	if tc.fn != nil {
		d = diag.At(code, diag.Error, tc.fn.Name.Sp, msg)
	}
	d.Target = target
	d.Fact = []string{"item", tc.id, target}
	return d
}

// WriteTestText adds the V25 item and failure records to the shared
// envelope, which writes only check evidence.
func WriteTestText(w io.Writer, r *result.Result) error {
	var envelope strings.Builder
	if err := r.WriteText(&envelope); err != nil {
		return err
	}
	text := envelope.String()
	at := strings.Index(text, "\ntime\t")
	if at < 0 {
		at = strings.Index(text, "\nend\t")
	}
	at++
	var out strings.Builder
	out.WriteString(text[:at])
	evidence := r.Evidence.(testEvidence)
	for _, item := range evidence.Items {
		var trap any
		if item.Trap != nil {
			trap = *item.Trap
		}
		rec, err := result.Record("item", []result.Field{
			{Key: "id", Val: item.ID}, {Key: "kind", Val: item.Kind},
			{Key: "selected_by", Val: item.SelectedBy}, {Key: "target", Val: item.Target},
			{Key: "outcome", Val: item.Outcome}, {Key: "reason", Val: item.Reason},
			{Key: "entered", Val: item.Entered}, {Key: "trap", Val: trap},
			{Key: "deadline_ms", Val: item.DeadlineMS},
			{Key: "stdout", Val: item.Stdout}, {Key: "stderr", Val: item.Stderr},
			{Key: "occurrences", Val: item.Occurrences}, {Key: "diagnostics", Val: item.Diagnostics},
		})
		if err != nil {
			return err
		}
		out.WriteString(rec)
	}
	if f := evidence.Failure; f != nil {
		rec, err := result.Record("failure", []result.Field{
			{Key: "stage", Val: f.Stage}, {Key: "fingerprint", Val: f.Fingerprint},
			{Key: "target", Val: f.Target}, {Key: "flags", Val: f.Flags}, {Key: "replay", Val: f.Replay},
		})
		if err != nil {
			return err
		}
		out.WriteString(rec)
	}
	out.WriteString(text[at:])
	_, err := io.WriteString(w, out.String())
	return err
}
