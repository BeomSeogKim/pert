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

const intrinsicsDir = "testdata/conformance/intrinsics"

// Chapter 09: pert build compiles the scalar rows and the sequence rows
// without allocation. The C harness checks their edge values and exits
// zero; with an argument it reaches one of the two unreachable calls, which
// traps at its own site (E10-E12, B10).
func TestConformanceIntrinsics(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS(intrinsicsDir)); err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(dir, "src", "rows.pert"))
	if err != nil {
		t.Fatal(err)
	}
	fn := bytes.Index(source, []byte("fn unreachable_at("))
	first := fn + bytes.Index(source[fn:], []byte("unreachable()"))
	second := first + 1 + bytes.Index(source[first+1:], []byte("unreachable()"))
	record := func(at int) string {
		return fmt.Sprintf(`pert-trap {"kind":"unreachable_executed","span":["app/src/rows.pert",%d,%d]}`+"\n", at, at+len("unreachable()"))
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
			lib := filepath.Join(dir, "build", darwinARM64, config, "libintrinsics.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0",
				filepath.Join(dir, "harness.c"), lib, "-o", exe)
			runBuildTestCommand(t, exe)
			for arg, at := range map[string]int{"trap": first, "trap-arm": second} {
				var stdout, stderr bytes.Buffer
				cmd := exec.Command(exe, arg)
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				exit, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatalf("%s: want SIGABRT, got %v", arg, err)
				}
				status := exit.Sys().(syscall.WaitStatus)
				if !status.Signaled() || status.Signal() != syscall.SIGABRT || stdout.Len() != 0 || stderr.String() != record(at) {
					t.Errorf("%s: want SIGABRT and stderr %q, got %v, stderr %q", arg, record(at), status, stderr.String())
				}
			}
		})
	}
}
