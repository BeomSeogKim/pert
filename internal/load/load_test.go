package load

import (
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// brokenFS fails to open or read the files named in bad.
type brokenFS struct {
	fstest.MapFS
	bad map[string]bool
}

func (b brokenFS) Open(name string) (fs.File, error) {
	if b.bad[name] {
		return nil, errors.New("denied")
	}
	return b.MapFS.Open(name)
}

func (b brokenFS) ReadFile(name string) ([]byte, error) {
	if b.bad[name] {
		return nil, errors.New("denied")
	}
	return b.MapFS.ReadFile(name)
}

func paths(mods []Module) string {
	var s []string
	for _, m := range mods {
		s = append(s, m.Path+"="+m.File.Path)
	}
	return strings.Join(s, " ")
}

func TestOrderIsBytewiseOnLogicalPath(t *testing.T) {
	// "a.pert" < "a/b.pert" bytewise although the walk visits dir "a" first.
	fsys := fstest.MapFS{
		"src/a/b.pert": {},
		"src/a.pert":   {},
		"src/a_.pert":  {},
	}
	mods, ds := Modules(fsys, "app", "src")
	want := "app::a=app/src/a.pert app::a::b=app/src/a/b.pert app::a_=app/src/a_.pert"
	if len(ds) != 0 || paths(mods) != want {
		t.Errorf("got %s %v\nwant %s", paths(mods), ds, want)
	}
}

func TestCaseFoldCollisions(t *testing.T) {
	fsys := fstest.MapFS{
		"src/Dup.pert": {},
		"src/dup.pert": {},
		"src/DUP.pert": {},
		"src/x/Y.pert": {},
		"src/X/y.pert": {},
	}
	mods, ds := Modules(fsys, "app", "src")
	if want := "app::DUP=app/src/DUP.pert app::X::y=app/src/X/y.pert"; paths(mods) != want {
		t.Errorf("got %s want %s", paths(mods), want)
	}
	if len(ds) != 3 {
		t.Fatalf("diagnostics %v", ds)
	}
	for i, p := range []string{"app/src/Dup.pert", "app/src/dup.pert", "app/src/x/Y.pert"} {
		if ds[i].Code != "NAME.0011" || !strings.Contains(ds[i].Msg, p) || !strings.Contains(ds[i].Msg, "app/src/DUP.pert") && i < 2 {
			t.Errorf("diagnostic %d: %v", i, ds[i])
		}
	}
	if !strings.Contains(ds[2].Msg, "app/src/X/y.pert") {
		t.Errorf("diagnostic 2 should name the first file: %v", ds[2])
	}
}

func TestSymlinkIgnored(t *testing.T) {
	fsys := fstest.MapFS{
		"src/real.pert": {Data: []byte("x")},
		"src/link.pert": {Data: []byte("real.pert"), Mode: fs.ModeSymlink},
	}
	mods, ds := Modules(fsys, "app", "src")
	if len(ds) != 0 || paths(mods) != "app::real=app/src/real.pert" {
		t.Errorf("got %s %v", paths(mods), ds)
	}
}

func TestUnreadableFileIsSkipped(t *testing.T) {
	fsys := brokenFS{
		MapFS: fstest.MapFS{"src/a.pert": {}, "src/b.pert": {}, "src/c.pert": {}},
		bad:   map[string]bool{"src/b.pert": true},
	}
	mods, ds := Modules(fsys, "app", "src")
	if paths(mods) != "app::a=app/src/a.pert app::c=app/src/c.pert" {
		t.Errorf("modules %s", paths(mods))
	}
	if len(ds) != 1 || ds[0].Code != "PLAN.0022" || !strings.Contains(ds[0].Msg, "app/src/b.pert") {
		t.Errorf("diagnostics %v", ds)
	}
}

func TestDiagnosticsInPathOrder(t *testing.T) {
	fsys := brokenFS{
		MapFS: fstest.MapFS{"src/b-.pert": {}, "src/a.pert": {}, "src/c-.pert": {}},
		bad:   map[string]bool{"src/a.pert": true},
	}
	_, ds := Modules(fsys, "app", "src")
	if len(ds) != 3 || ds[0].Code != "PLAN.0022" || ds[1].Code != "NAME.0011" || ds[2].Code != "NAME.0011" {
		t.Errorf("diagnostics %v", ds)
	}
}

func TestDotRoot(t *testing.T) {
	mods, ds := Modules(fstest.MapFS{"a.pert": {}, "d/b.pert": {}, "build.plan.json": {}}, "app", ".")
	if len(ds) != 0 || paths(mods) != "app::a=app/a.pert app::d::b=app/d/b.pert" {
		t.Errorf("got %s %v", paths(mods), ds)
	}
}

func TestDotPertAlone(t *testing.T) {
	mods, ds := Modules(fstest.MapFS{"src/.pert": {}}, "app", "src")
	if len(mods) != 0 || len(ds) != 1 || ds[0].Code != "NAME.0011" {
		t.Errorf("got %v %v", mods, ds)
	}
}
