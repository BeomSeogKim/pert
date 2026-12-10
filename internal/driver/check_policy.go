package driver

import (
	"cmp"
	"io/fs"
	"slices"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/lit"
	"pert/internal/policy"
	"pert/internal/result"
	"pert/internal/source"
)

func (c *checkRun) checkProgram(prog *check.Program, targets []string) []diag.Occurrence {
	done := c.measure("check")
	ds := check.Collect(prog)
	ds = append(ds, check.Resolve(prog)...)
	for _, m := range prog.Packages[0].Modules {
		ds = append(ds, check.Attributes(m.File)...)
	}
	ds = append(ds, check.DeclTypes(prog)...)
	ds = append(ds, checkBodies(prog)...)
	// D6, C10: allocation checking needs resolved calls and declarations.
	// Do not turn a failed binding into an unknown-allocation error.
	canEvaluate := !hasError(ds)
	if canEvaluate {
		_, costs := check.Noalloc(prog)
		ds = append(ds, costs...)
	}
	done()

	// D6, P13, P24: failed declaration premises can invalidate the fact
	// set. Allocation outcomes, including failed contracts, are facts.
	ds = append(ds, c.checkPolicy(prog, targets, canEvaluate)...)
	ds = scopeDiagnostics(ds, targets)
	for _, d := range ds {
		if d.Sev == diag.Error {
			c.failed[d.Target] = true
		}
	}
	return ds
}

// checkBodies type-checks function bodies and const initializers. The
// v0 targets (G1) all have 64-bit isize and usize.
func checkBodies(prog *check.Program) []diag.Occurrence { return check.Bodies(prog, 64) }

func (c *checkRun) checkPolicy(prog *check.Program, targets []string, evaluate bool) []diag.Occurrence {
	if len(c.plan.Policy) == 0 {
		return nil
	}
	defer c.measure("policy")()
	var files []*policy.File
	var ds []diag.Occurrence
	for _, path := range c.plan.Policy {
		logical := c.plan.Package + "/" + path
		b, err := fs.ReadFile(c.fs, path)
		if err != nil {
			// P1, Q10: a missing listed policy is a check error.
			ds = append(ds, inputError("PLAN.0022", "not_observable", "Cannot read policy file "+logical+".")...)
			continue
		}
		file, findings := policy.Parse(&source.File{Path: logical, Bytes: b})
		files = append(files, file)
		ds = append(ds, findings...)
	}
	if hasError(ds) {
		return ds
	}
	ds = append(ds, policy.Check(c.plan.Package, files)...)
	if hasError(ds) || !evaluate {
		return ds
	}

	// P9, P17: evaluate on facts from each verified target before resolving
	// exemptions and issuing the target-specific diagnostics together.
	evaluated := make([]policy.TargetResults, 0, len(targets))
	for _, target := range targets {
		set := check.Facts(prog, target)
		evaluated = append(evaluated, policy.TargetResults{
			Target: target, Set: set, Results: policy.Evaluate(c.plan.Package, files, set),
		})
	}
	findings, exempted := policy.Diagnose(c.plan.Package, files, evaluated)
	c.policy = policyResult(evaluated, findings, exempted, len(targets) == len(c.plan.Targets))
	return append(ds, findings...)
}

type ruleTarget struct{ rule, target string }

// V11, V12, V17 and P19: Diagnose decides which witnesses remain errors.
// Evaluation supplies membership counts, including uncertain subjects.
func policyResult(targets []policy.TargetResults, ds []diag.Occurrence, covered []policy.Exempted, allTargets bool) *result.Policy {
	r := &result.Policy{
		Identity: unavailable("not_observable"), // P18 requires isolated fixture input identities.
		Expected: unavailable("not_requested"), Baseline: "absent",
		RuleResult: "satisfied", Report: "no_baseline",
		Rules: []result.Rule{}, Exempted: []result.Exempted{},
	}
	if !allTargets {
		r.RuleResult = "indeterminate"
	}
	rules := make(map[ruleTarget]*result.Rule)
	for _, target := range targets {
		for _, evaluated := range target.Results {
			row := &result.Rule{Rule: evaluated.ID, Target: target.Target, Outcome: "satisfied"}
			for _, subject := range evaluated.Subjects {
				if subject.Uncertain {
					row.Uncertain++
				} else {
					row.Subjects++
				}
			}
			rules[ruleTarget{row.Rule, row.Target}] = row
		}
	}
	for _, d := range ds {
		row := rules[ruleTarget{d.Rule, d.Target}]
		if row == nil || d.Sev != diag.Error {
			continue
		}
		switch d.Code {
		case "RULE.0002":
			if row.Outcome == "satisfied" {
				row.Outcome = "indeterminate"
			}
		default:
			row.Outcome = "violated"
			if d.Code == "RULE.0001" {
				row.Violations++
			}
		}
	}
	for _, row := range rules {
		if row.Outcome == "violated" || (row.Outcome == "indeterminate" && r.RuleResult == "satisfied") {
			r.RuleResult = row.Outcome
		}
	}
	exemptions := make(map[*policy.Exemption]bool)
	for _, e := range covered {
		exemptions[e.Exemption] = true
		rules[ruleTarget{e.Rule, e.Target}].Exempted++
		spans := make([]diag.Span, 0, len(e.Sites))
		for _, site := range e.Sites {
			spans = append(spans, diag.FromSource(site))
		}
		r.Exempted = append(r.Exempted, result.Exempted{
			Rule: e.Rule, Target: e.Target, Witness: e.Witness,
			Spans: spans, Because: lit.Text(e.Exemption.Because.Text),
		})
	}
	r.Exemptions = len(exemptions)
	for _, row := range rules {
		r.Rules = append(r.Rules, *row)
	}
	slices.SortFunc(r.Rules, func(a, b result.Rule) int {
		return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Target, b.Target))
	})
	slices.SortStableFunc(r.Exempted, func(a, b result.Exempted) int {
		return cmp.Or(cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Target, b.Target), cmp.Compare(a.Witness, b.Witness))
	})
	return r
}
