package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"pert/internal/result"
)

// T15, T18, S13, S15, I4, E16, E18, E20, E21: structs, while loops,
// compound assignment and the trapping integer operators, built with
// `pert build` and run from a C harness in both configurations.
func TestBuildSubsetNative(t *testing.T) {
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
	if err := os.CopyFS(dir, os.DirFS("testdata/subset")); err != nil {
		t.Fatal(err)
	}
	// The project shares the milestone toolchain and target lock.
	lock, err := os.ReadFile(filepath.Join(milestoneDir, "clean", "build.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build.lock.json"), lock, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			r := Build(dir, []string{"--config", config})
			if r.Outcome != "built" {
				t.Fatalf("build outcome: %s (%v)", r.Outcome, r.Diagnostics)
			}
			if stages := r.Targets[0].(result.Target).Stages; stages.Check.Outcome != "ok" || stages.Link.Outcome != "ok" {
				t.Fatalf("stages: %+v", stages)
			}
			// A25, E12: the trap helper imports write and abort from the system.
			if p := r.Evidence.(result.BuildEvidence).Products; len(p) != 1 || len(p[0].ExternalSymbols) != 10 ||
				!slices.Equal(p[0].NativeLibraries, []string{"System"}) || len(p[0].CompilerHelpers) != 0 {
				t.Fatalf("product records: %+v", p)
			}
			lib := filepath.Join(dir, "build", darwinARM64, config, "libsubset.a")
			harnessDir := t.TempDir()
			src, exe := filepath.Join(harnessDir, "harness.c"), filepath.Join(harnessDir, "harness")
			if err := os.WriteFile(src, []byte(subsetHarness), 0o600); err != nil {
				t.Fatal(err)
			}
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", src, lib, "-o", exe)
			runBuildTestCommand(t, exe, "ok")
			// E9, E18, E20, E16: each trap ends the process by a signal. The
			// signal itself is the trap ABI's (E12), not checked here.
			for _, mode := range []string{"div_zero", "div_min", "div_assign_zero", "rem_zero",
				"shl_width", "shl_negative", "shr_width", "shr_u_width", "neg_min", "sub_assign_underflow"} {
				err := exec.Command(exe, mode).Run()
				if exit, ok := err.(*exec.ExitError); !ok || exit.Exited() {
					t.Errorf("%s should terminate by a signal, got %v", mode, err)
				}
			}
		})
	}
}

const subsetHarness = `#include <limits.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern int32_t subset_struct(int32_t, int32_t);
extern uint32_t subset_loop(uint32_t);
extern int32_t subset_div(int32_t, int32_t);
extern int32_t subset_rem(int32_t, int32_t);
extern int32_t subset_div_assign(int32_t, int32_t);
extern int32_t subset_shl(int32_t, int32_t);
extern int32_t subset_shr(int32_t, int32_t);
extern uint32_t subset_shr_u(uint32_t, uint32_t);
extern int32_t subset_neg(int32_t);
extern uint8_t subset_bits(uint8_t, uint8_t);

static uint32_t loop_reference(uint32_t n) {
	uint32_t i = 0, total = 0;
	while (i < n) {
		i += 1;
		if (i % 3 == 0) continue;
		if (total > 1000) break;
		total += i;
	}
	uint32_t acc = total;
	acc = ((((((acc * 3 - 1) / 2) % 1000) << 4) >> 2) & 0xfff) | 0x1000;
	return acc ^ 0x3;
}

static int failures;
static void expect(const char *what, long long got, long long want) {
	if (got != want) {
		fprintf(stderr, "%s: got %lld, want %lld\n", what, got, want);
		failures++;
	}
}

int main(int argc, char **argv) {
	if (argc != 2) return 2;
	const char *mode = argv[1];
	if (strcmp(mode, "ok") == 0) {
		expect("struct", subset_struct(5, 3), 4 * 5 + 1000 + 100000);
		expect("struct negative", subset_struct(-2, -4), -3 * -2 + 1000 + 100000);
		uint32_t ns[] = {1, 3, 10, 100, 1000};
		for (unsigned k = 0; k < sizeof ns / sizeof ns[0]; k++)
			expect("loop", subset_loop(ns[k]), loop_reference(ns[k]));
		expect("loop 10", subset_loop(10), 4319);
		expect("div", subset_div(-21, 3), -7);
		expect("div truncates", subset_div(7, -2), -3);
		expect("div min by one", subset_div(INT32_MIN, 1), INT32_MIN);
		expect("rem sign", subset_rem(-7, 2), -1);
		expect("rem dividend sign", subset_rem(7, -2), 1);
		expect("rem min by minus one", subset_rem(INT32_MIN, -1), 0);
		expect("div assign", subset_div_assign(20, 6), 3);
		expect("shl", subset_shl(3, 30), (int32_t)0xC0000000u);
		expect("shl discards", subset_shl(1, 31), INT32_MIN);
		expect("shr signed", subset_shr(-16, 2), -4);
		expect("shr width minus one", subset_shr(INT32_MIN, 31), -1);
		expect("shr unsigned", subset_shr_u(0x80000000u, 31), 1);
		expect("neg", subset_neg(5), -5);
		expect("neg max", subset_neg(INT32_MAX), -INT32_MAX);
		expect("bits", subset_bits(0x5a, 0x3c), (uint8_t)((~0x5a & 0x3c) | (0x5a ^ 0x3c)));
		return failures != 0;
	}
	volatile int32_t sink = 0;
	if (strcmp(mode, "div_zero") == 0) sink = subset_div(1, 0);
	else if (strcmp(mode, "div_min") == 0) sink = subset_div(INT32_MIN, -1);
	else if (strcmp(mode, "div_assign_zero") == 0) sink = subset_div_assign(1, 0);
	else if (strcmp(mode, "rem_zero") == 0) sink = subset_rem(1, 0);
	else if (strcmp(mode, "shl_width") == 0) sink = subset_shl(1, 32);
	else if (strcmp(mode, "shl_negative") == 0) sink = subset_shl(1, -1);
	else if (strcmp(mode, "shr_width") == 0) sink = subset_shr(1, 32);
	else if (strcmp(mode, "shr_u_width") == 0) sink = (int32_t)subset_shr_u(1, 32);
	else if (strcmp(mode, "neg_min") == 0) sink = subset_neg(INT32_MIN);
	else if (strcmp(mode, "sub_assign_underflow") == 0) sink = (int32_t)subset_loop(0);
	else return 2;
	(void)sink;
	return 0;
}
`
