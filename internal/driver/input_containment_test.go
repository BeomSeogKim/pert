package driver

import (
	"errors"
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

// J3, J12, V4, V6, D6: the declared input and source failures are independent.
func TestMissingDeclaredInputWithSourceError(t *testing.T) {
	fixtureToolchain(t)
	dir := t.TempDir()
	makeRuleFixture(t, dir, ".", "fn f() -> u8 { return true; }\n")
	writeFile(t, filepath.Join(dir, "build.plan.json"),
		strings.TrimSuffix(fixturePlan, "}")+`,"tests":{"inputs":["test-data.txt"]}}`)
	data := filepath.Join(dir, "test-data.txt")
	writeFile(t, data, "test data")
	if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("valid plan: %s %v", r.Outcome, r.Diagnostics)
	}
	if err := os.Remove(data); err != nil {
		t.Fatal(err)
	}
	assertMissing := func(t *testing.T, otherCode string) {
		t.Helper()
		r := Check(dir)
		var codes []string
		for _, d := range r.Diagnostics {
			codes = append(codes, d.Code)
		}
		if r.Outcome != "missing_prerequisite" || r.End.Complete || !slices.Equal(codes, []string{"PLAN.0022", otherCode}) ||
			!slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool { return strings.Contains(d.Msg, "test-data.txt") }) {
			t.Fatalf("check: %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
		}
	}
	t.Run("type-error", func(t *testing.T) { assertMissing(t, "TYPE.0001") })
	if err := os.Rename(filepath.Join(dir, "src"), filepath.Join(dir, "moved-src")); err != nil {
		t.Fatal(err)
	}
	t.Run("source-input-error", func(t *testing.T) { assertMissing(t, "PLAN.0022") })
}

// J36: a failed resolution cannot create or replace the lock.
func TestPlanDoesNotWriteLockOnMissingDeclaredInput(t *testing.T) {
	fixtureToolchain(t)
	for _, prior := range []string{"absent", "existing"} {
		t.Run(prior, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn f() {}\n")
			writeFile(t, filepath.Join(dir, "build.plan.json"),
				strings.TrimSuffix(fixturePlan, "}")+`,"tests":{"inputs":["test-data.txt"]}}`)
			lock := filepath.Join(dir, "build.lock.json")
			if prior == "existing" {
				writeFile(t, lock, "previous lock bytes")
			}
			assertInputDiagnostic(t, Plan(dir, []string{"--write-lock"}), "PLAN.0022")
			got, err := os.ReadFile(lock)
			if prior == "absent" && !errors.Is(err, os.ErrNotExist) ||
				prior == "existing" && (err != nil || string(got) != "previous lock bytes") {
				t.Fatalf("failed resolution changed %s lock: %q, %v", prior, got, err)
			}
		})
	}
}

// G25, J21, V6: discovered components follow the same rules as written paths.
func TestCompileFixtureRejectsInvalidDiscoveredPath(t *testing.T) {
	fixtureToolchain(t)
	for _, path := range []string{"first\tsecond.txt", "first\u0085second/sample.txt"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn f() {}\n")
			makeRuleFixture(t, dir, "fixtures/sample", "fn f() {}\n")
			writeFile(t, filepath.Join(dir, "build.plan.json"),
				strings.TrimSuffix(fixturePlan, "}")+`,"compile_fixtures":[{"path":"fixtures/sample"}]}`)
			if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
				t.Fatalf("valid fixture: %s %v", r.Outcome, r.Diagnostics)
			}
			name := filepath.Join(dir, "fixtures", "sample", path)
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, name, "fixture bytes")
			assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0008")
			assertInputDiagnostic(t, Check(dir), "PLAN.0008")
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

// J15, J36: an output path that folds to another entry cannot replace it.
func TestPlanWriteLockPreservesWrongCaseLock(t *testing.T) {
	fixtureToolchain(t)
	dir := t.TempDir()
	makeRuleFixture(t, dir, ".", "fn f() {}\n")
	wrongCase := filepath.Join(dir, "Build.lock.json")
	writeFile(t, wrongCase, "previous bytes")
	if _, err := os.Stat(filepath.Join(dir, "build.lock.json")); errors.Is(err, os.ErrNotExist) {
		t.Skip("test requires a case-folding filesystem")
	} else if err != nil {
		t.Fatal(err)
	}
	assertInputDiagnostic(t, Plan(dir, []string{"--write-lock"}), "PLAN.0020")
	if got, err := os.ReadFile(wrongCase); err != nil || string(got) != "previous bytes" {
		t.Fatalf("wrong-case lock changed: %q, %v", got, err)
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
