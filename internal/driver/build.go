package driver

import (
	"cmp"
	"fmt"
	"slices"

	"pert/internal/check"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
)

// Build checks the package and builds its requested products (V4, G14).
func Build(dir string, args []string) *result.Result {
	config := "debug"
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--config" || (args[1] != "debug" && args[1] != "release") {
			r := result.New("build", args, "invalid_invocation")
			r.Outcome = "invalid_invocation"
			recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation", "Expected --config debug or --config release."))
			return r
		}
		config = args[1]
	}

	c := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool),
	}
	outcome, findings := c.run()

	// J6, S32, V4: an invalid entry takes precedence over check errors.
	if c.program != nil {
		for _, product := range c.plan.Products {
			entry := moduleByPath(c.program, product.Entry)
			switch {
			case entry == nil:
				outcome = "invalid_invocation"
				findings = append(findings, inputError("PLAN.0014", "plan_error",
					fmt.Sprintf("Product %q names absent entry module %q.", product.Name, product.Entry))...)
			case product.Kind == "executable" && c.format != "unavailable" &&
				!slices.ContainsFunc(entry.File.Decls, func(decl syntax.Decl) bool {
					fn, ok := decl.(*syntax.FnDecl)
					return ok && fn.Name.Name == "main"
				}):
				outcome = "invalid_invocation"
				findings = append(findings, inputError("PLAN.0014", "plan_error",
					fmt.Sprintf("Executable product %q has no main function in %q.", product.Name, product.Entry))...)
			}
		}
	}
	reason := "not_observable"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("build", args, reason)
	r.Configuration = config
	r.Outcome = outcome
	c.populateResult(r)
	var evidence result.BuildEvidence
	if outcome == "internal_failure" {
		evidence.Failure = &result.Failure{
			Stage: "dependencies", Fingerprint: "dependencies-unsupported",
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: replayInvocation("build", args),
		}
	}
	if outcome == "satisfied" {
		r.Outcome = "built"
	}

	if c.plan != nil {
		targets, products := slices.Clone(c.plan.Targets), slices.Clone(c.plan.Products)
		slices.SortFunc(targets, func(a, b plan.Target) int { return cmp.Compare(a.ID, b.ID) })
		slices.SortFunc(products, func(a, b plan.Product) int { return cmp.Compare(a.Name, b.Name) })
		for _, target := range targets {
			for _, product := range products {
				t := c.buildTarget(target.ID, product.Name, reason)
				if outcome == "satisfied" && !buildable(target.ID) {
					// G3, V13: a check target is checked and not built.
					notRequested := result.Stage{Outcome: "not_requested", Artifact: unavailable("not_requested")}
					t.Build = unavailable("not_requested")
					t.Stages.Emit, t.Stages.Link, t.Stages.Exec = notRequested, notRequested, notRequested
				} else if outcome == "satisfied" {
					record, d := c.buildProduct(c.program, target, product, config, &t.Stages)
					if record != nil {
						evidence.Products = append(evidence.Products, *record)
					}
					if d != nil {
						findings = append(findings, *d)
						if d.Code == "TARGET.0004" {
							r.Outcome = "missing_prerequisite"
						} else if r.Outcome == "built" {
							r.Outcome = "build_failed"
						}
					}
				}
				r.Targets = append(r.Targets, t)
			}
		}
	}
	r.Evidence = evidence
	recordDiagnostics(r, c.targets(), findings)
	return r
}

// G14, V13: later stages are gated by check and by each preceding stage.
func (c *checkRun) buildTarget(target, product, reason string) result.Target {
	if c.missingPins[target] || c.missingSource {
		reason = "missing_prerequisite"
	}
	t := targetResult(target, c.failed[target], c.checked[target], reason)
	t.Product = product
	t.Build = unavailable("stage_not_reached")
	if t.Stages.Check.Outcome == "ok" {
		t.Build = unavailable("not_observable")
	}
	later := result.Stage{Outcome: "unavailable", Reason: "stage_not_reached", Artifact: unavailable("stage_not_reached")}
	t.Stages.Emit, t.Stages.Link, t.Stages.Exec = later, later, later
	return t
}

func moduleByPath(prog *check.Program, path string) *check.Module {
	for _, m := range prog.Packages[0].Modules {
		if m.Path == path {
			return m
		}
	}
	return nil
}
