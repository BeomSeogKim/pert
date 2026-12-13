package driver

import (
	"io/fs"
	"path/filepath"
	"strings"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/toolchain"
)

// J15–J18, J38, J41, J45–J46, V4: only an operational lock can
// supply inventory and pin evidence. Keep independent graph findings.
func (c *checkRun) acquireLock(mode plan.GraphMode) (*plan.Lock, string, []diag.Occurrence) {
	missing := "PLAN.0020"
	if mode == plan.GraphOrdinary {
		missing = "PLAN.0022"
	}
	lock, digest, outcome, findings := c.readLock(nil, missing)
	if lock == nil && len(c.plan.Dependencies) == 0 {
		return nil, outcome, findings
	}
	graph := plan.ResolveGraphEvidence(c.plan, c.dir, mode)
	findings = append(findings, graph.Diagnostics...)
	outcome = inputOutcome(outcome, graph.Outcome)
	if lock == nil {
		return nil, outcome, findings
	}
	if ds := plan.CheckLockInventory(lock, graph); len(ds) != 0 {
		outcome = "invalid_invocation"
		findings = append(findings, ds...)
	}

	packages, gaps := graph.PinPackages()
	if mode == plan.GraphPins {
		rowOutcome, rows, inputs, inputGaps := plan.CheckDependencyPinInputs(lock, graph)
		outcome = inputOutcome(outcome, rowOutcome)
		findings = append(findings, rows...)
		gaps = append(gaps, inputGaps...)
		if outcome != "" || len(gaps) != 0 || packages == nil {
			// T242: this operation can report pins proved individually,
			// but cannot supply inputs to a target's verifier.
			pins, pinGaps := toolchain.VerifyDependencyPinInputs(lock, graph.RootDir, inputs)
			if len(pins) != 0 {
				outcome = inputOutcome(outcome, "missing_prerequisite")
				findings = append(findings, localPinDiagnostics(pins, graph.RootDir, ".", "")...)
			}
			gaps = append(gaps, pinGaps...)
		}
	}
	if outcome != "" {
		return nil, outcome, findings
	}
	if len(gaps) != 0 || packages == nil {
		return nil, "internal_failure", unprovedDependencies()
	}
	c.packages = packages
	c.lockDigest = digest
	return lock, "", nil
}

// V4: both outcomes come from plan or pin input checks.
func inputOutcome(outcome, next string) string {
	if outcome == "" || next == "invalid_invocation" {
		return next
	}
	return outcome
}

// T216r: retain the existing refusal for unproved routes pending integration.
func unprovedDependencies() []diag.Occurrence {
	return inputError("TOOL.0011", "internal_failure", "Package dependencies are not supported yet.")
}

// J16, J36, T242: callers use a complete view from the same graph.
func resolvedDependencies(packages []plan.ResolvedPackage) map[string]toolchain.ResolvedDependency {
	deps := make(map[string]toolchain.ResolvedDependency, len(packages)-1)
	for _, pkg := range packages[1:] {
		deps[pkg.Plan.Package] = toolchain.ResolvedDependency{Plan: pkg.Plan, Path: pkg.RelativePath}
	}
	return deps
}

// J3, G25: anchor the contained reader at the proved route's ancestor
// and retain exact lookup for the dependency directory and its inputs.
func dependencyFS(root, route string) (fs.FS, error) {
	for strings.HasPrefix(route, "../") {
		root = filepath.Dir(root)
		route = route[3:]
	}
	return fs.Sub(inputfs.Dir(root), route)
}
