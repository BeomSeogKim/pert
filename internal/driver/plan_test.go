package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/golden"
	"pert/internal/result"
)

// copyMilestone copies the milestone package name to a temporary directory.
func copyMilestone(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(milestoneDir, name))); err != nil {
		t.Fatal(err)
	}
	return dir
}

// X12, V4, V23, V28: plan resolves the clean package; the text carries the
// plan view in the plan record. Durations are masked.
func TestPlanMilestone(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	r := Plan(filepath.Join(milestoneDir, "clean"), nil)
	if r.Outcome != "resolved" || result.ExitStatus(r.Outcome) != 0 {
		t.Fatalf("outcome %s, diagnostics %+v", r.Outcome, r.Diagnostics)
	}
	var got bytes.Buffer
	if err := r.WriteText(&got); err != nil {
		t.Fatal(err)
	}
	text := strings.Join(milestoneRecords(got.String()), "\n")
	golden.Check(t, filepath.Join(milestoneDir, "expected", "plan.txt"), []byte(text))

	// V10: plan reports the identities that check reports.
	c := Check(filepath.Join(milestoneDir, "clean"))
	if r.PlanID != c.PlanID || r.InputHash != c.InputHash || r.Toolchain != c.Toolchain || r.RuleSet != c.RuleSet {
		t.Errorf("plan identities %v %v %v %v differ from check %v %v %v %v",
			r.PlanID, r.InputHash, r.Toolchain, r.RuleSet, c.PlanID, c.InputHash, c.Toolchain, c.RuleSet)
	}
}

