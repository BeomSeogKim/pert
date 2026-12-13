package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"pert/internal/inputfs"
	"pert/internal/source"
)

func TestJ45LongParentStep(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin pathname boundary")
	}
	anchor, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for len(anchor) < 850 {
		anchor = filepath.Join(anchor, strings.Repeat("a", 100))
	}
	depDir := filepath.Join(anchor, "dep")
	depPlan := graphPlan("dep", linuxGraphTarget)
	graphPackage(t, depDir, depPlan)
	depInfo, err := os.Stat(depDir)
	if err != nil {
		t.Fatal(err)
	}
	parentInfo, err := os.Stat(anchor)
	if err != nil {
		t.Fatal(err)
	}

	rootPlan := graphPlan("app", linuxGraphTarget+`,"dependencies":{"dep":{"path":"../dep"}}`)
	row := evidenceLock(t, lockDep("dep", "../dep"), "")
	for _, size := range []int{1020, 1021, 1022} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			root := filepath.Join(anchor, strings.Repeat("b", size-len(anchor)-1))
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			owner, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			if err := owner.WriteFile("build.plan.json", []byte(rootPlan), 0o644); err != nil {
				t.Fatal(err)
			}
			data, err := inputfs.Dir(root).ReadFile("build.plan.json")
			if err != nil || string(data) != rootPlan {
				t.Fatalf("contained root-plan read: bytes=%d err=%v", len(data), err)
			}
			p, ds := Parse(&source.File{Path: "app/build.plan.json", Bytes: data})
			if len(ds) != 0 {
				t.Fatal(ds)
			}

			rawPath := root + "/.."
			raw, err := os.Stat(rawPath)
			switch size {
			case 1020:
				if err != nil || !os.SameFile(raw, parentInfo) {
					t.Fatalf("direct parent at %d bytes: %v, %v", len(rawPath), raw, err)
				}
			default:
				if !errors.Is(err, syscall.ENAMETOOLONG) {
					t.Fatalf("direct parent at %d bytes: %v", len(rawPath), err)
				}
			}
			// The child starts in the named directory and looks up literal ".."
			// using a short syscall argument, independently of the graph code.
			if got, want := darwinParentIdentity(t, root, ".."), darwinParentIdentity(t, anchor, "."); got != want {
				t.Fatalf("actual parent identity = %q, want %q", got, want)
			}
			if got, want := darwinParentIdentity(t, root, "../dep"), darwinParentIdentity(t, depDir, "."); got != want {
				t.Fatalf("sibling identity from root = %q, want %q", got, want)
			}
			t.Logf("root=%d literal parent argument=%d ENAMETOOLONG=%t; relative parent and sibling identities match", len(root), len(rawPath), size > 1020)

			for _, mode := range []struct {
				name string
				mode GraphMode
			}{{"ordinary", GraphOrdinary}, {"pins", GraphPins}} {
				t.Run(mode.name, func(t *testing.T) {
					g := ResolveGraphEvidence(p, root, mode.mode)
					if g.RootDir != root || g.Outcome != "" || len(g.Diagnostics) != 0 ||
						g.Identity("dep") == nil || !os.SameFile(g.Identity("dep"), depInfo) {
						t.Fatalf("graph: canonical root bytes=%d outcome=%q diagnostics=%v dep identity=%v",
							len(g.RootDir), g.Outcome, g.Diagnostics, g.Identity("dep"))
					}
					if ds := CheckLockInventory(row, g); len(ds) != 0 {
						t.Errorf("inventory = %v", ds)
					}
					for _, view := range []struct {
						name     string
						packages func() ([]ResolvedPackage, []string)
					}{{"pin", g.PinPackages}, {"writer", g.WriterPackages}} {
						packages, gaps := view.packages()
						if len(packages) != 2 || len(gaps) != 0 {
							t.Errorf("%s packages=%d gaps=%v, want complete app and dep", view.name, len(packages), gaps)
							continue
						}
						if app, dep := packages[0], packages[1]; app.Plan != p || app.Dir != root ||
							app.RelativePath != "." || dep.Plan != g.Declaration("dep") || dep.Dir != depDir || dep.RelativePath != "../dep" {
							t.Errorf("%s view has different identities or routes: app=%q dep=%q", view.name, app.RelativePath, dep.RelativePath)
						}
					}
					if mode.mode != GraphPins {
						return
					}
					outcome, ds, inputs, gaps := CheckDependencyPinInputs(row, g)
					if outcome != "" || len(ds) != 0 || len(inputs) != 1 || len(gaps) != 0 {
						t.Errorf("row evidence: outcome=%q codes=%q inputs=%d gaps=%v", outcome, codes(ds), len(inputs), gaps)
					} else if input := inputs[0]; input.Plan != g.Declaration("dep") || input.Path != "../dep" ||
						!os.SameFile(input.Identity, depInfo) || input.PlanDigest != FileDigest([]byte(depPlan)) ||
						!input.SourceRootAvailable || !input.TreeRowVerified {
						t.Errorf("wrong dependency evidence: %+v", input)
					}
				})
			}
			if size == 1022 {
				t.Run("search-permission", func(t *testing.T) {
					if err := os.Chmod(root, 0o100); err != nil {
						t.Skipf("chmod unavailable: %v", err)
					}
					t.Cleanup(func() {
						if err := os.Chmod(root, 0o755); err != nil {
							t.Error(err)
						}
					})
					info, err := openDependencyPath(root, "../dep")
					if err != nil || !os.SameFile(info, depInfo) {
						t.Errorf("search-only parent step: dep identity mismatch or error %v", err)
					}
					if err := os.Chmod(root, 0o400); err != nil {
						t.Fatal(err)
					}
					cmd := exec.Command("/usr/bin/stat", "-f", "%d:%i", "..")
					cmd.Dir = root
					if err := cmd.Run(); err == nil {
						t.Skip("host does not enforce search denial in this fixture")
					}
					if _, err := openDependencyPath(root, "../dep"); !errors.Is(err, fs.ErrPermission) {
						t.Errorf("unsearchable long parent step error = %v, want search denial", err)
					}
				})
			}
		})
	}
}

