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
	"sync"
)

// ErrPath identifies an invalid path component or file kind (PLAN.0008).
var ErrPath = errors.New("breaks the constraints on a path")

// Reader opens inputs in a package directory. Paths use slash separators and
// exact spelling, with no symlinks below the directory itself (J3, G25).
type Reader struct {
	dir  string
	list func(*os.Root) ([]fs.DirEntry, error)

	mu   sync.Mutex
	dirs map[string]directoryListing
}

type directoryListing struct {
	info    fs.FileInfo
	entries []fs.DirEntry
}

// Dir returns a reader for one package invocation.
func Dir(path string) *Reader {
	return &Reader{dir: path, list: listDirectory}
}

func listDirectory(root *os.Root) ([]fs.DirEntry, error) {
	return fs.ReadDir(root.FS(), ".")
}

func (d *Reader) Open(name string) (fs.File, error) {
	return d.open(name, fileOrDirectory)
}

// OpenDir opens an exact directory entry (J3, J45).
func (d *Reader) OpenDir(name string) (fs.File, error) {
	return d.open(name, directory)
}

func (d *Reader) ReadFile(name string) ([]byte, error) {
	f, err := d.open(name, regularFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

type entryKind int

const (
	fileOrDirectory entryKind = iota
	directory
	regularFile
)

func (d *Reader) open(name string, kind entryKind) (fs.File, error) {
	f, err := d.openPath(name, kind)
	if err != nil {
		// Only the logical input path belongs in diagnostics.
		if pathErr, ok := err.(*fs.PathError); ok {
			err = pathErr.Err
		}
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	return f, nil
}

func (d *Reader) openPath(name string, kind entryKind) (*os.File, error) {
	if _, err := filepath.Localize(name); err != nil {
		return nil, ErrPath
	}
	root, err := os.OpenRoot(d.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if name == "." {
		if kind == regularFile {
			return nil, ErrPath
		}
		return root.Open(".")
	}
	var dirInfo fs.FileInfo
	if cacheListings {
		dirInfo, err = root.Stat(".")
		if err != nil {
			return nil, err
		}
	}
	remaining := name
	for {
		part, rest, more := strings.Cut(remaining, "/")
		entries, err := d.entries(root, name[:len(name)-len(remaining)], dirInfo)
		if err != nil {
			return nil, err
		}
		i, found := slices.BinarySearchFunc(entries, part, func(e fs.DirEntry, part string) int {
			return strings.Compare(e.Name(), part)
		})
		if !found {
			return nil, fs.ErrNotExist
		}
		info, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if info.Mode().Type() != entries[i].Type() ||
			!info.IsDir() && (more || kind == directory || !info.Mode().IsRegular()) ||
			info.IsDir() && !more && kind == regularFile {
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
		dirInfo, err = next.Stat(".")
		if err != nil {
			return nil, err
		}
		if !os.SameFile(info, dirInfo) {
			return nil, ErrPath
		}
		root, remaining = next, rest
	}
}

// Reuse spelling observations while the directory identity and timestamps
// match. J3, J38, J40: the live walk still checks every component.
func (d *Reader) entries(root *os.Root, prefix string, info fs.FileInfo) ([]fs.DirEntry, error) {
	if !cacheListings {
		return d.list(root)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if cached, ok := d.dirs[prefix]; ok && os.SameFile(cached.info, info) &&
		cached.info.ModTime().Equal(info.ModTime()) && sameChangeTime(cached.info, info) {
		return cached.entries, nil
	}
	entries, err := d.list(root)
	if err == nil {
		if d.dirs == nil {
			d.dirs = make(map[string]directoryListing)
		}
		d.dirs[prefix] = directoryListing{info: info, entries: entries}
	}
	return entries, err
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
