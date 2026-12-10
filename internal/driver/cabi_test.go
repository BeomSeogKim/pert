package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const cABIDir = "testdata/conformance/c-abi"

// T16, T17, A19, A23, Y11: pert build compiles @repr(C) structs passed by
// value in every AAPCS64 class (coerced, homogeneous float, indirect and
// sret) and by pointer, layout queries and C callback pointers. The C
// harness calls the exports, provides the foreign functions and
// callbacks, compares sizeof, _Alignof and offsetof, and exits zero.
func TestConformanceCABI(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS(cABIDir)); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			var args []string
			if config != "debug" {
				args = []string{"--config", config}
			}
			r := Build(dir, args)
			if r.Outcome != "built" {
				t.Fatalf("build outcome: %s (%v)", r.Outcome, r.Diagnostics)
			}
			lib := filepath.Join(dir, "build", darwinARM64, config, "libcabi.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-Wall", "-Werror", "-target", "arm64-apple-macosx13.0",
				filepath.Join(dir, "harness.c"), lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
}
