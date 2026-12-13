package driver

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/toolchain"
)

func dependencyFixture(t *testing.T) (string, *toolchain.Toolchain) {
	t.Helper()
	tc := fixtureToolchain(t)
	dir := t.TempDir()
	for _, pkg := range []struct{ name, fields, code string }{
		{"app", `,"dependencies":{"relay":{"path":"../relay"}}`, "import relay::lib;\nfn value() -> u8 { return lib::value(); }\n"},
		{"relay", `,"dependencies":{"leaf":{"path":"../leaf"}}`, "import leaf::lib;\npub fn value() -> u8 { return lib::value(); }\n"},
		{"leaf", `,"bindings":["catalog.json"]`, "pub fn value() -> u8 { return 1; }\n"},
	} {
		pkgDir := filepath.Join(dir, pkg.name)
		if err := os.MkdirAll(filepath.Join(pkgDir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(pkgDir, "build.plan.json"), fmt.Sprintf(
			`{"schema":"1.0","package":%q,"targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"test"%s}`, pkg.name, pkg.fields))
		writeFile(t, filepath.Join(pkgDir, "src", "lib.pert"), pkg.code)
	}
	writeFile(t, filepath.Join(dir, "leaf", "catalog.json"), "{}")
	return filepath.Join(dir, "app"), tc
}

func dependencyFixtureLock(t *testing.T, dir string, tc *toolchain.Toolchain) []byte {
	t.Helper()
	readPlan := func(path string) *plan.Plan {
		data, err := os.ReadFile(filepath.Join(path, "build.plan.json"))
		if err != nil {
			t.Fatal(err)
		}
		p, ds := plan.Parse(&source.File{Bytes: data})
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		return p
	}
	deps := make(map[string]toolchain.ResolvedDependency)
	for _, name := range []string{"leaf", "relay"} {
		path := "../" + name
		deps[name] = toolchain.ResolvedDependency{Plan: readPlan(filepath.Join(dir, path)), Path: path}
	}
	data, err := toolchain.WriteLockWithDependencies(readPlan(dir), tc, dir, deps)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertDependencyOutcome(t *testing.T, r *result.Result, outcome string, codes ...string) {
	t.Helper()
	if r.Outcome != outcome {
		t.Errorf("outcome %s, want %s: %+v", r.Outcome, outcome, r.Diagnostics)
	}
	got := make(map[string]int)
	for _, d := range r.Diagnostics {
		got[d.Code]++
	}
	want := make(map[string]int)
	for _, code := range codes {
		want[code]++
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("codes %v, want %v: %+v", got, want, r.Diagnostics)
	}
}

// J16, J17, J36, G25, G26, V6, V10.
func TestDriverDependencyLifecycle(t *testing.T) {
	dir, tc := dependencyFixture(t)
	lockPath := filepath.Join(dir, "build.lock.json")
	writeFile(t, lockPath, "{ malformed previous lock")
	created := Plan(dir, []string{"--write-lock"})
	assertDependencyOutcome(t, created, "resolved")
	if got, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(got, dependencyFixtureLock(t, dir, tc)) {
		t.Errorf("written transitive lock: %s (%v)", got, err)
	}
	checked := Check(dir)
	assertDependencyOutcome(t, checked, "satisfied")
	assertDependencyOutcome(t, Query(dir, []string{"definition", "leaf::lib::value"}), "answered")
	if created.InputHash != checked.InputHash || created.PlanID != checked.PlanID {
		t.Errorf("creation and verification reported different identities")
	}

	writeFile(t, filepath.Join(dir, "../leaf/src/lib.pert"), "pub fn value() -> u8 { return 2; }\n")
	ordinary := Plan(dir, nil)
	assertDependencyOutcome(t, ordinary, "resolved")
	assertDependencyOutcome(t, Check(dir), "missing_prerequisite", "PLAN.0021")
	if ordinary.InputHash == created.InputHash || ordinary.PlanID == created.PlanID {
		t.Errorf("a transitive source edit preserved the input or plan identity")
	}
	relocked := Plan(dir, []string{"--write-lock"})
	assertDependencyOutcome(t, relocked, "resolved")
	assertDependencyOutcome(t, Check(dir), "satisfied")
	if relocked.InputHash == ordinary.InputHash || relocked.PlanID == ordinary.PlanID {
		t.Errorf("new lock bytes preserved the input or plan identity")
	}
	if got, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(got, dependencyFixtureLock(t, dir, tc)) {
		t.Errorf("rewritten transitive lock: %s (%v)", got, err)
	}
}

// J15–J17, J38, J45–J46, V4: retain independent findings from a clean
// lock, including bindings and the valid rows of an incomplete graph.
func TestDriverDependencyEvidence(t *testing.T) {
	for _, name := range []string{"operation", "partial", "forms", "same_identity"} {
		t.Run(name, func(t *testing.T) {
			dir, tc := dependencyFixture(t)
			lock := dependencyFixtureLock(t, dir, tc)
			lockPath := filepath.Join(dir, "build.lock.json")
			writeFile(t, lockPath, string(lock))
			switch name {
			case "operation":
				if err := os.Remove(lockPath); err != nil {
					t.Fatal(err)
				}
				assertDependencyOutcome(t, Plan(dir, nil), "missing_prerequisite", "PLAN.0022")
				assertDependencyOutcome(t, Check(dir), "missing_prerequisite", "PLAN.0020")
				writeFile(t, lockPath, string(lock))
				if err := os.Remove(filepath.Join(dir, "../leaf/build.plan.json")); err != nil {
					t.Fatal(err)
				}
				assertDependencyOutcome(t, Plan(dir, nil), "missing_prerequisite", "PLAN.0022")
				assertDependencyOutcome(t, Check(dir), "missing_prerequisite", "PLAN.0020")
				assertDependencyOutcome(t, Plan(dir, []string{"--write-lock"}), "missing_prerequisite", "PLAN.0020")
				if got, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(got, lock) {
					t.Errorf("failure changed the lock: %s (%v)", got, err)
				}
				if err := os.Remove(lockPath); err != nil {
					t.Fatal(err)
				}
				assertDependencyOutcome(t, Plan(dir, []string{"--write-lock"}), "missing_prerequisite", "PLAN.0020")
				if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
					t.Errorf("failure published a lock: %v", err)
				}
			case "partial":
				rootPlan := filepath.Join(dir, "build.plan.json")
				data, err := os.ReadFile(rootPlan)
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, rootPlan, strings.Replace(string(data), `"relay":{"path":"../relay"}`, `"relay":{"path":"../relay"},"unknown":{"path":"../unknown"}`, 1))
				writeFile(t, filepath.Join(dir, "../leaf/catalog.json"), "{}\n")
				before := strings.Replace(string(lock), `"compiler":`, `"unlisted":`, 1)
				writeFile(t, lockPath, before)
				assertDependencyOutcome(t, Plan(dir, nil), "invalid_invocation", "PLAN.0018", "PLAN.0022")
				assertDependencyOutcome(t, Check(dir), "invalid_invocation", "PLAN.0018", "PLAN.0020", "PLAN.0021", "PLAN.0021")
			case "forms":
				before := strings.Replace(string(lock), `"leaf/catalog.json"`, `"leaf/../catalog.json"`, 1)
				writeFile(t, lockPath, before)
				writeFile(t, filepath.Join(dir, "../leaf/src/lib.pert"), "pub fn value() -> u8 { return 2; }\n")
				assertDependencyOutcome(t, Plan(dir, nil), "invalid_invocation", "PLAN.0008")
				assertDependencyOutcome(t, Check(dir), "invalid_invocation", "PLAN.0008")
			case "same_identity":
				alternate := "../../" + filepath.Base(filepath.Dir(dir)) + "/leaf"
				writeFile(t, lockPath, strings.Replace(string(lock), `"../leaf"`, fmt.Sprintf("%q", alternate), 1))
				assertDependencyOutcome(t, Check(dir), "satisfied")
				writeFile(t, lockPath, strings.Replace(string(lock), `"../leaf"`, `"../relay"`, 1))
				assertDependencyOutcome(t, Plan(dir, nil), "resolved")
				assertDependencyOutcome(t, Check(dir), "invalid_invocation", "PLAN.0018")
			}
		})
	}
}

