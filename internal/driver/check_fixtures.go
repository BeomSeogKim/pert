package driver

import (
	"cmp"
	"slices"

	"pert/internal/diag"
	"pert/internal/result"
)

// P16, V19, V20: report pending rule-fixture evidence for the requested
// targets. The isolated fixture plans and their target subsets are unresolved.
func (c *checkRun) fixtureItems() []result.CheckFixture {
	items := []result.CheckFixture{}
	if c.plan == nil {
		return items
	}
	targets := c.targets()
	for _, mapping := range c.plan.Fixtures {
		for _, path := range []string{mapping.Pass, mapping.Fail} {
			id := c.plan.Package + "/" + path
			deadline := c.plan.Tests.DeadlineMS
			if ms, ok := c.plan.Tests.Deadlines[id]; ok {
				deadline = ms
			}
			for _, target := range targets {
				items = append(items, result.CheckFixture{
					ID: id, Kind: "rule_fixture", SelectedBy: "discovered", Target: target,
					Outcome: "unavailable", Reason: "stage_not_reached", DeadlineMS: deadline,
					Stdout: unavailable("not_requested"), Stderr: unavailable("not_requested"),
					Occurrences: []string{}, Diagnostics: []diag.Occurrence{},
				})
			}
		}
	}
	slices.SortFunc(items, func(a, b result.CheckFixture) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Target, b.Target))
	})
	return items
}