// J36: --write-lock writes the lock that the milestone keeps, also over an
// absent or malformed lock, and plain plan never writes one.
func TestPlanWriteLock(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	want, err := os.ReadFile(filepath.Join(milestoneDir, "clean", "build.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	dir := copyMilestone(t, "clean")
	lock := filepath.Join(dir, "build.lock.json")
	for _, before := range []string{"", "{ not a lock"} {
		if before == "" {
			os.Remove(lock)
		} else if err := os.WriteFile(lock, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
		plain := Plan(dir, nil)
		if plain.Outcome == "resolved" {
			t.Fatalf("plan over lock %q resolved", before)
		}
		if got, _ := os.ReadFile(lock); string(got) != before {
			t.Fatalf("plain plan changed the lock to %q", got)
		}
		r := Plan(dir, []string{"--write-lock"})
		if r.Outcome != "resolved" {
			t.Fatalf("plan --write-lock over lock %q: %s %+v", before, r.Outcome, r.Diagnostics)
		}
		if got, _ := os.ReadFile(lock); !bytes.Equal(got, want) {
			t.Fatalf("written lock differs from the milestone lock:\n%s", got)
		}
	}
	if c := Check(dir); c.Outcome != "satisfied" {
		t.Errorf("check after --write-lock: %s %+v", c.Outcome, c.Diagnostics)
	}
}

// J6, S32, J36: plan uses the adapter's module and declaration rows before
// publishing a lock, including for a source tree with no Pert modules.
func TestPlanWithFactSource(t *testing.T) {
	tc := fixtureToolchain(t)
	const entry = "app::os::decoder_abi"
	const target = "aarch64-apple-darwin"
	for _, test := range []struct {
		name, kind, module, declKind, invalid string
	}{
		{name: "library", kind: "static_library", module: entry},
		{name: "executable", kind: "executable", module: entry, declKind: "fn"},
		{name: "absent-entry", kind: "static_library", module: "app::other", invalid: "names absent entry module"},
		{name: "missing-main", kind: "executable", module: entry, declKind: "const", invalid: "has no main function"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			const rustPath = "src/os/decoder_abi.rs"
			if err := os.MkdirAll(filepath.Join(dir, "src", "os"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, rustPath), "fn main() {}\n")
			p := strings.TrimSuffix(fixturePlan, "}") + `,"products":[{"name":"record","kind":"` + test.kind + `","entry":"` + entry + `"}]}`
			writeFile(t, filepath.Join(dir, "build.plan.json"), p)
			lock := filepath.Join(dir, "build.lock.json")
			calls := 0
			opts := Options{FactSource: func(gotDir, gotTarget string) (*facts.Set, []diag.Occurrence, error) {
				calls++
				if gotDir != dir || gotTarget != target {
					t.Fatalf("unexpected fact request for %s, target %s", gotDir, gotTarget)
				}
				set := &facts.Set{Target: target, Modules: []facts.Module{{ID: test.module, Path: "app/" + rustPath}}}
				if test.declKind != "" {
					set.Decls = []facts.Decl{{ID: entry + "::main", Module: entry, Kind: test.declKind}}
				}
				return set, nil, nil
			}}
			assertPlan := func(args []string) {
				t.Helper()
				calls = 0
				r := PlanWith(dir, opts, args)
				if calls != 1 {
					t.Errorf("fact source called %d times, want once", calls)
				}
				if test.invalid == "" {
					if r.Outcome != "resolved" || len(r.Diagnostics) != 0 {
						t.Errorf("outcome %s, diagnostics %v; want resolved", r.Outcome, r.Diagnostics)
					}
				} else if r.Outcome != "invalid_invocation" || len(r.Diagnostics) != 1 ||
					r.Diagnostics[0].Code != "PLAN.0014" || !strings.Contains(r.Diagnostics[0].Msg, test.invalid) {
					t.Errorf("outcome %s, diagnostics %v; want one PLAN.0014 containing %q", r.Outcome, r.Diagnostics, test.invalid)
				}
			}
			assertPlan([]string{"--write-lock"})
			wantLock := fixtureLock(t, tc, dir)
			if test.invalid != "" {
				if _, err := os.Stat(lock); !os.IsNotExist(err) {
					t.Errorf("expected no lock, stat returned %v", err)
				}
				writeFile(t, lock, string(wantLock))
			}
			assertPlan(nil)
			if got, err := os.ReadFile(lock); err != nil || !bytes.Equal(got, wantLock) {
				t.Errorf("lock differs from the expected lock: %v\n%s", err, got)
			}
		})
	}
}

// J16, J36, G25: the lock pins binding files by logical path, and check
// verifies the lock that plan wrote.
func TestPlanWriteLockBindings(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	dir := t.TempDir()
	files := map[string]string{
		"build.plan.json": `{"schema": "1.0", "package": "hello", "bindings": ["include/hello.h"],
 "targets": [{"id": "aarch64-apple-darwin"}], "toolchain": "milestone"}`,
		"include/hello.h": "unsigned hello_add(unsigned, unsigned);\n",
		"src/math.pert":   "fn add(a: u32, b: u32) -> u32 {\n    return a + b;\n}\n",
	}
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("plan --write-lock: %s %+v", r.Outcome, r.Diagnostics)
	}
	lock, _ := os.ReadFile(filepath.Join(dir, "build.lock.json"))
	if !bytes.Contains(lock, []byte(`"hello/include/hello.h": "sha256:`)) {
		t.Errorf("the lock does not pin the binding by logical path:\n%s", lock)
	}
	if c := Check(dir); c.Outcome != "satisfied" {
		t.Errorf("check after --write-lock: %s %+v", c.Outcome, c.Diagnostics)
	}
}

// J3, G25, J38: a valid path with a missing exact entry differs from a
// wrong-kind entry or symlink, and all differ from an invalid written path.
func TestPlanBindingPathConfined(t *testing.T) {
	fixtureToolchain(t)
	const binding = "include/catalog.json"
	planText := strings.TrimSuffix(fixturePlan, "}") + `,"bindings":["` + binding + `"]}`
	for _, tc := range []struct {
		name, path, code string
	}{
		{"missing-file", binding, "PLAN.0020"},
		{"different-file-case", binding, "PLAN.0020"},
		{"different-directory-case", "include", "PLAN.0020"},
		{"directory-as-file", binding, "PLAN.0008"},
		{"file-as-directory", "include", "PLAN.0008"},
		{"symlink-file", binding, "PLAN.0008"},
		{"symlink-directory", "include", "PLAN.0008"},
		{"written-traversal", binding, "PLAN.0008"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			makeRuleFixture(t, dir, ".", "fn a() {}\n")
			planName := filepath.Join(dir, "build.plan.json")
			writeFile(t, planName, planText)
			if err := os.Mkdir(filepath.Join(dir, "include"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, binding), "{}")
			if got := Plan(dir, []string{"--write-lock"}); got.Outcome != "resolved" {
				t.Fatalf("locking valid binding: %s %v", got.Outcome, got.Diagnostics)
			}
			outcome := "missing_prerequisite"
			name := filepath.Join(dir, tc.path)
			switch tc.name {
			case "written-traversal":
				writeFile(t, planName, strings.Replace(planText, binding, "../catalog.json", 1))
				outcome = "invalid_invocation"
			case "symlink-file", "symlink-directory":
				moveToSymlink(t, dir, tc.path)
			case "missing-file", "directory-as-file", "file-as-directory":
				if err := os.RemoveAll(name); err != nil {
					t.Fatal(err)
				}
				switch tc.name {
				case "directory-as-file":
					if err := os.Mkdir(name, 0o755); err != nil {
						t.Fatal(err)
					}
				case "file-as-directory":
					writeFile(t, name, "not a directory")
				}
			case "different-file-case", "different-directory-case":
				// Move through a temporary name so a case-folding file system
				// changes the spelling stored in the directory entry.
				temporary := name + ".original"
				if err := os.Rename(name, temporary); err != nil {
					t.Fatal(err)
				}
				replacement := filepath.Join(filepath.Dir(name), strings.ToUpper(filepath.Base(name)))
				if err := os.Rename(temporary, replacement); err != nil {
					t.Fatal(err)
				}
			}
			for _, r := range []*result.Result{Check(dir), Plan(dir, []string{"--write-lock"})} {
				if r.Outcome != outcome || r.End.Complete || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != tc.code {
					t.Errorf("%v: want %s with %s; got %s (complete %t), %v", r.Command, outcome, tc.code, r.Outcome, r.End.Complete, r.Diagnostics)
				}
			}
		})
	}
}