func darwinParentIdentity(t *testing.T, dir, name string) string {
	t.Helper()
	cmd := exec.Command("/usr/bin/stat", "-f", "%d:%i", name)
	cmd.Dir = dir
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("stat %s from directory of %d bytes: %v: %s", name, len(dir), err, data)
	}
	return string(data)
}

func TestJ45ParentStepControls(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(base, "middle")
	root := filepath.Join(parent, "app")
	dep := filepath.Join(base, "dep")
	for _, dir := range []string{root, dep, filepath.Join(parent, "peer")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, want string
		err        error
	}{
		{path: "../peer", want: filepath.Join(parent, "peer")},
		{path: "../../dep", want: dep},
		{path: "../../DEP", err: fs.ErrNotExist},
		{path: "../../file", err: inputfs.ErrPath},
		{path: "../../file/dep", err: inputfs.ErrPath},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got, err := openDependencyPath(root, tc.path)
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Fatalf("lookup error = %v, want %v", err, tc.err)
				}
				return
			}
			want, statErr := os.Stat(tc.want)
			if err != nil || statErr != nil || !os.SameFile(got, want) {
				t.Fatalf("lookup identity mismatch: lookup=%v expected entry=%v", err, statErr)
			}
		})
	}
	t.Run("unsearchable", func(t *testing.T) {
		if err := os.Chmod(root, 0o400); err != nil {
			t.Skipf("chmod unavailable: %v", err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(root, 0o755); err != nil {
				t.Error(err)
			}
		})
		if _, err := os.Stat(root + string(filepath.Separator) + ".."); !errors.Is(err, fs.ErrPermission) {
			t.Skipf("host does not enforce search denial in this fixture: %v", err)
		}
		if _, err := openDependencyPath(root, "../../dep"); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("lookup error = %v, want search denial", err)
		}
	})
}
