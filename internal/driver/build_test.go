package driver

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
)

func copyBuildMilestone(t *testing.T, name string) string {
	t.Helper()
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(milestoneDir, name))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestBuildCheckViolation(t *testing.T) {
	dir := copyBuildMilestone(t, "mutant")
	debug := Build(dir, nil)
	release := Build(dir, []string{"--config", "release"})
	if debug.Outcome != "violated" || release.Outcome != "violated" ||
		debug.Configuration != "debug" || release.Configuration != "release" {
		t.Fatalf("build outcomes/configurations: %s %v, %s %v", debug.Outcome, debug.Configuration, release.Outcome, release.Configuration)
	}
	if len(debug.Diagnostics) != 2 || len(release.Diagnostics) != 2 {
		t.Fatalf("build diagnostics: %v, %v", debug.Diagnostics, release.Diagnostics)
	}
	for i, d := range debug.Diagnostics {
		other := release.Diagnostics[i]
		if d.Code != other.Code || d.ID == other.ID {
			t.Fatalf("configuration must change the occurrence ID: %v, %v", d, other)
		}
	}
	stages := debug.Targets[0].(result.Target).Stages
	if stages.Check.Outcome != "failed" || stages.Emit.Reason != "stage_not_reached" || stages.Link.Reason != "stage_not_reached" {
		t.Fatalf("build stages: %+v", stages)
	}
	if _, err := os.Stat(filepath.Join(dir, "build")); !os.IsNotExist(err) {
		t.Fatalf("check violation created a build directory: %v", err)
	}
}

func TestBuildRuleFixtureViolationUsesCheckEvidence(t *testing.T) {
	dir := copyBuildMilestone(t, "clean")
	pass := filepath.Join(dir, "fixtures", "hot", "pass", "src", "codec", "hot.pert")
	if err := os.WriteFile(pass, []byte("pub fn decode() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config", "release"}
	checked, built := Check(dir, args...), Build(dir, args)
	if built.Outcome != "violated" || !built.End.Complete {
		t.Fatalf("fixture build outcome: %s, end: %+v", built.Outcome, built.End)
	}
	assertBuildCheckIdentities(t, checked, built)
	if len(checked.Diagnostics) != 1 || len(built.Diagnostics) != 1 ||
		built.Diagnostics[0].Code != "RULE.0006" || built.Diagnostics[0].ID != checked.Diagnostics[0].ID {
		t.Fatalf("fixture diagnostics differ: check %v, build %v", checked.Diagnostics, built.Diagnostics)
	}
	stages := built.Targets[0].(result.Target).Stages
	if stages.Check.Outcome != "failed" || stages.Emit.Reason != "stage_not_reached" || stages.Link.Reason != "stage_not_reached" {
		t.Fatalf("fixture build stages: %+v", stages)
	}
	if _, err := os.Stat(filepath.Join(dir, "build")); !os.IsNotExist(err) {
		t.Fatalf("fixture violation created a build directory: %v", err)
	}
}

func assertBuildCheckIdentities(t *testing.T, checked, built *result.Result) {
	t.Helper()
	for _, pair := range [][2]any{{checked.PlanID, built.PlanID}, {checked.InputHash, built.InputHash},
		{checked.RuleSet, built.RuleSet}, {checked.Toolchain, built.Toolchain}} {
		want, ok := pair[0].(string)
		if !ok || !strings.HasPrefix(want, "sha256:") || pair[1] != want {
			t.Fatalf("check and build digest: %v, %v", pair[0], pair[1])
		}
	}
	if p, ok := built.Policy.(result.Policy); !ok || p.Identity != checked.RuleSet {
		t.Fatalf("build policy: %+v, check rule set: %v", built.Policy, checked.RuleSet)
	}
}

func TestBuildMissingXcrun(t *testing.T) {
	dir := copyBuildMilestone(t, "clean")
	t.Setenv("PATH", t.TempDir())
	r := Build(dir, nil)
	if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TARGET.0004" {
		t.Fatalf("build outcome and diagnostics: %s %v", r.Outcome, r.Diagnostics)
	}
	assertBuildCheckIdentities(t, Check(dir), r)
	stages := r.Targets[0].(result.Target).Stages
	if stages.Check.Outcome != "ok" || stages.Emit.Reason != "missing_prerequisite" || stages.Link.Reason != "stage_not_reached" {
		t.Fatalf("build stages: %+v", stages)
	}
}

