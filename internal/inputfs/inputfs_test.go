package inputfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryReadsScaleWithDirectories(t *testing.T) {
	if !cacheListings {
		t.Skip("directory listing cache requires directory change times")
	}
	pkg := t.TempDir()
	var files []string
	for _, dir := range []string{"src/first", "src/second"} {
		if err := os.MkdirAll(filepath.Join(pkg, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 50 {
			name := fmt.Sprintf("%s/m%d.pert", dir, i)
			if err := os.WriteFile(filepath.Join(pkg, name), []byte(name), 0o644); err != nil {
				t.Fatal(err)
			}
			files = append(files, name)
		}
	}
	inputs := Dir(pkg)
	reads := 0
	inputs.list = func(root *os.Root) ([]fs.DirEntry, error) {
		reads++
		return listDirectory(root)
	}
	for range 2 { // input hashing and source loading read the same files
		for _, name := range files {
			data, err := inputs.ReadFile(name)
			if err != nil || string(data) != name {
				t.Fatalf("ReadFile(%q) = %q, %v", name, data, err)
			}
		}
	}
	if reads != 4 { // package root, src, first, second
		t.Errorf("read %d directory listings for %d files twice, want 4", reads, len(files))
	}
}

func TestDirectoryListingRefreshesAfterRename(t *testing.T) {
	pkg := t.TempDir()
	const oldName, newName = "mod.pert", "Mod.pert"
	if err := os.WriteFile(filepath.Join(pkg, oldName), []byte("module"), 0o644); err != nil {
		t.Fatal(err)
	}
	inputs := Dir(pkg)
	if _, err := inputs.ReadFile(oldName); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(pkg, oldName), filepath.Join(pkg, "temp.pert")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(pkg, "temp.pert"), filepath.Join(pkg, newName)); err != nil {
		t.Fatal(err)
	}
	if _, err := inputs.ReadFile(oldName); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("ReadFile(%q) after rename = %v, want ErrNotExist", oldName, err)
	}
	if _, err := inputs.ReadFile(newName); err != nil {
		t.Errorf("ReadFile(%q) after rename: %v", newName, err)
	}
}
