package driver

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const overflowDir = "testdata/conformance/overflow"

// E16: checked +, - and * trap instead of wrapping. The test builds the
// package, links a C harness and runs each case in a child process: an
// in-range case prints the exact result and exits zero, an overflowing case
// prints nothing on standard output, writes the trap record of its operation
// on standard error and ends by SIGABRT (E11, E12, B10).
func TestConformanceOverflow(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS(overflowDir)); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		op   string
		args []string
		want string // empty: the operation must trap
	}{
		{"add_u32", []string{"1", "2"}, "3"},
		{"add_u32", []string{"4294967294", "1"}, "4294967295"},
		{"add_u32", []string{"4294967295", "0"}, "4294967295"},
		{"add_u32", []string{"4294967295", "1"}, ""},
		{"add_u32", []string{"4294967295", "4294967295"}, ""},
		{"sub_u32", []string{"5", "5"}, "0"},
		{"sub_u32", []string{"0", "1"}, ""},
		{"mul_u8", []string{"15", "17"}, "255"},
		{"mul_u8", []string{"0", "255"}, "0"},
		{"mul_u8", []string{"16", "16"}, ""},
		{"mul_u8", []string{"255", "255"}, ""},
		{"add_i32", []string{"2147483646", "1"}, "2147483647"},
		{"add_i32", []string{"-2147483648", "0"}, "-2147483648"},
		{"add_i32", []string{"2147483647", "1"}, ""},
		{"add_i32", []string{"-2147483648", "-1"}, ""},
		{"neg_i32", []string{"2147483647"}, "-2147483647"},
		{"neg_i32", []string{"0"}, "0"},
		{"neg_i32", []string{"-2147483648"}, ""},
		{"mul_i64", []string{"3037000499", "3037000499"}, "9223372030926249001"},
		{"mul_i64", []string{"3037000500", "3037000500"}, ""},
		{"mul_i64", []string{"-9223372036854775808", "-1"}, ""},
	}

	source, err := os.ReadFile(filepath.Join(overflowDir, "src", "arith.pert"))
	if err != nil {
		t.Fatal(err)
	}
	// The trap site of each operation is its only arithmetic expression.
	expressions := map[string]string{"add_u32": "a + b", "sub_u32": "a - b", "mul_u8": "a * b",
		"add_i32": "a + b", "neg_i32": "0 - a", "mul_i64": "a * b"}
	record := func(op string) string {
		fn := bytes.Index(source, []byte("fn "+op+"("))
		at := fn + bytes.Index(source[fn:], []byte(expressions[op]))
		return fmt.Sprintf(`pert-trap {"kind":"integer_overflow","span":["app/src/arith.pert",%d,%d]}`+"\n", at, at+len(expressions[op]))
	}

	harnessDir := t.TempDir()
	src := filepath.Join(harnessDir, "harness.c")
	if err := os.WriteFile(src, []byte(overflowHarness), 0o600); err != nil {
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
			lib := filepath.Join(dir, "build", darwinARM64, config, "liboverflow.a")
			exe := filepath.Join(harnessDir, "harness-"+config)
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", src, lib, "-o", exe)
			for _, c := range cases {
				name := c.op + "(" + strings.Join(c.args, ",") + ")"
				var stdout, stderr bytes.Buffer
				cmd := exec.Command(exe, append([]string{c.op}, c.args...)...)
				cmd.Stdout, cmd.Stderr = &stdout, &stderr
				err := cmd.Run()
				out := stdout.String()
				if c.want != "" {
					if err != nil || strings.TrimSpace(out) != c.want || stderr.Len() != 0 {
						t.Errorf("%s: want %s, got %q, stderr %q (%v)", name, c.want, out, stderr.String(), err)
					}
					continue
				}
				if err == nil {
					t.Errorf("%s: wrapped to %q instead of trapping", name, out)
					continue
				}
				exit, ok := err.(*exec.ExitError)
				if !ok {
					t.Errorf("%s: %v", name, err)
					continue
				}
				// E12: SIGABRT exactly; an ordinary exit status or another
				// signal never passes. E11: the record names kind and span.
				status := exit.Sys().(syscall.WaitStatus)
				want := record(c.op)
				if !status.Signaled() || status.Signal() != syscall.SIGABRT || out != "" || stderr.String() != want {
					t.Errorf("%s: want SIGABRT, no output and stderr %q, got %v, %q, stderr %q", name, want, status, out, stderr.String())
				}
			}
		})
	}
}

// Keep the harness total: argument errors exit 2, and an unknown operation
// exits 3, so neither is mistaken for a trap.
const overflowHarness = `#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

extern uint32_t add_u32(uint32_t, uint32_t);
extern uint32_t sub_u32(uint32_t, uint32_t);
extern uint8_t mul_u8(uint8_t, uint8_t);
extern int32_t add_i32(int32_t, int32_t);
extern int32_t neg_i32(int32_t);
extern int64_t mul_i64(int64_t, int64_t);

int main(int argc, char **argv) {
    if (argc < 3) return 2;
    const char *op = argv[1];
    long long a = strtoll(argv[2], NULL, 10);
    long long b = argc > 3 ? strtoll(argv[3], NULL, 10) : 0;
    if (!strcmp(op, "add_u32")) printf("%u\n", add_u32((uint32_t)a, (uint32_t)b));
    else if (!strcmp(op, "sub_u32")) printf("%u\n", sub_u32((uint32_t)a, (uint32_t)b));
    else if (!strcmp(op, "mul_u8")) printf("%u\n", mul_u8((uint8_t)a, (uint8_t)b));
    else if (!strcmp(op, "add_i32")) printf("%d\n", add_i32((int32_t)a, (int32_t)b));
    else if (!strcmp(op, "neg_i32")) printf("%d\n", neg_i32((int32_t)a));
    else if (!strcmp(op, "mul_i64")) printf("%lld\n", (long long)mul_i64(a, b));
    else return 3;
    return 0;
}
`