// J37: a missing toolchain names the directory looked in and what chose it;
// nothing is written.
func TestPlanMissingToolchain(t *testing.T) {
	dir := copyMilestone(t, "clean")
	lock := filepath.Join(dir, "build.lock.json")
	os.Remove(lock)
	missing := filepath.Join(t.TempDir(), "missing")
	home := t.TempDir()
	for _, tc := range []struct {
		env, want string
	}{
		{missing, `looked in "` + missing + `", named by PERT_TOOLCHAIN_ROOT`},
		{"", `looked in "` + filepath.Join(home, ".pert", "toolchains", "milestone") + `", the default`},
	} {
		t.Setenv("PERT_TOOLCHAIN_ROOT", tc.env)
		t.Setenv("HOME", home)
		r := Plan(dir, []string{"--write-lock"})
		if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PLAN.0020" ||
			!strings.Contains(r.Diagnostics[0].Msg, tc.want) {
			t.Errorf("PERT_TOOLCHAIN_ROOT=%q: %s %+v, want a message with %s", tc.env, r.Outcome, r.Diagnostics, tc.want)
		}
		if _, err := os.Stat(lock); err == nil {
			t.Errorf("PERT_TOOLCHAIN_ROOT=%q: a lock was written", tc.env)
		}
	}
	// check names the directory the same way.
	t.Setenv("PERT_TOOLCHAIN_ROOT", missing)
	r := Check(filepath.Join(milestoneDir, "clean"))
	if r.Outcome != "missing_prerequisite" || !strings.Contains(r.Diagnostics[0].Msg, "named by PERT_TOOLCHAIN_ROOT") {
		t.Errorf("check: %s %+v", r.Outcome, r.Diagnostics)
	}
}

// TOOL.0001: plan takes --write-lock at most once and nothing else.
func TestPlanArguments(t *testing.T) {
	for _, args := range [][]string{{"--write-lock", "--write-lock"}, {"--config", "debug"}, {"lock"}} {
		r := Plan(filepath.Join(milestoneDir, "clean"), args)
		if r.Outcome != "invalid_invocation" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TOOL.0001" {
			t.Errorf("plan %v: %s %+v", args, r.Outcome, r.Diagnostics)
		}
	}
}

// D22, V19: a lock that cannot be written is an internal failure with its
// own stage and fingerprint.
func TestPlanWriteLockFailure(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	dir := copyMilestone(t, "clean")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	lock := filepath.Join(dir, "build.lock.json")
	if err := os.Chmod(lock, 0o444); err != nil {
		t.Fatal(err)
	}
	r := Plan(dir, []string{"--write-lock"})
	e, ok := r.Evidence.(result.PlanEvidence)
	if r.Outcome != "internal_failure" || !ok || e.Failure == nil ||
		e.Failure.Stage != "write_lock" || e.Failure.Fingerprint != "lock-write-failed" {
		t.Fatalf("%s %+v %+v", r.Outcome, r.Evidence, r.Diagnostics)
	}
}
