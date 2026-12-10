package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"pert/internal/result"
)

const checkOnlyPlan = `{
  "schema": "1.0",
  "package": "app",
  "source_root": "src",
  "products": [{ "kind": "static_library", "name": "pick", "entry": "app::a" }],
  "targets": [
    { "id": "aarch64-apple-darwin", "min_os": "13.0" },
    { "id": "x86_64-unknown-linux-gnu" }
  ],
  "toolchain": "test"
}
`

const checkOnlySource = `@export("pick_os") pub fn pick() -> u8 {
    if target::os == target::Os::Macos {
        return 1;
    }
    return 2;
}

@test
fn picks_macos() {
    assert_eq(pick(), 1);
}
`

const checkOnlyHarness = `#include <stdint.h>
uint8_t pick_os(void);
int main(void) { return pick_os() == 1 ? 0 : 1; }
`

// G3, G8, G14, G27, V13: a package that declares a check target besides
// arm64 macOS is checked on both, built and tested on macOS alone, and
// its target constants take the macOS values there.
func TestCheckOnlyTarget(t *testing.T) {
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	tc := fixtureToolchain(t)
	dir := packageCopy(t, "ok", func(name, content string) string {
		switch name {
		case "build.plan.json":
			return checkOnlyPlan
		case "src/a.pert":
			return checkOnlySource
		}
		return content
	})
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	stages := func(r *result.Result) map[string]result.Target {
		out := make(map[string]result.Target)
		for _, target := range r.Targets {
			out[target.(result.Target).Target] = target.(result.Target)
		}
		return out
	}
	notRequested := result.Stage{Outcome: "not_requested", Artifact: unavailable("not_requested")}

	check := Check(dir)
	if checked := stages(check); check.Outcome != "satisfied" ||
		checked[arm].Stages.Check.Outcome != "ok" || checked[linux].Stages.Check.Outcome != "ok" {
		t.Fatalf("check: %s %+v %v", check.Outcome, check.Targets, check.Diagnostics)
	}

	build := Build(dir, nil)
	built := stages(build)
	if build.Outcome != "built" || len(build.Diagnostics) != 0 ||
		built[arm].Stages.Emit.Outcome != "ok" || built[arm].Stages.Link.Outcome != "ok" {
		t.Fatalf("build: %s %+v %v", build.Outcome, build.Targets, build.Diagnostics)
	}
	if l := built[linux]; l.Stages.Check.Outcome != "ok" || l.Stages.Emit != notRequested ||
		l.Stages.Link != notRequested || l.Stages.Exec != notRequested || l.Build != unavailable("not_requested") {
		t.Fatalf("check target: %+v", l)
	}
	products := build.Evidence.(result.BuildEvidence).Products
	if len(products) != 1 || products[0].Target != arm {
		t.Fatalf("products: %+v", products)
	}
	if _, err := os.Stat(filepath.Join(dir, "build", linux)); !os.IsNotExist(err) {
		t.Fatalf("a check target has build output: %v", err)
	}
	harness := t.TempDir()
	src, exe := filepath.Join(harness, "harness.c"), filepath.Join(harness, "harness")
	writeFile(t, src, checkOnlyHarness)
	runBuildTestCommand(t, xcrun, "clang", "-target", "arm64-apple-macosx13.0", src,
		filepath.Join(dir, products[0].Path), "-o", exe)
	runBuildTestCommand(t, exe)

	// X10, G14: the test passes on macOS; without a runner the Linux item
	// is unavailable, so the suite is incomplete.
	test := Test(dir, nil)
	tested := stages(test)
	items := test.Evidence.(testEvidence).Items
	if test.Outcome != "incomplete" || len(items) != 2 ||
		items[0].Target != arm || items[0].Outcome != "pass" || !items[0].Entered ||
		items[1].Target != linux || items[1].Outcome != "unavailable" ||
		tested[arm].Stages.Exec.Outcome != "ok" || tested[linux].Stages.Exec.Reason != "no_runner" {
		t.Fatalf("test: %s %+v %+v %v", test.Outcome, test.Targets, items, test.Diagnostics)
	}
}
