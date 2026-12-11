package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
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

// J40, V4, X14: distinguish absence, a constraint violation during
// resolution, and an invalid written path at the CLI boundary.
func TestJ40CLI(t *testing.T) {
	fixtureToolchain(t)
	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/pert").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}
	for _, tc := range []struct {
		name, fields, code, outcome string
		symlink                     bool
	}{
		{"test-input-wrong-case", `,"tests":{"inputs":["Data/value"]}`, "PLAN.0022", "missing_prerequisite", false},
		{"test-input-symlink", `,"tests":{"inputs":["data/value"]}`, "PLAN.0008", "missing_prerequisite", true},
		{"test-input-written-traversal", `,"tests":{"inputs":["../value"]}`, "PLAN.0008", "invalid_invocation", false},
		{"policy-wrong-case", `,"policy":["Data/value"]`, "PLAN.0022", "missing_prerequisite", false},
		{"policy-symlink", `,"policy":["data/value"]`, "PLAN.0008", "missing_prerequisite", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn a() {}\n")
			if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
				t.Fatalf("lock setup: %s %v", r.Outcome, r.Diagnostics)
			}
			if err := os.Mkdir(filepath.Join(dir, "data"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "data", "value"), "schema 1.0;\n")
			if tc.symlink {
				moveToSymlink(t, dir, "data")
			}
			writeFile(t, filepath.Join(dir, "build.plan.json"), strings.TrimSuffix(fixturePlan, "}")+tc.fields+"}")

			for _, command := range []string{"plan", "check"} {
				t.Run(command, func(t *testing.T) {
					cmd := exec.Command(bin, command, "--json")
					cmd.Dir = dir
					out, err := cmd.Output()
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 2 {
						t.Fatalf("want exit 2, got %v\n%s", err, out)
					}
					var got struct {
						Outcome     string
						Diagnostics []struct{ Code string }
						End         struct{ Complete bool }
					}
					if err := json.Unmarshal(out, &got); err != nil {
						t.Fatalf("decode result: %v\n%s", err, out)
					}
					if got.Outcome != tc.outcome || got.End.Complete || len(got.Diagnostics) != 1 || got.Diagnostics[0].Code != tc.code {
						t.Fatalf("want %s with %s and incomplete evidence, got %+v", tc.outcome, tc.code, got)
					}
				})
			}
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

// J12, V4, V6, D6: a policy read occurrence cannot hide a missing test input.
func TestMissingDeclaredInputWithMissingPolicy(t *testing.T) {
	fixtureToolchain(t)
	dir := t.TempDir()
	makeRuleFixture(t, dir, ".", "fn f() {}\n")
	writeFile(t, filepath.Join(dir, "build.plan.json"),
		strings.TrimSuffix(fixturePlan, "}")+`,"policy":["policy.rules"],"tests":{"inputs":["data.txt"]}}`)
	policy := filepath.Join(dir, "policy.rules")
	data := filepath.Join(dir, "data.txt")
	writeFile(t, policy, "schema 1.0;\n")
	writeFile(t, data, "test data")
	if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("valid plan: %s %v", r.Outcome, r.Diagnostics)
	}
	for _, name := range []string{policy, data} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}

	assertMissing := func(t *testing.T, paths ...string) {
		t.Helper()
		r := Check(dir)
		if r.Outcome != "missing_prerequisite" || r.End.Complete || len(r.Diagnostics) != len(paths) {
			t.Fatalf("check: %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
		}
		for _, path := range paths {
			if !slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool {
				return d.Code == "PLAN.0022" && strings.Contains(d.Msg, path)
			}) {
				t.Errorf("missing diagnostic for %s: %v", path, r.Diagnostics)
			}
		}
	}
	t.Run("both-missing", func(t *testing.T) { assertMissing(t, "policy.rules", "data.txt") })
	writeFile(t, policy, "schema 1.0;\n")
	t.Run("only-data-missing", func(t *testing.T) { assertMissing(t, "data.txt") })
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

// J21, J36, P18, V7: a malformed rule-fixture plan prevents resolution.
func TestPlanDoesNotWriteLockOnMalformedRuleFixturePlan(t *testing.T) {
	fixtureToolchain(t)
	for _, tc := range []struct {
		name        string
		hasLock     bool
		missingData bool
	}{
		{name: "absent"},
		{name: "existing", hasLock: true},
		{name: "missing-data", hasLock: true, missingData: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPolicyPackage(t)
			lock := filepath.Join(dir, "build.lock.json")
			var previous []byte
			if !tc.hasLock {
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
			} else {
				var err error
				previous, err = os.ReadFile(lock)
				if err != nil {
					t.Fatal(err)
				}
				previous = append(previous, '\n')
				writeFile(t, lock, string(previous))
			}
			const path = "fixtures/hot-pass/build.plan.json"
			writeFile(t, filepath.Join(dir, path), "{\n")
			if tc.missingData {
				ownerPlan := filepath.Join(dir, "build.plan.json")
				data, err := os.ReadFile(ownerPlan)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, ownerPlan, strings.TrimSuffix(strings.TrimSpace(string(data)), "}")+
					`,"tests":{"inputs":["data.txt"]}}`)
			}
			r := Plan(dir, []string{"--write-lock"})
			if r.Outcome != "invalid_invocation" || r.End.Complete || !slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool {
				span, ok := d.Span.(diag.Span)
				return d.Code == "PLAN.0001" && ok && span.Path == "app/"+path
			}) {
				t.Errorf("plan: %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
			}
			if tc.missingData && !slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool {
				return d.Code == "PLAN.0022" && strings.Contains(d.Msg, "data.txt")
			}) {
				t.Errorf("missing data diagnostic: %v", r.Diagnostics)
			}
			got, err := os.ReadFile(lock)
			if !tc.hasLock && !errors.Is(err, os.ErrNotExist) ||
				tc.hasLock && (err != nil || !bytes.Equal(got, previous)) {
				t.Errorf("failed resolution changed the lock: %v", err)
			}
		})
	}
}

// G25, J20, V6, V23: an invalid source path cannot be published or hashed.
func TestOrdinarySourceRejectsInvalidDiscoveredPath(t *testing.T) {
	fixtureToolchain(t)
	for _, path := range []string{"first\tsecond.pert", "first\u0085second/sample.pert"} {
		t.Run(path, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn f() {}\n")
			if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
				t.Fatalf("valid plan: %s %v", r.Outcome, r.Diagnostics)
			}
			lock := filepath.Join(dir, "build.lock.json")
			previous, err := os.ReadFile(lock)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(dir, "src", path)
			if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, name, "fn f() {}\n")
			t.Run("plan", func(t *testing.T) {
				assertInputDiagnostic(t, Plan(dir, nil), "PLAN.0008")
			})
			t.Run("plan-write-lock", func(t *testing.T) {
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
				assertInputDiagnostic(t, Plan(dir, []string{"--write-lock"}), "PLAN.0008")
				if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("failed resolution created a lock: %v", err)
				}
			})
			writeFile(t, lock, string(previous))
			t.Run("check", func(t *testing.T) {
				r := Check(dir)
				if r.Outcome != "violated" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "NAME.0011" {
					t.Errorf("check: %s, diagnostics %v", r.Outcome, r.Diagnostics)
				}
				if _, ok := r.InputHash.(diag.Unavailable); !ok {
					t.Errorf("input hash is available: %v", r.InputHash)
				}
				if _, ok := r.PlanID.(diag.Unavailable); !ok {
					t.Errorf("plan ID is available: %v", r.PlanID)
				}
			})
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
