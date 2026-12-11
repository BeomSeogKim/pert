package driver

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
)

const examplesDir = "../../examples"

// exampleStdout is what `pert run` of an example's executable prints.
var exampleStdout = map[string]string{"wordcount": "4\n"}

// Every package under examples/ is formatted, writes its lock, checks and
// passes its own tests natively (debug). A package with a harness.c is
// also built, linked with the harness and run, so that its exports are
// called from C. A package with an executable product is run and its
// standard output is compared with exampleStdout; one with benchmarks is
// benched once. A subdirectory alt/ is a second implementation of the
// same benchmarks: it is checked, tested and, when PERT_TEST_BENCH=1,
// compared with its parent. The examples cannot rot: a change to the
// language or to the checker that breaks one fails here.
func TestExamples(t *testing.T) {
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	entries, err := os.ReadDir(examplesDir)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		found++
		name := entry.Name()
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.CopyFS(dir, os.DirFS(filepath.Join(examplesDir, name))); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
				t.Errorf("an example has a README.md: %v", err)
			}
			if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
				t.Fatalf("plan outcome %s: %v", r.Outcome, r.Diagnostics)
			}
			if r := Fmt(dir, []string{"--check"}); r.Outcome != "canonical" {
				t.Errorf("fmt --check outcome %s: %v", r.Outcome, r.Diagnostics)
			}
			if r := Check(dir); r.Outcome != "satisfied" {
				t.Fatalf("check outcome %s: %v", r.Outcome, r.Diagnostics)
			}
			if r := Test(dir, nil); r.Outcome != "passed" {
				t.Fatalf("test outcome %s: %v", r.Outcome, r.Diagnostics)
			}
			exampleExecution(t, dir, name)
			harness := filepath.Join(dir, "harness.c")
			if _, err := os.Stat(harness); err != nil {
				return
			}
			if r := Build(dir, nil); r.Outcome != "built" {
				t.Fatalf("build outcome %s: %v", r.Outcome, r.Diagnostics)
			}
			lib := filepath.Join(dir, "build", darwinARM64, "debug", "lib"+name+".a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", harness, lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
	if found < 5 {
		t.Errorf("found %d example packages under %s, want at least 5", found, examplesDir)
	}
}

// exampleExecution runs the executable product and the benchmarks of an
// example, where it declares any (X12, C19, C20).
func exampleExecution(t *testing.T, dir, name string) {
	raw, err := os.ReadFile(filepath.Join(dir, "build.plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	var declared struct {
		Products []struct {
			Kind string `json:"kind"`
		} `json:"products"`
		Benchmarks []json.RawMessage `json:"benchmarks"`
	}
	if err := json.Unmarshal(raw, &declared); err != nil {
		t.Fatal(err)
	}
	for _, product := range declared.Products {
		if product.Kind != "executable" {
			continue
		}
		r := Run(dir, nil)
		if r.Outcome != "exited_zero" {
			t.Fatalf("run outcome %s: %v", r.Outcome, r.Diagnostics)
		}
		want := exampleStdout[name]
		got := r.Evidence.(result.RunEvidence).Run.Stdout
		if got != (testStream{Digest: plan.FileDigest([]byte(want)), Bytes: len(want)}) {
			t.Errorf("run stdout %+v, want %q", got, want)
		}
	}
	if len(declared.Benchmarks) == 0 {
		return
	}
	if r := Bench(dir, nil); r.Outcome != "measured" {
		t.Fatalf("bench outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	alt := filepath.Join(dir, "alt")
	if _, err := os.Stat(alt); err != nil {
		return
	}
	if r := Plan(alt, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("alt plan outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	if r := Fmt(alt, []string{"--check"}); r.Outcome != "canonical" {
		t.Errorf("alt fmt --check outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	if r := Test(alt, nil); r.Outcome != "passed" {
		t.Fatalf("alt test outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	if os.Getenv("PERT_TEST_BENCH") != "1" {
		t.Log("set PERT_TEST_BENCH=1 to compare the two implementations")
		return
	}
	// The verdict depends on the machine; only the protocol must hold.
	switch r := Bench(dir, []string{"--against", alt}); r.Outcome {
	case "compared", "inconclusive":
	default:
		t.Fatalf("bench --against outcome %s: %v", r.Outcome, r.Diagnostics)
	}
}
