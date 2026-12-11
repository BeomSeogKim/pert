package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

func TestDeclaredInputContainment(t *testing.T) {
	fixtureToolchain(t)
	for _, tc := range []struct {
		name, fields, path string
	}{
		{"policy-file", `,"policy":["data/value"]`, "data/value"},
		{"test-input-directory", `,"tests":{"inputs":["data/value"]}`, "data"},
		{"benchmark-file", `,"benchmarks":[{"id":"hot","function":"app::a::a","fixture":"data/value","fixture_digest":"sha256:` + strings.Repeat("0", 64) + `","checksum":"0","unit":"byte","units":1}]`, "data/value"},
		{"source-directory", "", "src"},
		{"compile-fixture-directory", `,"compile_fixtures":[{"path":"data"}]`, "data"},
		{"plan-file", "", "build.plan.json"},
		{"lock-file", "", "build.lock.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn a() {}\n")
			writeFile(t, filepath.Join(dir, "build.plan.json"), strings.TrimSuffix(fixturePlan, "}")+tc.fields+"}")
			makeRuleFixture(t, dir, "data", "fn a() {}\n")
			writeFile(t, filepath.Join(dir, "data", "value"), "schema 1.0;\n")
			if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
				t.Fatalf("valid inputs: %s %v", r.Outcome, r.Diagnostics)
			}
			moveToSymlink(t, dir, tc.path)
			assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0008")
			assertInputDiagnostic(t, Check(dir), "PLAN.0008")
		})
	}
}

func TestDeclaredInputSpelling(t *testing.T) {
	fixtureToolchain(t)
	dir := t.TempDir()
	makeRuleFixture(t, dir, ".", "fn a() {}\n")
	makeRuleFixture(t, dir, "data", "fn a() {}\n")
	writeFile(t, filepath.Join(dir, "data", "value"), "fixture bytes")
	if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("valid inputs: %s %v", r.Outcome, r.Diagnostics)
	}
	for _, path := range []string{"Data/value", "data/Value"} {
		t.Run(path, func(t *testing.T) {
			writeFile(t, filepath.Join(dir, "build.plan.json"), strings.TrimSuffix(fixturePlan, "}")+`,"tests":{"inputs":["`+path+`"]}}`)
			assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0022")
			assertInputDiagnostic(t, Check(dir), "PLAN.0022")
		})
	}
}

func TestRuleFixtureInputContainment(t *testing.T) {
	fixtureToolchain(t)
	for _, path := range []string{"fixtures/hot-pass", "fixtures/hot-pass/build.plan.json", "fixtures/hot-pass/src"} {
		t.Run(path, func(t *testing.T) {
			dir := copyPolicyPackage(t)
			moveToSymlink(t, dir, path)
			assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0008")
			assertInputDiagnostic(t, Check(dir), "PLAN.0024")
		})
	}
}

func TestRuleFixtureInputSpelling(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "fixtures", "hot-pass", "build.plan.json"),
		strings.TrimSuffix(fixturePlan, "}")+`,"source_root":"SRC"}`)
	assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0022")
	assertInputDiagnostic(t, Check(dir), "PLAN.0024")
}

func TestPlanWriteLockRejectsSymlink(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	outside := moveToSymlink(t, dir, "build.lock.json")
	writeFile(t, outside, "outside the package\n")
	assertInputDiagnostic(t, Plan(dir, []string{"--write-lock"}), "PLAN.0008")
	if got, err := os.ReadFile(outside); err != nil || string(got) != "outside the package\n" {
		t.Fatalf("outside lock changed: %q, error %v", got, err)
	}
}

func moveToSymlink(t *testing.T, root, path string) string {
	t.Helper()
	name := filepath.Join(root, path)
	outside := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.Rename(name, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, name); err != nil {
		t.Fatal(err)
	}
	return outside
}

func assertInputDiagnostic(t *testing.T, r *result.Result, code string) {
	t.Helper()
	if r.End.Complete || result.ExitStatus(r.Outcome) == 0 || !slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool { return d.Code == code }) {
		t.Errorf("want %s, outcome %s, diagnostics %v", code, r.Outcome, r.Diagnostics)
	}
}
