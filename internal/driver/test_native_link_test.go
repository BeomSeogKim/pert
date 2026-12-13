package driver

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pert/internal/result"
)

// V13, X23: compare artifact digests only after the selected test has run.
func TestNativeDebugLinkReproducible(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native test execution requires arm64 macOS")
	}
	root := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	independent := filepath.Join(t.TempDir(), "independent-checkout")
	if err := os.CopyFS(independent, os.DirFS(root)); err != nil {
		t.Fatal(err)
	}
	const selector = "app::cases::passes"
	type artifacts struct{ object, executable string }
	build := func(label, dir string) artifacts {
		t.Helper()
		r := Test(dir, []string{"--config", "debug", selector})
		if r.Outcome != "passed" || len(r.Targets) != 1 {
			t.Fatalf("%s: outcome %s, targets %+v, diagnostics %+v", label, r.Outcome, r.Targets, r.Diagnostics)
		}
		target, ok := r.Targets[0].(result.Target)
		if !ok || target.Target != darwinARM64 {
			t.Fatalf("%s: target %+v", label, r.Targets[0])
		}
		stages := target.Stages
		if stages.Check.Outcome != "ok" || stages.Emit.Outcome != "ok" || stages.Link.Outcome != "ok" || stages.Exec.Outcome != "ok" {
			t.Fatalf("%s: stages %+v", label, stages)
		}
		ev, ok := r.Evidence.(testEvidence)
		if !ok || len(ev.Items) != 1 || ev.Items[0].ID != selector || ev.Items[0].SelectedBy != selector ||
			!ev.Items[0].Entered || ev.Items[0].Outcome != "pass" {
			t.Fatalf("%s: selected test evidence %+v", label, r.Evidence)
		}
		object, _ := stages.Emit.Artifact.(string)
		executable, _ := stages.Link.Artifact.(string)
		if !strings.HasPrefix(object, "sha256:") || !strings.HasPrefix(executable, "sha256:") {
			t.Fatalf("%s: missing artifact digests: %+v", label, stages)
		}
		t.Logf("%s: object %s, executable %s", label, object, executable)
		return artifacts{object, executable}
	}
	first := build("first", root)
	repeated := build("repeated", root)
	copied := build("independent", independent)

	// Change the selected body's code and require the resulting object and
	// executable digests to change after another successful execution.
	path := filepath.Join(independent, "src", "cases.pert")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.Replace(string(src), "1u8 + 2u8, 3u8", "4u8 + 5u8, 9u8", 1))
	changed := build("changed", independent)
	if changed.object == copied.object || changed.executable == copied.executable {
		t.Errorf("changed input kept an artifact digest: independent %+v, changed %+v", copied, changed)
	}
	if repeated.object != first.object || copied.object != first.object {
		t.Errorf("identical locked inputs emitted different objects: first %+v, repeated %+v, independent %+v", first, repeated, copied)
	}
	if repeated.executable != first.executable || copied.executable != first.executable {
		t.Errorf("identical objects linked to different executables: first %s, repeated %s, independent %s", first.executable, repeated.executable, copied.executable)
	}
}
