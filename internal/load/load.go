// Package load discovers the modules of a package from its source root
// (S19, S20, G25).
package load

import (
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/lex"
	"pert/internal/source"
)

// Module is one module of a package (S19).
type Module struct {
	Path string       // the module path, e.g. "app::codec::hot"
	File *source.File // File.Path is the G25 logical path, e.g.
	//                   "app/src/codec/hot.pert"; File.Bytes the contents
}

// Modules lists the modules of package pkg (its unique local name, S20)
// whose build.plan.json is at the root of fsys; srcRoot is the plan's
// source_root (already validated by the plan reader, "/"-separated).
// Modules come in bytewise order of logical path. A file whose path
// breaks S19 or collides under S20 is not a module and gets a diagnostic.
func Modules(fsys fs.FS, pkg, srcRoot string) ([]Module, []diag.Occurrence) {
	var finds []finding
	report := func(code, logical, msg string) {
		finds = append(finds, finding{logical, diag.Occurrence{
			Code: code,
			Sev:  diag.Error,
			Span: diag.Unavailable{Reason: "not_observable"},
			Msg:  msg,
		}})
	}
	unreadable := func(p string, err error) {
		code := "PLAN.0022"
		if errors.Is(err, inputfs.ErrPath) {
			code = "PLAN.0008"
		}
		report(code, pkg+"/"+p, fmt.Sprintf("%q cannot be read: %v", pkg+"/"+p, err))
	}

	info, err := fs.Stat(fsys, srcRoot)
	if err != nil {
		unreadable(srcRoot, err)
		return nil, sorted(finds)
	}
	if !info.IsDir() {
		report("PLAN.0008", pkg+"/"+srcRoot, fmt.Sprintf("source root %q is not a directory", pkg+"/"+srcRoot))
		return nil, sorted(finds)
	}

	var cands []Module
	walkErr := fs.WalkDir(fsys, srcRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			unreadable(p, err) // the walk goes on without this entry
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(d.Name(), ".pert") {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			unreadable(p, err)
			return nil
		}
		cands = append(cands, Module{File: &source.File{Path: pkg + "/" + p, Bytes: data}})
		return nil
	})
	if walkErr != nil { // the callback never returns an error
		unreadable(srcRoot, walkErr)
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].File.Path < cands[j].File.Path })

	prefix := pkg + "/"
	if srcRoot != "." {
		prefix += srcRoot + "/"
	}
	var mods []Module
	byFold := map[string]string{} // case-folded module path -> logical path
	for _, c := range cands {
		logical := c.File.Path
		comps := strings.Split(strings.TrimPrefix(logical, prefix), "/")
		last := len(comps) - 1
		comps[last] = strings.TrimSuffix(comps[last], ".pert")
		bad, invalid := "", false
		for _, comp := range comps {
			if !lex.IsIdent(comp) {
				bad, invalid = comp, true
				break
			}
		}
		if invalid {
			report("NAME.0011", logical, fmt.Sprintf("%q is not a module: component %q is not an identifier", logical, bad))
			continue
		}
		path := pkg + "::" + strings.Join(comps, "::")
		fold := foldASCII(path)
		if first, ok := byFold[fold]; ok {
			report("NAME.0011", logical, fmt.Sprintf("%q is not a module: its path %q equals the module path of %q after ASCII case folding", logical, path, first))
			continue
		}
		byFold[fold] = logical
		c.Path = path
		mods = append(mods, c)
	}
	return mods, sorted(finds)
}

// finding is a diagnostic with the logical path it names.
type finding struct {
	logical string
	occ     diag.Occurrence
}

// sorted returns the occurrences in bytewise order of the logical path they
// name; those that name the same path keep the order they were found in.
func sorted(finds []finding) []diag.Occurrence {
	sort.SliceStable(finds, func(i, j int) bool { return finds[i].logical < finds[j].logical })
	var out []diag.Occurrence
	for _, f := range finds {
		out = append(out, f.occ)
	}
	return out
}

// foldASCII maps A-Z to a-z and leaves every other byte alone (S20).
func foldASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
