package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/source"
	"pert/internal/targetfile"
)

func TestDependencyIdentityVerification(t *testing.T) {
	f, leafDir := newIndependentBindingFixture(t)
	const linux = "x86_64-unknown-linux-gnu"
	addTarget := func(dir string) []byte {
		t.Helper()
		path := filepath.Join(dir, "build.plan.json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Replace(string(data), `{"id":"`+pinTarget+`"}]`,
			`{"id":"`+pinTarget+`"},{"id":"`+linux+`"}]`, 1)
		if text == string(data) {
			t.Fatalf("no target to extend in %s", path)
		}
		write(t, path, text)
		return []byte(text)
	}
	root, ds := plan.Parse(&source.File{Path: "app/build.plan.json", Bytes: addTarget(f.dir)})
	if root == nil || len(ds) != 0 || len(root.Targets) != 2 {
		t.Fatalf("parse full root plan: %v", ds)
	}
	addTarget(filepath.Join(f.dir, f.deps["lib"].Path))
	addTarget(leafDir)
	linuxDescriptor, err := json.Marshal(targetfile.Default(linux))
	if err != nil {
		t.Fatal(err)
	}
	linuxPath := filepath.Join(f.tc.Root, "targets", linux, "descriptor.json")
	write(t, linuxPath, string(linuxDescriptor))

	alias := filepath.Join(t.TempDir(), "app-alias")
	if err := os.Symlink(f.dir, alias); err != nil {
		t.Fatal(err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(t *testing.T) plan.GraphEvidence {
		t.Helper()
		g := plan.ResolveGraphEvidence(root, alias, plan.GraphPins)
		if g.RootDir != canonicalRoot || g.Outcome != "" || len(g.Diagnostics) != 0 ||
			len(g.Unresolved) != 0 || len(g.Conflicts) != 0 {
			t.Fatalf("expected a clean, closed graph rooted at %s: %+v", canonicalRoot, g)
		}
		return g
	}
	initial := resolve(t)
	initialDeps := identityPinDependencies(t, initial)
	data, err := WriteLockWithDependencies(root, f.tc, initial.RootDir, initialDeps)
	if err != nil {
		t.Fatal(err)
	}
	// The second target still needs an inventory row. Only the selected target
	// needs to match its descriptor pin during this call.
	write(t, linuxPath, "changed unselected descriptor")

	leafPath := quote(initialDeps["leaf"].Path)
	for _, test := range []struct {
		name, from, to                           string
		legacy, inventory, pathOutcome, pathCode string
		failTree                                 bool
	}{
		{name: "same spelling"},
		{name: "alternate spelling", from: leafPath, to: `"vendor/leaf"`, legacy: "PLAN.0018"},
		{name: "toolchain inventory", from: `"milestone":`, to: `"other":`, inventory: "PLAN.0018 PLAN.0018"},
		{name: "compiler key", from: `"compiler":`, to: `"other":`, inventory: "PLAN.0018"},
		{name: "unselected target inventory", from: quote(linux) + `:`, to: `"x86_64-pc-windows-msvc":`, inventory: "PLAN.0018 PLAN.0018"},
		{name: "transitive dependency inventory", from: `"leaf":`, to: `"other":`, inventory: "PLAN.0018 PLAN.0018"},
		{name: "transitive binding inventory", from: `"leaf/os/sys.bindings":`, to: `"leaf/os/extra.bindings":`, inventory: "PLAN.0018 PLAN.0018"},
		{name: "missing directory", from: leafPath, to: `"vendor/missing"`, pathOutcome: "missing_prerequisite", pathCode: "PLAN.0020"},
		{name: "different directory identity", from: leafPath, to: `"../lib"`, pathOutcome: "invalid_invocation", pathCode: "PLAN.0018"},
		{name: "failed tree retains readable binding check", from: leafPath, to: `"vendor/leaf"`, legacy: "PLAN.0018", failTree: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := string(data)
			if test.from != "" {
				if strings.Count(text, test.from) != 1 || test.from == test.to {
					t.Fatalf("expected a single lock edit from %s to %s", test.from, test.to)
				}
				text = strings.Replace(text, test.from, test.to, 1)
			}
			lock, ds := plan.ParseLockForOperation(&source.File{Path: "app/build.lock.json", Bytes: []byte(text)})
			if lock == nil || len(ds) != 0 {
				t.Fatalf("parse operational lock: %v", ds)
			}
			changedBinding := pinBinding("changed_call")
			if test.failTree {
				changed := filepath.Join(leafDir, "os/sys.bindings")
				missing := filepath.Join(leafDir, "os/other.bindings")
				t.Cleanup(func() {
					write(t, changed, pinBinding("leaf_call"))
					write(t, missing, pinBinding("other_call"))
				})
				write(t, changed, changedBinding)
				if err := os.Remove(missing); err != nil {
					t.Fatal(err)
				}
			}
			g := resolve(t)
			if ds := plan.CheckLockInventory(lock, g); pinCodes(ds) != test.inventory {
				t.Fatalf("full lock inventory: %v, want %q", ds, test.inventory)
			}
			if test.inventory != "" {
				return
			}
			outcome, ds := plan.CheckDependencyLockPaths(lock, g)
			if outcome != test.pathOutcome || pinCodes(ds) != test.pathCode {
				t.Fatalf("dependency paths: %s %v, want %q with %q", outcome, ds, test.pathOutcome, test.pathCode)
			}
			if outcome != "" {
				if !strings.Contains(ds[0].Msg, `dependency "leaf"`) {
					t.Fatalf("expected a finding for the transitive dependency: %v", ds)
				}
				return
			}
			deps := identityPinDependencies(t, g)
			if ds := CheckLockWithDependencies(root, lock, deps); pinCodes(ds) != test.legacy {
				t.Fatalf("legacy lexical adapter: %v, want %q", ds, test.legacy)
			}
			selected := *root
			selected.Targets = root.Targets[:1]
			in, ds := VerifyTargetWithDependencies(&selected, lock, f.tc, g.RootDir, deps)
			if test.failTree {
				wantMismatch := `the binding file "leaf/os/sys.bindings" has digest ` +
					plan.FileDigest([]byte(changedBinding)) + ", the lock pins " + lock.Bindings["leaf/os/sys.bindings"] + " (J17)"
				if !reflect.DeepEqual(in, TargetInputs{}) || pinCodes(ds) != "PLAN.0020 PLAN.0021" ||
					!strings.Contains(ds[0].Msg, `binding "leaf/os/other.bindings"`) ||
					ds[1].Msg != wantMismatch {
					t.Fatalf("expected acquisition and independent binding diagnostics: %+v, %v", in, ds)
				}
				return
			}
			if len(ds) != 0 || in.BindingError != nil || in.Descriptor.ID != pinTarget || len(in.Signatures) != 5 {
				t.Fatalf("verify selected target: %+v, %v", in, ds)
			}
			for _, symbol := range []string{"platform_call", "app_call", "lib_call", "leaf_call", "other_call"} {
				if in.Signatures[symbol].Symbol != symbol {
					t.Errorf("missing decoded signature %q", symbol)
				}
			}
		})
	}
}

func identityPinDependencies(t *testing.T, g plan.GraphEvidence) map[string]ResolvedDependency {
	t.Helper()
	packages, gaps := g.PinPackages()
	if len(gaps) != 0 || len(packages) != 3 || packages[0].Plan.Package != "app" {
		t.Fatalf("expected complete pin routes for app, lib and leaf: %v, gaps %v", packages, gaps)
	}
	deps := make(map[string]ResolvedDependency, len(packages)-1)
	for _, pkg := range packages[1:] {
		deps[pkg.Plan.Package] = ResolvedDependency{Plan: pkg.Plan, Path: pkg.RelativePath}
	}
	if deps["leaf"].Path != "../app/vendor/leaf" || deps["lib"].Path != "../lib" {
		t.Fatalf("unexpected pin routes: %v", deps)
	}
	return deps
}
