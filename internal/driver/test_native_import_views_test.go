package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pert/internal/inputfs"
	"pert/internal/result"
)

// X1, X26, X29: a root test can import an ordinary dependency module through
// a test-only edge, but the dependency's own test-only edges are excluded.
func TestNativeImportPackageViews(t *testing.T) {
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

	const manifest = `{"schema":"1.0","package":%q,"targets":[{"id":"aarch64-apple-darwin","min_os":"13.0"}],"toolchain":"milestone"%s}`
	const lib = `import b::numbers;
pub fn value() -> u8 { return numbers::value(); }
`
	const edge = `@test import b::fixtures;
@test fn own() { assert_eq(fixtures::marker(), 9u8); }
`
	controlObjects := make(map[string]string)
	for _, fixture := range []struct{ name, extra string }{
		{"control", ""},
		{"dependency_test_import", edge},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := t.TempDir()
			for path, content := range map[string]string{
				"app/build.plan.json": fmt.Sprintf(manifest, "app", `,"dependencies":{"b":{"path":"../b"}}`),
				"b/build.plan.json":   fmt.Sprintf(manifest, "b", ""),
				"app/src/entry.pert": `@test import b::lib;
@test fn alone() { assert(true); }
@test fn reads() { assert_eq(lib::value(), 42u8); }
`,
				"b/src/lib.pert":     lib + fixture.extra,
				"b/src/numbers.pert": "pub fn value() -> u8 { return 42u8; }\n",
				"b/src/fixtures.pert": `@unsafe_call("The host provides r37_absent.")
@authority(none)
@assume_abi("The host declares r37_absent as void(uint8_t).")
extern(C, "r37_absent") fn absent(event: u8);
@trusted("Only b's own test calls the host.")
pub fn marker() -> u8 { absent(1u8); return 9u8; }
`,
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
			c := checkRun{dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
				format: "unavailable", missingPins: make(map[string]bool)}
			if outcome, findings := c.run(); outcome != "satisfied" {
				t.Fatalf("check: %s %+v", outcome, findings)
			}
			c.program = c.programFor(darwinARM64)
			for _, name := range []string{"reads", "alone"} {
				t.Run(name, func(t *testing.T) {
					id := "app::entry::" + name
					args := []string{id}
					cases, findings := selectTests(c.plan, c.program, args)
					if len(cases) != 1 || len(findings) != 0 {
						t.Fatalf("selection: %+v %+v", cases, findings)
					}
					run := testRun{checkRun: &c, target: c.plan.Targets[0]}
					ll, _, err := run.lowerTests(cases)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(ll, `@"b::fixtures::`) || strings.Contains(ll, "r37_absent") {
						t.Error("dependency test-only module entered the LLVM unit")
					}
					for _, symbol := range []string{"b::lib::value", "b::numbers::value"} {
						if !strings.Contains(ll, `define internal i8 @"`+symbol+`"(`) {
							t.Errorf("LLVM unit lacks definition of %s", symbol)
						}
					}

					r := Test(dir, args)
					if r.Outcome != "passed" || len(r.Targets) != 1 {
						t.Fatalf("test: %s %+v", r.Outcome, r.Diagnostics)
					}
					items := r.Evidence.(testEvidence).Items
					if len(items) != 1 || items[0].ID != id || !items[0].Entered || items[0].Outcome != "pass" {
						t.Fatalf("selected item must enter and pass: %+v", items)
					}
					stages := r.Targets[0].(result.Target).Stages
					if stages.Check.Outcome != "ok" || stages.Emit.Outcome != "ok" || stages.Link.Outcome != "ok" || stages.Exec.Outcome != "ok" {
						t.Fatalf("native stages: %+v", stages)
					}
					object, ok := stages.Emit.Artifact.(string)
					if !ok || !strings.HasPrefix(object, "sha256:") {
						t.Fatalf("missing emitted object digest: %+v", stages.Emit)
					}
					t.Logf("%s entered and passed, object %s, executable %v", id, object, stages.Link.Artifact)
					if fixture.name == "control" {
						controlObjects[id] = object
					} else if object != controlObjects[id] {
						t.Errorf("emitted object %s differs from control %s", object, controlObjects[id])
					}
				})
			}
		})
	}
}
