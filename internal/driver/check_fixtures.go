package driver

import (
	"cmp"
	"path/filepath"
	"slices"

	"pert/internal/diag"
	"pert/internal/policy"
	"pert/internal/result"
)

// V19, V20: item order is independent of the order in which fixtures ran.
func (c *checkRun) fixtureItems() []result.CheckFixture {
	items := c.items
	if items == nil {
		items = []result.CheckFixture{}
		seen := make(map[string]bool)
		for _, fixture := range c.fixtures {
			if !seen[fixture.path] {
				items = append(items, c.pendingFixtureItems(fixture)...)
				seen[fixture.path] = true
			}
		}
	}
	slices.SortFunc(items, func(a, b result.CheckFixture) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Target, b.Target))
	})
	return items
}

func (c *checkRun) pendingFixtureItems(f ruleFixture) []result.CheckFixture {
	targets := c.targets()
	if f.plan != nil {
		targets = (&checkRun{plan: f.plan}).targets()
	}
	id := c.plan.Package + "/" + f.path
	deadline := c.plan.Tests.DeadlineMS
	if ms, ok := c.plan.Tests.Deadlines[id]; ok {
		deadline = ms
	}
	items := make([]result.CheckFixture, 0, len(targets))
	for _, target := range targets {
		reason := "stage_not_reached"
		if c.missingPins[target] {
			reason = "missing_prerequisite"
		}
		items = append(items, result.CheckFixture{
			ID: id, Kind: "rule_fixture", SelectedBy: "discovered", Target: target,
			Outcome: "unavailable", Reason: reason, DeadlineMS: deadline,
			Stdout: unavailable("not_requested"), Stderr: unavailable("not_requested"),
			Occurrences: []string{}, Diagnostics: []diag.Occurrence{},
		})
	}
	return items
}

// P16, J22–J25: run the pass then fail fixture of each mapping in plan
// order. The child checks its own modules against already verified owner pins.
func (c *checkRun) runFixtures(verified []string, files []*policy.File) (bool, []diag.Occurrence) {
	if len(c.fixtures) == 0 {
		return true, nil
	}
	defer c.measure("fixtures")()
	complete := true
	var ds []diag.Occurrence
	for _, fixture := range c.fixtures {
		items := c.pendingFixtureItems(fixture)
		findings, ran := c.runFixture(fixture, items, verified, rulePolicy(files, fixture.rule))
		c.items = append(c.items, items...)
		ds = append(ds, findings...)
		complete = complete && ran
	}
	return complete, ds
}

// J23: keep selectors available to the evaluator, which visits only those
// referenced by the rule under test. Exemptions belong to the owner check.
func rulePolicy(files []*policy.File, rule string) []*policy.File {
	out := make([]*policy.File, 0, len(files))
	for _, file := range files {
		filtered := *file
		filtered.Items = nil
		for _, item := range file.Items {
			switch item := item.(type) {
			case *policy.Selector:
				filtered.Items = append(filtered.Items, item)
			case *policy.Rule:
				if item.ID.Name == rule {
					filtered.Items = append(filtered.Items, item)
				}
			}
		}
		out = append(out, &filtered)
	}
	return out
}

func (c *checkRun) runFixture(f ruleFixture, items []result.CheckFixture, verified []string, files []*policy.File) ([]diag.Occurrence, bool) {
	id := c.plan.Package + "/" + f.path
	child := checkRun{
		dir: filepath.Join(c.dir, filepath.FromSlash(f.path)), fs: c.fs, plan: f.plan,
		elapsed: make(map[string]float64), factSource: c.factSource,
		targetInputs: c.targetInputs, missingPins: make(map[string]bool),
	}
	targets := slices.DeleteFunc(child.targets(), func(target string) bool { return !slices.Contains(verified, target) })
	if len(targets) == 0 {
		return nil, false
	}
	loaded, findings, _ := child.sourceStages(targets, files)
	// J39 applies to every entered target when source acquisition fails.
	sourceUnavailable := child.missingSource && slices.ContainsFunc(findings, func(d diag.Occurrence) bool {
		return d.Code == "PLAN.0022"
	})
	actual := scopeDiagnostics(findings, targets)
	var expected []fixtureMarker
	var harness []diag.Occurrence
	if f.witness != "" && loaded {
		expected, harness = fixtureMarkers(child.moduleSources(), child.targets(), c.plan.Package, f.rule, f.witness)
	}
	var parent []diag.Occurrence
	for i := range items {
		item := &items[i]
		if !slices.Contains(targets, item.Target) {
			continue
		}
		item.Entered = true
		item.Outcome, item.Reason = "pass", ""
		diagnostics := slices.DeleteFunc(slices.Clone(actual), func(d diag.Occurrence) bool { return d.Target != item.Target })
		errors := slices.DeleteFunc(slices.Clone(diagnostics), func(d diag.Occurrence) bool { return d.Sev != diag.Error })
		switch {
		case child.missingPins[item.Target]:
			// V4, G13: the fixture needs a pinned input or signature set that
			// the owner's pins do not supply, so this target's check stage
			// lacks a prerequisite; the fixture contract was not decided.
			item.Outcome, item.Reason = "unavailable", "missing_prerequisite"
			c.missingPins[item.Target] = true
		case sourceUnavailable:
			item.Outcome, item.Reason = "unavailable", "missing_prerequisite"
			c.missingFixtureSource = true
		case child.missingSource:
			item.Outcome = "fail"
		case f.witness == "" && (len(errors) != 0 || !certainRule(child.policy, item.Target)):
			item.Outcome = "fail"
			diagnostics = append(diagnostics, fixtureFailure("FIXTURE.0005", "The passing fixture did not establish rule satisfaction on a certain subject."))
		case f.witness != "" && !loaded:
			item.Outcome = "fail"
		case f.witness != "" && len(harness) != 0:
			item.Outcome = "fail"
			diagnostics = append(diagnostics, harness...)
		case f.witness != "" && !matchFixtureErrors(expected, errors, item.Target):
			item.Outcome = "fail"
			diagnostics = append(diagnostics, fixtureFailure("FIXTURE.0004", "The failing fixture did not produce exactly the expected errors."))
		}
		// V15 IDs are assigned when the parent envelope is available.
		item.Diagnostics = append(item.Diagnostics, scopeDiagnostics(diagnostics, []string{item.Target})...)
		if item.Outcome == "fail" {
			parent = append(parent, diag.Occurrence{
				Code: "RULE.0006", Sev: diag.Error, Target: item.Target, Span: unavailable("not_observable"),
				Rule: c.plan.Package + "::" + f.rule, Fact: []string{"item", id, item.Target},
				Msg: "Rule fixture " + id + " failed its contract.",
			})
		}
	}
	return parent, len(targets) == len(items) && !child.missingSource && len(child.missingPins) == 0
}

func certainRule(p *result.Policy, target string) bool {
	return p != nil && slices.ContainsFunc(p.Rules, func(rule result.Rule) bool {
		return rule.Target == target && rule.Outcome == "satisfied" && rule.Subjects > 0
	})
}

func fixtureFailure(code, msg string) diag.Occurrence {
	return diag.Occurrence{Code: code, Sev: diag.Error, Span: unavailable("not_observable"), Msg: msg}
}
