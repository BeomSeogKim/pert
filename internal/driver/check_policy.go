package driver

import (
	"cmp"
	"io/fs"
	"slices"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/lit"
	"pert/internal/policy"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/targetfile"
)

func (c *checkRun) checkProgram(prog *check.Program, targets []string, policies []*policy.File) []diag.Occurrence {
	done := c.measure("check")
	prog.Targets = make(map[string]targetfile.Descriptor)
	for _, id := range targets {
		if in, ok := c.targetInputs[id]; ok {
			prog.Targets[id] = in.Descriptor
		}
	}
	// G9, T29, I19: share parsed source and give each target its own
	// bindings, declaration types and body facts.
	c.programs = make(map[string]*check.Program, len(targets))
	c.programs[targets[0]] = prog
	for _, target := range targets[1:] {
		c.programs[target] = parsedProgram(prog)
	}
	findings := make(map[string][]diag.Occurrence, len(targets))
	for _, target := range targets {
		p := c.programs[target]
		ds := check.Collect(p)
		ds = append(ds, check.Resolve(p)...)
		// G9, G26, S31, K22: validate attributes in every included module.
		for _, pkg := range p.Packages {
			for _, m := range pkg.Modules {
				ds = append(ds, check.Attributes(m.File)...)
			}
		}
		ds = append(ds, check.DeclTypesTarget(p, target)...)
		ds = append(ds, check.Authority(p)...)
		findings[target] = append(ds, check.Bodies(p, p.TargetDescriptor(target).PointerBits)...)
	}
	unchecked := prog.SelectTargetPrograms(c.programs, targets)
	var ds []diag.Occurrence
	for _, target := range targets {
		p := c.programs[target]
		own := p.TargetFindings(findings[target], target)
		p.RecordCheckFailures(own) // D6, G11: record failed premises before consuming types.
		if in, ok := c.targetInputs[target]; ok {
			for _, deployment := range c.plan.Targets {
				if deployment.ID == target {
					own = append(own, check.Bindings(p, deployment, in.Signatures)...)
					break
				}
			}
		}
		own = append(own, check.OwnershipTarget(p, target)...)
		own = append(own, check.LoansTarget(p, target)...)
		own = check.Cascades(own)  // D6, Q2: report each problem once.
		p.RecordCheckFailures(own) // D6, D21, P24
		_, costs := check.NoallocTarget(p, target)
		ds = append(append(ds, own...), costs...)
	}
	ds = append(ds, unchecked...)
	done()

	ds = append(ds, c.evaluatePolicy(targets, policies, func(target string) *facts.Set {
		return check.Facts(c.programs[target], target)
	})...)
	return scopeDiagnostics(ds, targets)
}

func parsedProgram(prog *check.Program) *check.Program {
	p := &check.Program{Targets: prog.Targets}
	for _, pkg := range prog.Packages {
		copy := &check.Package{Name: pkg.Name, DirectImports: pkg.DirectImports}
		for _, mod := range pkg.Modules {
			copy.Modules = append(copy.Modules, &check.Module{Path: mod.Path, Package: copy, Src: mod.Src, File: mod.File})
		}
		p.Packages = append(p.Packages, copy)
	}
	return p
}

func (c *checkRun) programFor(target string) *check.Program {
	if prog := c.programs[target]; prog != nil {
		return prog
	}
	return c.program
}

// P9: the policy stage reads only fact rows, whichever stage produced them.
func (c *checkRun) evaluatePolicy(targets []string, policies []*policy.File, factsOf func(target string) *facts.Set) []diag.Occurrence {
	if len(policies) != 0 {
		return c.checkPolicy(targets, policies, factsOf)
	}
	if c.expected != "" && len(c.plan.Policy) == 0 {
		// V11: with --expect-policy and no policy file there is still a
		// record whose identity is compared; it has no rules.
		c.policy = policyResult(nil, nil, nil, len(targets) == len(c.plan.Targets))
	}
	return nil
}

