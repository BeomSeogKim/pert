package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const examplesDir = "../../examples"

// Every package under examples/ is formatted, writes its lock, checks and
// passes its own tests natively (debug). A package with a harness.c is
// also built, linked with the harness and run, so that its exports are
// called from C. The examples cannot rot: a change to the language or to
// the checker that breaks one fails here.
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
