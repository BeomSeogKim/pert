package testutil

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// FuzzFixtures adds matching files under testdata and examples to a corpus.
// Callers run from a package directly under internal.
func FuzzFixtures(f *testing.F, name string, add func(string, []byte)) {
	f.Helper()
	root := os.DirFS("../..")
	for _, dir := range []string{"internal", "examples"} {
		err := fs.WalkDir(root, dir, func(p string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.Type().IsRegular() || (dir == "internal" && !strings.Contains(p, "/testdata/")) {
				return nil
			}
			match, err := path.Match(name, entry.Name())
			if err != nil || !match {
				return err
			}
			data, err := fs.ReadFile(root, p)
			if err != nil {
				return err
			}
			add(p, data)
			return nil
		})
		if err != nil {
			f.Fatal(err)
		}
	}
}
