package load

import (
	"strings"
	"testing"
	"testing/fstest"

	"pert/internal/diag"
)

func TestGivenModules(t *testing.T) {
	fsys := fstest.MapFS{
		"build.plan.json":         {Data: []byte("{}")},
		"src/codec/hot.pert":      {Data: []byte("fn a() {}")},
		"src/codec/README.md":     {Data: []byte("x")},
		"src/os/decoder_abi.pert": {Data: []byte("")},
		"src/main.pert":           {Data: []byte("")},
		"src/Main.pert":           {Data: []byte("")},
		"src/bad-name.pert":       {Data: []byte("")},
		"src/fn.pert":             {Data: []byte("")},
		"src/x.pert.pert":         {Data: []byte("")},
		"src/9lives/a.pert":       {Data: []byte("")},
		"src/empty/.keep":         {Data: []byte("")},
		"tests/other.pert":        {Data: []byte("")},
	}
	mods, ds := Modules(fsys, "app", "src")
	var got []string
	for _, m := range mods {
		got = append(got, m.Path+"="+m.File.Path)
	}
	want := []string{
		"app::Main=app/src/Main.pert",
		"app::codec::hot=app/src/codec/hot.pert",
		"app::os::decoder_abi=app/src/os/decoder_abi.pert",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("modules\ngot  %v\nwant %v", got, want)
	}
	if string(mods[1].File.Bytes) != "fn a() {}" {
		t.Errorf("bytes %q", mods[1].File.Bytes)
	}
	var named []string
	for _, d := range ds {
		if d.Code != "NAME.0011" {
			t.Errorf("code %s", d.Code)
		}
		if _, ok := d.Span.(diag.Unavailable); !ok {
			t.Errorf("span %v", d.Span)
		}
		named = append(named, d.Msg)
	}
	for i, p := range []string{"app/src/9lives/a.pert", "app/src/bad-name.pert", "app/src/fn.pert", "app/src/main.pert", "app/src/x.pert.pert"} {
		if i >= len(named) || !strings.Contains(named[i], p) {
			t.Errorf("diagnostic %d should name %s: %v", i, p, named)
		}
	}
	if len(named) != 5 || !strings.Contains(named[3], "app/src/Main.pert") {
		t.Errorf("diagnostics %v", named)
	}
}

func TestGivenMissingRoot(t *testing.T) {
	mods, ds := Modules(fstest.MapFS{"build.plan.json": {Data: []byte("{}")}}, "app", "src")
	if len(mods) != 0 || len(ds) != 1 || ds[0].Code != "PLAN.0022" {
		t.Errorf("got %v %v", mods, ds)
	}
	mods, ds = Modules(fstest.MapFS{"src": {Data: []byte("file")}}, "app", "src")
	if len(mods) != 0 || len(ds) != 1 || ds[0].Code != "PLAN.0008" {
		t.Errorf("file as root: got %v %v", mods, ds)
	}
}

func TestGivenNestedRoot(t *testing.T) {
	mods, ds := Modules(fstest.MapFS{"lib/src/a/b.pert": {Data: nil}}, "core", "lib/src")
	if len(ds) != 0 || len(mods) != 1 || mods[0].Path != "core::a::b" || mods[0].File.Path != "core/lib/src/a/b.pert" {
		t.Errorf("got %+v %v", mods, ds)
	}
}
