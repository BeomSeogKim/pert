package toolchain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/source"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (tcRoot, pkgDir string, p *plan.Plan) {
	t.Helper()
	dir := t.TempDir()
	tcRoot = filepath.Join(dir, "tc")
	write(t, filepath.Join(tcRoot, "components.json"), `{"compiler": "bin", "runtime": "lib/rt"}`)
	write(t, filepath.Join(tcRoot, "bin", "pertc"), "compiler")
	write(t, filepath.Join(tcRoot, "lib", "rt", "a.o"), "rt")
	write(t, filepath.Join(tcRoot, "targets", "aarch64-apple-darwin", "descriptor.json"), "{}")
	write(t, filepath.Join(tcRoot, "VERSION"), "0.1\n")
	pkgDir = filepath.Join(dir, "app")
	planText := `{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"milestone","bindings":["app/os/sys.bindings"]}`
	write(t, filepath.Join(pkgDir, "build.plan.json"), planText)
	write(t, filepath.Join(pkgDir, "os", "sys.bindings"), "binding")
	p, ds := plan.Parse(&source.File{Path: "app/build.plan.json", Bytes: []byte(planText)})
	if len(ds) != 0 {
		t.Fatalf("plan: %v", ds)
	}
	return tcRoot, pkgDir, p
}

func codes(t *testing.T, p *plan.Plan, lockBytes []byte, tc *Toolchain, pkgDir string) string {
	t.Helper()
	lock, ds := plan.ParseLock(&source.File{Path: "app/build.lock.json", Bytes: lockBytes})
	if len(ds) != 0 {
		t.Fatalf("lock: %v\n%s", ds, lockBytes)
	}
	var c []string
	for _, d := range Verify(p, lock, tc, pkgDir) {
		c = append(c, d.Code)
	}
	return strings.Join(c, " ")
}

func TestGivenWriteAndVerify(t *testing.T) {
	root, pkgDir, p := fixture(t)
	tc, ds := Open(root)
	if len(ds) != 0 || tc.Components["runtime"] != "lib/rt" {
		t.Fatalf("open: %v %+v", ds, tc)
	}
	lockBytes, err := WriteLock(p, tc, pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(lockBytes), "}\n") || !strings.Contains(string(lockBytes), `"version": "0.1"`) {
		t.Errorf("lock text:\n%s", lockBytes)
	}
	lock, _ := plan.ParseLock(&source.File{Path: "app/build.lock.json", Bytes: lockBytes})
	if ds := plan.CheckLock(p, lock, nil, p.Bindings); len(ds) != 0 {
		t.Errorf("CheckLock: %v", ds)
	}
	if c := codes(t, p, lockBytes, tc, pkgDir); c != "" {
		t.Errorf("fresh lock: %q", c)
	}
	write(t, filepath.Join(root, "lib", "rt", "a.o"), "changed")
	if c := codes(t, p, lockBytes, tc, pkgDir); c != "PLAN.0021" {
		t.Errorf("changed component: %q", c)
	}
	write(t, filepath.Join(root, "lib", "rt", "a.o"), "rt")
	os.Remove(filepath.Join(pkgDir, "os", "sys.bindings"))
	if c := codes(t, p, lockBytes, tc, pkgDir); c != "PLAN.0020" {
		t.Errorf("missing binding: %q", c)
	}
}

func TestGivenOpen(t *testing.T) {
	root, _, _ := fixture(t)
	if _, ds := Open(filepath.Join(root, "nowhere")); len(ds) != 1 || ds[0].Code != "PLAN.0020" {
		t.Errorf("missing: %v", ds)
	}
	write(t, filepath.Join(root, "components.json"), `{"runtime": "lib/rt"}`)
	if _, ds := Open(root); len(ds) != 1 || ds[0].Code != "PLAN.0019" {
		t.Errorf("no compiler: %v", ds)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", "/x/y")
	if Root("milestone") != "/x/y" {
		t.Error("Root ignores PERT_TOOLCHAIN_ROOT")
	}
}