// J17, J36, J45, V4: missing dependency inputs cannot publish a root lock.
func TestDependencyLockMissingInputs(t *testing.T) {
	for _, missing := range []string{"plan", "directory"} {
		for _, prior := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/prior_%t", missing, prior), func(t *testing.T) {
				dir, tc := dependencyFixture(t)
				lockPath := filepath.Join(dir, "build.lock.json")
				lock := dependencyFixtureLock(t, dir, tc)
				if prior {
					writeFile(t, lockPath, string(lock))
				}
				leaf := filepath.Join(dir, "../leaf")
				planBytes, err := os.ReadFile(filepath.Join(leaf, "build.plan.json"))
				if err != nil {
					t.Fatal(err)
				}
				if missing == "plan" {
					err = os.Remove(filepath.Join(leaf, "build.plan.json"))
				} else {
					err = os.RemoveAll(leaf)
				}
				if err != nil {
					t.Fatal(err)
				}
				assertDependencyOutcome(t, Plan(dir, []string{"--write-lock"}), "missing_prerequisite", "PLAN.0020")
				got, err := os.ReadFile(lockPath)
				if prior && (err != nil || !bytes.Equal(got, lock)) {
					t.Errorf("prior lock changed: %v", err)
				}
				if !prior && !os.IsNotExist(err) {
					t.Errorf("unexpected lock: %v", err)
				}
				if err := os.MkdirAll(filepath.Join(leaf, "src"), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(leaf, "build.plan.json"), string(planBytes))
				writeFile(t, filepath.Join(leaf, "src/lib.pert"), "pub fn value() -> u8 { return 2; }\n")
				writeFile(t, filepath.Join(leaf, "catalog.json"), "{}")
				assertDependencyOutcome(t, Plan(dir, []string{"--write-lock"}), "resolved")
				got, err = os.ReadFile(lockPath)
				if err != nil || !bytes.Equal(got, dependencyFixtureLock(t, dir, tc)) || bytes.Equal(got, lock) {
					t.Errorf("changed tree was not relocked: %v", err)
				}
			})
		}
	}
}
