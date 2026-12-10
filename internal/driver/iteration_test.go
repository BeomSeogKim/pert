package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const iterationDir = "testdata/conformance/iteration"

// S14, S15, T14, K7, K8, B7: pert build compiles the view, array, slice and
// range loops with break and continue, and the text rows; the C harness
// checks their results and exits zero.
func TestConformanceIteration(t *testing.T) {
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(iterationDir)); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			var args []string
			if config != "debug" {
				args = []string{"--config", config}
			}
			if r := Build(dir, args); r.Outcome != "built" {
				t.Fatalf("build outcome: %s (%v)", r.Outcome, r.Diagnostics)
			}
			lib := filepath.Join(dir, "build", darwinARM64, config, "libiteration.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0",
				filepath.Join(dir, "harness.c"), lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
}
