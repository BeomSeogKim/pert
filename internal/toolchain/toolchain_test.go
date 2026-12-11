package toolchain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/plan"
)

func TestOpenMalformed(t *testing.T) {
	for _, text := range []string{
		`[]`, `{`, `{"compiler": 1}`, `{"compiler": "../x"}`, `{"compiler": "/x"}`,
		`{"compiler": "a", "compiler": "b"}`, `{"Compiler": "a"}`, `{"compiler": "a"} x`,
		"\xEF\xBB\xBF{\"compiler\": \"a\"}",
	} {
		root := t.TempDir()
		write(t, filepath.Join(root, "components.json"), text)
		if tc, ds := Open(root); tc != nil || len(ds) != 1 || ds[0].Code != "PLAN.0025" {
			t.Errorf("%q: %v %v", text, tc, ds)
		}
	}
}

func TestDigests(t *testing.T) {
	root, _, _ := fixture(t)
	tc, _ := Open(root)
	got, err := tc.ComponentDigest("runtime")
	if err != nil {
		t.Fatal(err)
	}
	if want := plan.TreeDigest(map[string]string{"a.o": plan.FileDigest([]byte("rt"))}); got != want {
		t.Errorf("runtime: %s, want %s", got, want)
	}
	if _, err := tc.DescriptorDigest("aarch64-apple-darwin"); err != nil {
		t.Error(err)
	}
	if _, err := tc.DescriptorDigest("../bin"); err == nil {
		t.Error("descriptor accepts a path")
	}
	if _, err := tc.DescriptorDigest("x86_64-unknown-linux-gnu"); !os.IsNotExist(err) {
		t.Errorf("absent descriptor: %v", err)
	}
	if _, err := tc.ComponentDigest("nope"); err == nil {
		t.Error("unknown component")
	}
}

func TestSymlinkIsError(t *testing.T) {
	root, _, _ := fixture(t)
	if err := os.Symlink("pertc", filepath.Join(root, "bin", "link")); err != nil {
		t.Skip(err)
	}
	tc, _ := Open(root)
	if _, err := tc.ComponentDigest("compiler"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("symlink in tree: %v", err)
	}
	os.Remove(filepath.Join(root, "bin", "link"))
	os.Rename(filepath.Join(root, "lib"), filepath.Join(root, "lib2"))
	os.Symlink("lib2", filepath.Join(root, "lib"))
	if _, err := tc.ComponentDigest("runtime"); err == nil {
		t.Error("symlinked directory on the path")
	}
}

