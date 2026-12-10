package driver

import (
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
)

// P19, P22: with a matching baseline the report follows the rule result,
// and only clean_match satisfies the request; without the option the
// outcome is the same and the report is no_baseline.
func TestExpectPolicyReport(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	for _, tc := range []struct {
		dir, report, outcome string
	}{
		{"clean", "clean_match", "satisfied"},
		{"mutant", "policy_violation", "violated"},
	} {
		dir := filepath.Join(milestoneDir, tc.dir)
		r := Check(dir, "--expect-policy", milestonePolicy)
		p, ok := r.Policy.(result.Policy)
		if !ok || p.Expected != milestonePolicy || p.Baseline != "equal" || p.Report != tc.report || r.Outcome != tc.outcome {
			t.Errorf("%s: outcome %s, policy %+v", tc.dir, r.Outcome, r.Policy)
		}
		for _, d := range r.Diagnostics {
			if d.Code == "RULE.0003" {
				t.Errorf("%s: a matching baseline produced %+v", tc.dir, d)
			}
		}
		if plain := Check(dir); plain.Outcome != r.Outcome || plain.Policy.(result.Policy).Report != "no_baseline" {
			t.Errorf("%s without the option: outcome %s, policy %+v", tc.dir, plain.Outcome, plain.Policy)
		}
	}
}

// V11: with --expect-policy and no listed policy file the identity is P18
// over the three header lines alone, and it is compared.
func TestExpectPolicyWithoutPolicyFiles(t *testing.T) {
	fixtureToolchain(t)
	dir := filepath.Join("testdata", "ok")
	header := plan.FileDigest([]byte("pert-policy 1\nevaluator 0\nschema 1.0\n"))
	if r := Check(dir); r.Policy != unavailable("not_requested") {
		t.Fatalf("without the option: %+v", r.Policy)
	}
	match := Check(dir, "--expect-policy", header)
	p, ok := match.Policy.(result.Policy)
	if !ok || p.Identity != header || p.Report != "clean_match" || len(p.Rules) != 0 || match.Outcome != "satisfied" {
		t.Fatalf("match: outcome %s, policy %+v", match.Outcome, match.Policy)
	}
	other := "sha256:" + strings.Repeat("0", 64)
	mismatch := Check(dir, "--expect-policy", other)
	p, ok = mismatch.Policy.(result.Policy)
	if !ok || p.Baseline != "differs" || p.Report != "mismatch" || mismatch.Outcome != "violated" ||
		len(mismatch.Diagnostics) != 1 || mismatch.Diagnostics[0].Code != "RULE.0003" || mismatch.Diagnostics[0].Rule != "" ||
		strings.Join(mismatch.Diagnostics[0].Fact, " ") != "expected "+other+" identity "+header {
		t.Fatalf("mismatch: outcome %s, policy %+v, diagnostics %+v", mismatch.Outcome, mismatch.Policy, mismatch.Diagnostics)
	}
}

// P19, TOOL.0001: a malformed, missing or repeated option is an invalid
// invocation with one diagnostic.
func TestExpectPolicyInvocation(t *testing.T) {
	fixtureToolchain(t)
	dir := filepath.Join("testdata", "ok")
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"--expect-policy"},
		{"--expect-policy", "sha256:" + strings.Repeat("a", 63)},
		{"--expect-policy", "sha256:" + strings.Repeat("A", 64)},
		{"--expect-policy", "sha512:" + strings.Repeat("a", 64)},
		{"--expect-policy", strings.Repeat("a", 64)},
		{"--expect-policy", digest, "--expect-policy", digest},
		{"--expect-policy", digest, "--config"},
		{"--expect", digest},
	} {
		r := Check(dir, args...)
		if r.Outcome != "invalid_invocation" || r.End.Errors != 1 || r.Diagnostics[0].Code != "TOOL.0001" {
			t.Errorf("check %v: outcome %s, diagnostics %+v", args, r.Outcome, r.Diagnostics)
		}
	}
	if r := Check(dir, "--config", "release", "--expect-policy", digest); r.Outcome != "violated" || r.Configuration != "release" {
		t.Errorf("both options: outcome %s, configuration %v", r.Outcome, r.Configuration)
	}
}

// V11, P22: when a listed policy file is broken, rule evaluation does not
// run; even a matching digest yields no policy record, no clean_match and no
// RULE.0003.
func TestExpectPolicyBrokenPolicyFile(t *testing.T) {
	fixtureToolchain(t)
	dir := packageCopy(t, "ok", func(name, content string) string {
		if name == "build.plan.json" {
			return strings.Replace(content, `"toolchain": "test"`, `"toolchain": "test", "policy": ["bad.rules"]`, 1)
		}
		return content
	})
	writeFile(t, filepath.Join(dir, "bad.rules"), "this is not a policy\n")
	plain := Check(dir)
	identity, _ := plain.RuleSet.(string)
	if plain.Outcome != "violated" || identity == "" {
		t.Fatalf("broken policy without the option: outcome %s, rule set %v", plain.Outcome, plain.RuleSet)
	}
	r := Check(dir, "--expect-policy", identity)
	if r.Outcome != "violated" || r.Policy != unavailable("stage_not_reached") {
		t.Fatalf("broken policy with a matching digest: outcome %s, policy %+v", r.Outcome, r.Policy)
	}
	for _, d := range r.Diagnostics {
		if d.Code == "RULE.0003" {
			t.Errorf("unexpected %+v", d)
		}
	}
}
