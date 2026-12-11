package driver

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

const floatsDir = "testdata/conformance/floats"

// T2, T3, T7, Y5, E23-E25, I16, A19: pert build compiles float literals,
// arithmetic, comparisons, to_float and trunc_int, float elements and
// fields, and f32 and f64 across the C ABI. The harness, a C reference
// compiled with -ffp-contract=off, checks the bits of every result and
// exits zero; with an argument, assert_eq on NaN traps at its site.
func TestConformanceFloats(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS(floatsDir)); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(dir, "src", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(source, []byte("assert_eq(a, b)"))
	record := fmt.Sprintf(`pert-trap {"kind":"assert_failed","span":["app/src/rows.pert",%d,%d],"operands":["f32(0x7fc00001)","f32(0x7fc00001)"]}`+"\n",
		at, at+len("assert_eq(a, b)"))

	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			var args []string
			if config != "debug" {
				args = []string{"--config", config}
			}
			if r := Build(dir, args); r.Outcome != "built" {
				t.Fatalf("build outcome: %s (%v)", r.Outcome, r.Diagnostics)
			}
			lib := filepath.Join(dir, "build", darwinARM64, config, "libfloats.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", "-ffp-contract=off",
				filepath.Join(dir, "harness.c"), lib, "-o", exe)
			runBuildTestCommand(t, exe)
			var stdout, stderr bytes.Buffer
			cmd := exec.Command(exe, "trap")
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			exit, ok := cmd.Run().(*exec.ExitError)
			if !ok {
				t.Fatalf("trap: want SIGABRT, got %v", exit)
			}
			status := exit.Sys().(syscall.WaitStatus)
			if !status.Signaled() || status.Signal() != syscall.SIGABRT || stdout.Len() != 0 || stderr.String() != record {
				t.Errorf("trap: want SIGABRT and stderr %q, got %v, stderr %q", record, status, stderr.String())
			}
		})
	}
}