func lockOf(t *testing.T) (*Toolchain, string, *plan.Plan, []byte) {
	root, pkgDir, p := fixture(t)
	tc, _ := Open(root)
	b, err := WriteLock(p, tc, pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	return tc, pkgDir, p, b
}

func TestWriteLockText(t *testing.T) {
	_, _, _, b := lockOf(t)
	s := string(b)
	for _, want := range []string{"{\n  \"schema\": \"1.0\",\n  \"toolchains\": {\n    \"milestone\": {\n      \"version\": \"0.1\",\n      \"components\": {\n        \"compiler\": \"sha256:",
		"  \"dependencies\": {},\n  \"bindings\": {\n    \"app/os/sys.bindings\": \"sha256:"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Index(s, `"compiler"`) > strings.Index(s, `"runtime"`) {
		t.Error("component keys not sorted")
	}
}

func TestVersionAbsent(t *testing.T) {
	root, pkgDir, p := fixture(t)
	os.Remove(filepath.Join(root, "VERSION"))
	tc, _ := Open(root)
	b, err := WriteLock(p, tc, pkgDir)
	if err != nil || !strings.Contains(string(b), `"version": "0"`) {
		t.Errorf("%v\n%s", err, b)
	}
}

func TestVerifyFailures(t *testing.T) {
	tc, pkgDir, p, b := lockOf(t)
	f := func(text string) string {
		t.Helper()
		return codes(t, p, []byte(text), tc, pkgDir)
	}
	// An extra pinned component and a missing one are PLAN.0019.
	extra := strings.Replace(string(b), `"compiler":`, `"extra": "sha256:`+strings.Repeat("0", 64)+`",
        "compiler":`, 1)
	if c := f(extra); c != "PLAN.0019" {
		t.Errorf("extra component: %q", c)
	}
	if c := f(strings.Replace(string(b), `"runtime":`, `"zzz":`, 1)); c != "PLAN.0019 PLAN.0019" {
		t.Errorf("renamed component: %q", c)
	}
	// A changed binding and a changed descriptor are PLAN.0021.
	write(t, filepath.Join(pkgDir, "os", "sys.bindings"), "other")
	write(t, filepath.Join(tc.Root, "targets", "aarch64-apple-darwin", "descriptor.json"), "[]")
	if c := f(string(b)); c != "PLAN.0021 PLAN.0021" {
		t.Errorf("changed: %q", c)
	}
	// An absent descriptor tree is PLAN.0020.
	os.RemoveAll(filepath.Join(tc.Root, "targets"))
	if c := f(string(b)); c != "PLAN.0020 PLAN.0021" {
		t.Errorf("absent descriptor: %q", c)
	}
	// A dependency in the lock is PLAN.0019.
	dep := strings.Replace(string(b), `"dependencies": {}`, `"dependencies": {"lib": {"path": "../lib", "digest": "sha256:`+strings.Repeat("0", 64)+`"}}`, 1)
	if c := f(dep); !strings.HasPrefix(c, "PLAN.0019") {
		t.Errorf("dependency: %q", c)
	}
}

func TestWriteLockMissingBinding(t *testing.T) {
	root, pkgDir, p := fixture(t)
	tc, _ := Open(root)
	os.Remove(filepath.Join(pkgDir, "os", "sys.bindings"))
	if _, err := WriteLock(p, tc, pkgDir); err == nil {
		t.Error("no error for a missing binding")
	}
}

func TestOccurrenceSpan(t *testing.T) {
	_, ds := Open(t.TempDir())
	if len(ds) != 1 || ds[0].Span == nil || ds[0].Sev != "error" {
		t.Fatalf("%v", ds)
	}
}

// J3, G25: a binding path stays inside the package directory and names its
// file with exactly the plan's spelling, whatever the file system folds.
func TestBindingPathConfined(t *testing.T) {
	tc, pkgDir, p, b := lockOf(t)
	outside := filepath.Join(filepath.Dir(pkgDir), "outside")
	write(t, filepath.Join(outside, "sys.bindings"), "binding")
	os.RemoveAll(filepath.Join(pkgDir, "os"))
	if err := os.Symlink(outside, filepath.Join(pkgDir, "os")); err != nil {
		t.Skip(err)
	}
	if c := codes(t, p, b, tc, pkgDir); c != "PLAN.0008" {
		t.Errorf("symlinked directory: %q", c)
	}
	if _, err := WriteLock(p, tc, pkgDir); err == nil {
		t.Error("WriteLock follows a symlinked directory")
	}

	os.Remove(filepath.Join(pkgDir, "os"))
	write(t, filepath.Join(pkgDir, "os", "Sys.bindings"), "binding")
	if c := codes(t, p, b, tc, pkgDir); c != "PLAN.0020" {
		t.Errorf("other spelling: %q", c)
	}
	if _, err := WriteLock(p, tc, pkgDir); err == nil {
		t.Error("WriteLock accepts another spelling")
	}

	os.RemoveAll(filepath.Join(pkgDir, "os"))
	write(t, filepath.Join(pkgDir, "OS", "sys.bindings"), "binding")
	if c := codes(t, p, b, tc, pkgDir); c != "PLAN.0020" {
		t.Errorf("other directory spelling: %q", c)
	}
}