func TestBuildMilestoneNative(t *testing.T) {
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	const archive = "build/" + darwinARM64 + "/debug/librecord.a"
	readArchive := func(dir string, r *result.Result) []byte {
		t.Helper()
		if r.Outcome != "built" {
			t.Fatalf("build outcome: %s (%v)", r.Outcome, r.Diagnostics)
		}
		row := r.Targets[0].(result.Target)
		data, err := os.ReadFile(filepath.Join(dir, archive))
		if err != nil {
			t.Fatal(err)
		}
		stages := row.Stages
		if r.Configuration != "debug" || row.Product != "record" || stages.Check.Outcome != "ok" ||
			stages.Emit.Outcome != "ok" || stages.Link.Outcome != "ok" || stages.Link.Artifact != plan.FileDigest(data) ||
			stages.Exec.Outcome != "not_requested" {
			t.Fatalf("build configuration and target: %v %+v", r.Configuration, row)
		}
		// A25, V31: one product record, with the link digest.
		products := r.Evidence.(result.BuildEvidence).Products
		if len(products) != 1 || !reflect.DeepEqual(products[0], result.Product{
			Target: darwinARM64, Product: "record", Path: archive, Digest: plan.FileDigest(data), ABI: "darwin",
			ExternalSymbols: []string{"record_decode"}, NativeLibraries: []string{}, CompilerHelpers: []string{},
		}) {
			t.Fatalf("product records: %+v", products)
		}
		var text bytes.Buffer
		if err := r.WriteText(&text); err != nil || !strings.Contains(text.String(), "\nproduct\ttarget=") {
			t.Fatalf("text product record: %v\n%s", err, text.String())
		}
		return data
	}
	dir := copyBuildMilestone(t, "clean")
	first := readArchive(dir, Build(dir, nil))
	if second := readArchive(dir, Build(dir, nil)); !bytes.Equal(first, second) {
		t.Fatal("rebuilding changed the archive bytes")
	}
	other := copyBuildMilestone(t, "clean")
	if second := readArchive(other, Build(other, nil)); !bytes.Equal(first, second) {
		t.Fatal("building from a different root changed the archive bytes")
	}

	release := Build(dir, []string{"--config", "release"})
	if _, err := os.Stat(filepath.Join(dir, "build", darwinARM64, "release", "librecord.a")); release.Outcome != "built" || err != nil {
		t.Fatalf("release build: %s (%v), %v", release.Outcome, release.Diagnostics, err)
	}
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			lib := filepath.Join(dir, "build", darwinARM64, config, "librecord.a")
			output := runBuildTestCommand(t, xcrun, "nm", "-gU", lib)
			var names []string
			for _, line := range strings.Split(output, "\n") {
				fields := strings.Fields(line)
				if len(fields) == 3 && fields[1] == "T" {
					names = append(names, fields[2])
				}
			}
			if len(names) != 1 || names[0] != "_record_decode" {
				t.Fatalf("external text symbols: %v\n%s", names, output)
			}

			harnessDir := t.TempDir()
			src, exe := filepath.Join(harnessDir, "harness.c"), filepath.Join(harnessDir, "harness")
			if err := os.WriteFile(src, []byte(buildDecoderHarness), 0o600); err != nil {
				t.Fatal(err)
			}
			runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", src, lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
	t.Run("publish failure", func(t *testing.T) {
		path := filepath.Join(other, archive)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		r := Build(other, nil)
		stages := r.Targets[0].(result.Target).Stages
		if r.Outcome != "build_failed" || stages.Emit.Outcome != "ok" || stages.Link.Outcome != "failed" ||
			stages.Exec.Reason != "stage_not_reached" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TARGET.0007" {
			t.Fatalf("build outcome, stages and diagnostics: %s %+v %v", r.Outcome, stages, r.Diagnostics)
		}
		var b bytes.Buffer
		if err := r.WriteJSON(&b); err != nil || strings.Contains(b.String(), `"products"`) {
			t.Fatalf("a failed link has no product record (V31): %v\n%s", err, b.String())
		}
	})
}

func runBuildTestCommand(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v\n%s", cmd.Args, err, output)
	}
	return string(output)
}

const buildDecoderHarness = `#include <stddef.h>
#include <stdint.h>

extern uint8_t record_decode(const uint8_t *, size_t, uint32_t,
                             const uint8_t **, size_t *);

static int check(const uint8_t *src, size_t size, uint8_t expected) {
    const uint8_t sentinel = 0;
    const uint8_t *out = &sentinel;
    size_t out_len = 99;
    if (record_decode(src, size, 10, &out, &out_len) != expected)
        return 1;
    if (expected == 0)
        return out != src + 4 || out_len != 2;
    return out != &sentinel || out_len != 99;
}

int main(void) {
    const uint8_t valid[] = {0, 0, 0, 2, 'h', 'i'};
    const uint8_t past_end[] = {0, 0, 0, 9, 'h', 'i'};
    const uint8_t oversized[] = {0, 0, 0, 20};
    const uint8_t short_length[] = {0, 0};
    return check(valid, sizeof valid, 0) || check(past_end, sizeof past_end, 1) ||
           check(oversized, sizeof oversized, 2) ||
           check(short_length, sizeof short_length, 1) || check(NULL, 0, 1);
}
`
