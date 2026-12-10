// Package driver assembles the stages of a Pert command.
package driver

import (
	"io/fs"
	"os"
	"slices"
	"time"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/load"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/syntax"
)

// Check runs pert check on the package whose build.plan.json is in dir and
// returns its result. This slice ends after parsing the package's modules.
func Check(dir string) *result.Result {
	c := checkRun{fs: os.DirFS(dir), elapsed: make(map[string]float64)}
	outcome, findings := c.run()

	// V1, V6–V8, V13, X23: pin verification, input identity and the
	// semantic check are outside this slice. A parse alone is not a check.
	reason := "stage_not_reached"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("check", nil, reason)
	r.Outcome = outcome
	r.ElapsedMS = c.elapsed
	r.End.Complete = false // D8: semantic and policy coverage is incomplete.
	r.Configuration = unavailable("not_observable")
	evidence := result.CheckEvidence{Items: []any{}}
	if outcome == "internal_failure" {
		// D22, V19: dependencies are one stable pre-target failure class.
		evidence.Failure = &result.Failure{
			Stage: "dependencies", Fingerprint: "dependencies-unsupported",
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: "pert check",
		}
	}
	r.Evidence = evidence

	var targets []string
	if c.plan != nil {
		for _, t := range c.plan.Targets {
			if !slices.Contains(targets, t.ID) {
				targets = append(targets, t.ID)
			}
		}
	}
	for _, target := range targets {
		r.Targets = append(r.Targets, targetResult(target, outcome, reason))
	}
	recordDiagnostics(r, targets, findings)
	return r
}

type checkRun struct {
	fs      fs.FS
	plan    *plan.Plan
	elapsed map[string]float64
}

func unavailable(reason string) diag.Unavailable {
	return diag.Unavailable{Reason: reason}
}

// V3: time.Since observes elapsed time on the monotonic clock.
func (c *checkRun) measure(stage string) func() {
	start := time.Now()
	return func() { c.elapsed[stage] += float64(time.Since(start)) / float64(time.Millisecond) }
}

// V4, J15–J17, G7, S19: each input stage gates the next. Pin verification
// and dependency resolution are deferred in this slice.
func (c *checkRun) run() (string, []diag.Occurrence) {
	if ds := c.readPlan(); len(ds) != 0 {
		return "invalid_invocation", ds
	}
	if len(c.plan.Dependencies) != 0 {
		return "internal_failure", inputError("TOOL.0011", "internal_failure", "Package dependencies are not supported yet.")
	}
	if outcome, ds := c.checkLock(); len(ds) != 0 {
		return outcome, ds
	}
	done := c.measure("load")
	modules, ds := load.Modules(c.fs, c.plan.Package, c.plan.SourceRoot)
	done()
	if slices.ContainsFunc(ds, func(d diag.Occurrence) bool { return d.Code == "PLAN.0022" }) {
		return "missing_prerequisite", ds
	}
	if len(ds) != 0 {
		return "violated", ds
	}
	for _, m := range modules {
		done := c.measure("lex")
		tokens, lexical := lex.Lex(m.File)
		done()
		done = c.measure("parse")
		_, syntactic := syntax.Parse(m.File, tokens)
		done()
		ds = append(ds, lexical...)
		ds = append(ds, syntactic...)
	}
	if slices.ContainsFunc(ds, func(d diag.Occurrence) bool { return d.Sev == diag.Error }) {
		return "violated", ds
	}
	return "satisfied", ds
}

func (c *checkRun) readPlan() []diag.Occurrence {
	defer c.measure("plan")()
	const name = "build.plan.json"
	data, err := fs.ReadFile(c.fs, name)
	if err != nil {
		return inputError("PLAN.0022", "invalid_invocation", "Cannot read build.plan.json.")
	}
	f := &source.File{Path: name, Bytes: data}
	p, ds := plan.Parse(f)
	c.plan = p
	if p != nil && p.Package != "" {
		f.Path = p.Package + "/" + name
	}
	for i := range ds {
		// G25, D3, D13: the plan reader discovers its own path prefix.
		if p == nil || p.Package == "" {
			ds[i].Span = unavailable("plan_error")
			ds[i].At = ""
			continue
		}
		s := ds[i].Span.(diag.Span)
		span := source.Span{File: f, Start: s.Start, End: s.End}
		ds[i].Span, ds[i].At = diag.FromSource(span), span.At()
	}
	return ds
}

func (c *checkRun) checkLock() (string, []diag.Occurrence) {
	defer c.measure("lock")()
	const name = "build.lock.json"
	data, err := fs.ReadFile(c.fs, name)
	if err != nil {
		return "missing_prerequisite", inputError("PLAN.0020", "missing_prerequisite", "Cannot read build.lock.json.")
	}
	l, ds := plan.ParseLock(&source.File{Path: c.plan.Package + "/" + name, Bytes: data})
	if len(ds) == 0 {
		// The plan stores J3 relative paths. J16 requires G25 logical paths.
		bindings := make([]string, len(c.plan.Bindings))
		for i, path := range c.plan.Bindings {
			bindings[i] = c.plan.Package + "/" + path
		}
		ds = plan.CheckLock(c.plan, l, nil, bindings)
	}
	if len(ds) == 0 {
		return "", nil
	}
	return "invalid_invocation", ds
}

func inputError(code, reason, msg string) []diag.Occurrence {
	return []diag.Occurrence{{Code: code, Sev: diag.Error, Span: unavailable(reason), Msg: msg}}
}

// G14, V13: a front-end error can fail check. A clean parse leaves the
// check stage unavailable, and every stage depending on it was unreached.
func targetResult(target, outcome, reason string) result.Target {
	check := result.Stage{Outcome: "unavailable", Reason: reason, Artifact: unavailable(reason)}
	if outcome == "violated" {
		check = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
	}
	later := result.Stage{Outcome: "unavailable", Reason: "stage_not_reached", Artifact: unavailable("stage_not_reached")}
	notRequested := unavailable("not_requested")
	return result.Target{
		Target: target, Product: notRequested, Build: notRequested, Runner: notRequested,
		Stages: result.Stages{Check: check, Emit: later, Link: later, Exec: later},
	}
}
