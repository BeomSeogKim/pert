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

const cABIFormsDir = "testdata/conformance/c-abi-forms"

// T150 (T133 #7), A19, A23, T16, Y11, G11: the C forms beyond the c-abi
// fixture cross the boundary both ways: extended small integers,
// pointer-width integers, a four-float HFA, a five-float struct passed
// indirectly, a mixed float struct, a one-byte struct, a struct holding
// an array of structs, a callback pointer returned from C and a callback
// taking and returning structs. Every extern matches its pinned signature
// (G11); the C harness checks each value and exits zero.
func TestConformanceCABIForms(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS(cABIFormsDir)); err != nil {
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
			lib := filepath.Join(dir, "build", darwinARM64, config, "libcabiforms.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-Wall", "-Werror", "-target", "arm64-apple-macosx13.0",
				filepath.Join(dir, "harness.c"), lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
}
