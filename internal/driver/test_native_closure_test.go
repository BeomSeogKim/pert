package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"pert/internal/inputfs"
	"pert/internal/result"
)

// X1, X9, X10, X29: selected root tests execute with their imported
// functions, while dependency tests stay outside discovery and emission.
func TestNativeTestModuleClosure(t *testing.T) {
	const (
		reads  = "app::entry::reads"
		helper = "app::entry::helper"
		other  = "app::other::reads"
	)
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native tests require darwin/arm64")
	}
	if _, _, err := nativeSDK(); err != nil {
		t.Skip(err)
	}
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	root := t.TempDir()
	const manifest = `{"schema":"1.0","package":%q,"targets":[{"id":"aarch64-apple-darwin","min_os":"13.0"}],"toolchain":"milestone"%s}`
	for path, content := range map[string]string{
		"app/build.plan.json": fmt.Sprintf(manifest, "app", `,"dependencies":{"aaa":{"path":"../aaa"},"dep":{"path":"../dep"}}`),
		"aaa/build.plan.json": fmt.Sprintf(manifest, "aaa", ""),
		"dep/build.plan.json": fmt.Sprintf(manifest, "dep", ""),
		"app/src/entry.pert": `@test import dep::lib;
@test fn reads() {
    helper();
    assert_eq(lib::value(), 41u8);
}
@test fn helper() { assert(true); }
`,
		"app/src/other.pert": `@test import aaa::extra;
@test import dep::lib;
@test fn reads() {
    assert_eq(lib::value(), 41u8);
    assert_eq(extra::value(), 7u8);
}
`,
		"app/src/unused.pert": "fn unused() -> u8 { return 0u8; }\n",
		"aaa/src/extra.pert":  "pub fn value() -> u8 { return 7u8; }\n",
		"dep/src/lib.pert": `import dep::numbers;
pub fn value() -> u8 { return numbers::value(); }
@test fn must_not_run() { assert(false); }
`,
		"dep/src/numbers.pert": "pub fn value() -> u8 { return 41u8; }\n",
		"dep/src/unused.pert":  "fn unused() -> u8 { return 0u8; }\n",
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, file, content)
	}
	dir := filepath.Join(root, "app")
	if r := Plan(dir, []string{"--write-lock"}); r.Outcome != "resolved" {
		t.Fatalf("plan: %s %+v", r.Outcome, r.Diagnostics)
	}
	q := Query(dir, []string{"test-ids"})
	var discovered []string
	for _, row := range q.Evidence.(queryEvidence).Rows {
		id, ok := row.ID.(string)
		if !ok {
			t.Fatalf("test-ids row has no test ID: %+v", row)
		}
		discovered = append(discovered, id)
	}
	if want := []string{helper, reads, other}; q.Outcome != "answered" || !slices.Equal(discovered, want) {
		t.Fatalf("test-ids: %s %v, want %v (%+v)", q.Outcome, discovered, want, q.Diagnostics)
	}

	selectors := []string{other, reads}
	checkNative := func(t *testing.T, args, want []string) *result.Result {
		t.Helper()
		r := Test(dir, args)
		if r.Outcome != "passed" || len(r.Targets) != 1 {
			t.Fatalf("test %v: %s %+v", args, r.Outcome, r.Diagnostics)
		}
		target, ok := r.Targets[0].(result.Target)
		if !ok || target.Target != darwinARM64 {
			t.Fatalf("test %v target: %+v", args, r.Targets[0])
		}
		stages := target.Stages
		if stages.Check.Outcome != "ok" || stages.Emit.Outcome != "ok" || stages.Link.Outcome != "ok" || stages.Exec.Outcome != "ok" {
			t.Fatalf("test %v stages: %+v", args, stages)
		}
		var ids []string
		for _, item := range r.Evidence.(testEvidence).Items {
			if !item.Entered || item.Outcome != "pass" {
				t.Fatalf("test item did not enter and pass: %+v", item)
			}
			ids = append(ids, item.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("test %v ran %v, want %v", args, ids, want)
		}
		// Compare the execution evidence and emitted object across runs.
		// The stage 0 host linker can vary the executable digest.
		target.Stages.Link.Artifact = nil
		r.Targets[0] = target
		r.ElapsedMS = nil
		r.Selectors = slices.Clone(r.Selectors)
		slices.Sort(r.Selectors)
		return r
	}
	t.Run("execution", func(t *testing.T) {
		want := []string{reads, other}
		baseline := checkNative(t, selectors, want)
		for _, args := range [][]string{{reads, other}, selectors} {
			if repeated := checkNative(t, args, want); !reflect.DeepEqual(repeated, baseline) {
				t.Fatalf("test %v result changed: %+v, want %+v", args, repeated, baseline)
			}
		}
		checkNative(t, nil, discovered)
	})
	t.Run("definitions", func(t *testing.T) {
		c := checkRun{dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
			format: "unavailable", missingPins: make(map[string]bool)}
		if outcome, findings := c.run(); outcome != "satisfied" {
			t.Fatalf("check: %s %+v", outcome, findings)
		}
		c.program = c.programFor(darwinARM64)
		cases, findings := selectTests(c.plan, c.program, selectors)
		if len(cases) != 2 || len(findings) != 0 {
			t.Fatalf("selection: %+v %+v", cases, findings)
		}
		// Reverse the cases themselves since selectTests orders CLI selections.
		slices.Reverse(cases)
		run := testRun{checkRun: &c, target: c.plan.Targets[0]}
		ll, _, err := run.lowerTests(cases)
		if err != nil {
			t.Fatal(err)
		}
		var definitions []string
		for _, line := range strings.Split(ll, "\n") {
			if !strings.HasPrefix(line, "define ") {
				continue
			}
			_, name, _ := strings.Cut(line, " @")
			name, _, _ = strings.Cut(name, "(")
			if !strings.HasPrefix(name, "pert.") {
				definitions = append(definitions, strings.Trim(name, `"`))
			}
		}
		want := []string{"aaa::extra::value", "__pert_test_1", helper, "__pert_test_0", "dep::lib::value", "dep::numbers::value"}
		if !slices.Equal(definitions, want) {
			t.Fatalf("LLVM definitions: %v, want %v", definitions, want)
		}
	})
}