func (c *checkRun) readPolicies() ([]*policy.File, []diag.Occurrence) {
	if len(c.plan.Policy) == 0 {
		return nil, nil
	}
	defer c.measure("policy")()
	var files []*policy.File
	var ds []diag.Occurrence
	for _, path := range c.plan.Policy {
		logical := c.plan.Package + "/" + path
		b, err := fs.ReadFile(c.fs, path)
		if err != nil {
			// P1, Q10: a missing listed policy is a check error.
			ds = append(ds, inputError(inputCode(err, "PLAN.0022"), "not_observable", "Cannot read policy file "+logical+".")...)
			continue
		}
		file, findings := policy.Parse(&source.File{Path: logical, Bytes: b})
		files = append(files, file)
		ds = append(ds, findings...)
	}
	if hasError(ds) {
		return nil, ds
	}
	ds = append(ds, policy.Check(c.plan.Package, files)...)
	if hasError(ds) {
		return nil, ds
	}
	return files, ds
}

func (c *checkRun) checkPolicy(targets []string, files []*policy.File, factsOf func(target string) *facts.Set) []diag.Occurrence {
	defer c.measure("policy")()

	// P9, P17: evaluate on facts from each verified target before resolving
	// exemptions and issuing the target-specific diagnostics together.
	evaluated := make([]policy.TargetResults, 0, len(targets))
	for _, target := range targets {
		set := factsOf(target)
		evaluated = append(evaluated, policy.TargetResults{
			Target: target, Set: set, Results: policy.Evaluate(c.plan.Package, files, set),
		})
	}
	findings, exempted := policy.Diagnose(c.plan.Package, files, evaluated)
	c.policy = policyResult(evaluated, findings, exempted, len(targets) == len(c.plan.Targets))
	return withoutFailedPremises(findings)
}

// D6, P8, P24: an edge set is incomplete only because a declaration or an
// import failed checking, so a RULE.0002 whose missing evidence is that
// edge set has only the failed premise as evidence. The check error is kept;
// the rule stays indeterminate in the policy result.
func withoutFailedPremises(ds []diag.Occurrence) []diag.Occurrence {
	return slices.DeleteFunc(ds, func(d diag.Occurrence) bool {
		return d.Code == "RULE.0002" && len(d.Fact) != 0 && d.Fact[0] == "incomplete"
	})
}

type ruleTarget struct{ rule, target string }

// V11, V12, V17 and P19: Diagnose decides which witnesses remain errors.
// Evaluation supplies membership counts, including uncertain subjects.
func policyResult(targets []policy.TargetResults, ds []diag.Occurrence, covered []policy.Exempted, allTargets bool) *result.Policy {
	r := &result.Policy{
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

// P19: record the baseline comparison and derive the verification report
// from it and from the aggregate rule result.
func compareBaseline(p *result.Policy, expected string) {
	if expected == "" {
		return
	}
	p.Expected, p.Baseline, p.Report = expected, "differs", "mismatch"
	if expected != p.Identity {
		return
	}
	p.Baseline = "equal"
	switch p.RuleResult {
	case "violated":
		p.Report = "policy_violation"
	case "indeterminate":
		p.Report = "indeterminate"
	default:
		p.Report = "clean_match"
	}
}

// P22, Q8, V14: a mismatch carries both digests as its fact and no rule ID.
// It is compared only when rule evaluation produced a policy record, so the
// diagnostic and the record's report always agree.
func (c *checkRun) baselineMismatch() []diag.Occurrence {
	if c.expected == "" || c.policy == nil || c.ruleSetID == "" || c.expected == c.ruleSetID {
		return nil
	}
	o := inputError("RULE.0003", "not_observable",
		"The effective policy identity "+c.ruleSetID+" differs from the expected "+c.expected+".")
	o[0].Fact = []string{"expected", c.expected, "identity", c.ruleSetID}
	return o
}
