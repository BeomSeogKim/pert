// Package inputfs opens package inputs with the path constraints of J3 and G25.
package inputfs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ErrPath identifies an invalid path component or file kind (PLAN.0008).
var ErrPath = errors.New("breaks the constraints on a path")

// Dir is a package directory. Paths in it use slash separators and exact
// spelling, with no symlinks below the directory itself.
type Dir string

func (d Dir) Open(name string) (fs.File, error) {
	return d.open(name, false)
}

func (d Dir) ReadFile(name string) ([]byte, error) {
	f, err := d.open(name, true)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func (d Dir) open(name string, regular bool) (fs.File, error) {
	f, err := d.openPath(name, regular)
	if err != nil {
		// Only the logical input path belongs in diagnostics.
		if pathErr, ok := err.(*fs.PathError); ok {
			err = pathErr.Err
		}
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return f, nil
}

func (d Dir) openPath(name string, regular bool) (*os.File, error) {
	if _, err := filepath.Localize(name); err != nil {
		return nil, ErrPath
	}
	root, err := os.OpenRoot(string(d))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if name == "." {
		if regular {
			return nil, ErrPath
		}
		return root.Open(".")
	}
	for {
		part, rest, more := strings.Cut(name, "/")
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(entries, func(e fs.DirEntry) bool { return e.Name() == part })
		if i < 0 {
			return nil, fs.ErrNotExist
		}
		info, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if info.Mode().Type() != entries[i].Type() ||
			!info.IsDir() && (more || !info.Mode().IsRegular()) ||
			info.IsDir() && !more && regular {
			return nil, ErrPath
		}
		if !more {
			f, err := root.Open(part)
			if err != nil {
				return nil, err
			}
			if err := sameFile(info, f.Stat); err != nil {
				f.Close()
				return nil, err
			}
			return f, nil
		}
		// Keep subsequent lookups relative to the checked directory handle.
		next, err := root.OpenRoot(part)
		if err != nil {
			return nil, err
		}
		defer next.Close()
		if err := sameFile(info, func() (fs.FileInfo, error) { return next.Stat(".") }); err != nil {
			return nil, err
		}
		root, name = next, rest
	}
}

func sameFile(before fs.FileInfo, stat func() (fs.FileInfo, error)) error {
	after, err := stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) {
		return ErrPath
	}
	return nil
}
