package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
)

// ResolvedDependency is one non-root package from the resolved plan (J4, J16).
// Path is the directory in dep-path form, relative to the root plan. Plan is
// the validated package plan with defaults and package-relative bindings.
type ResolvedDependency struct {
	Plan *plan.Plan
	Path string
}

// CheckLockWithDependencies checks J16 shape, including transitive packages
// and all package bindings, without reading pin inputs (J46, V4). Pass the
// full root plan and a lock returned by plan.ParseLock.
func CheckLockWithDependencies(p *plan.Plan, lock *plan.Lock, deps map[string]ResolvedDependency) []diag.Occurrence {
	paths := make(map[string]string, len(deps))
	bindings := logicalBindingPaths(p)
	for name, dep := range deps {
		paths[name] = dep.Path
		bindings = append(bindings, logicalBindingPaths(dep.Plan)...)
	}
	return plan.CheckLock(p, lock, paths, bindings)
}

// WriteLockWithDependencies returns candidate lock bytes for the root plan and
// every resolved dependency (J16, J19, J36). All plans use package-relative
// binding paths. An absent pin input wraps fs.ErrNotExist and a path constraint
// or kind failure wraps inputfs.ErrPath (J38, J45).
func WriteLockWithDependencies(p *plan.Plan, tc *Toolchain, pkgDir string, deps map[string]ResolvedDependency) ([]byte, error) {
	root := *p
	root.Bindings = logicalBindingPaths(p)
	return writeLock(&root, tc, pkgDir, deps)
}

func logicalBindingPaths(p *plan.Plan) []string {
	paths := make([]string, len(p.Bindings))
	for i, path := range p.Bindings {
		paths[i] = p.Package + "/" + path
	}
	return paths
}

// J3, J45: dep-path permits leading "../". Anchor the contained reader at
// that ancestor and check every remaining component, including the package
// directory, through inputfs.
func dependencyFS(pkgDir, path string) (fs.FS, error) {
	anchor, err := filepath.Abs(pkgDir)
	if err != nil {
		return nil, err
	}
	rel := path
	for strings.HasPrefix(rel, "../") {
		anchor = filepath.Dir(anchor)
		rel = rel[3:]
	}
	if !utf8.ValidString(rel) || !plan.ValidPath(rel) {
		return nil, fmt.Errorf("dependency directory %q: %w", path, inputfs.ErrPath)
	}
	return fs.Sub(inputfs.Dir(anchor), rel)
}

// J19, J20, J38, J45: hash the plan, sources and bindings at G25 paths.
// D6: return readable binding digests even when the tree digest is unavailable.
// Keep the binding bytes used for hashing when target decoding needs them.
func dependencyDigests(pkgDir string, dep ResolvedDependency, bindingFiles map[string][]byte) (string, map[string]string, error) {
	fsys, err := dependencyFS(pkgDir, dep.Path)
	if err != nil {
		return "", nil, err
	}
	p := dep.Plan
	prefix := p.Package + "/"
	const planFile = "build.plan.json"
	files := make(map[string]string)
	var acquisitionErr error
	if data, err := fs.ReadFile(fsys, planFile); err != nil {
		acquisitionErr = fmt.Errorf("%s: %w", prefix+planFile, err)
	} else {
		files[prefix+planFile] = plan.FileDigest(data)
	}
	bindings := make(map[string]string, len(p.Bindings))
	for _, logical := range logicalBindingPaths(p) {
		data, err := readBinding(p, fsys, logical)
		if err != nil {
			if acquisitionErr == nil {
				acquisitionErr = fmt.Errorf("binding %q: %w", logical, err)
			}
			continue
		}
		digest := plan.FileDigest(data)
		bindings[logical] = digest
		files[logical] = digest
		if bindingFiles != nil {
			bindingFiles[logical] = data
		}
	}
	if acquisitionErr != nil {
		return "", bindings, acquisitionErr
	}

	if !utf8.ValidString(p.SourceRoot) || !plan.ValidPath(p.SourceRoot) {
		return "", bindings, fmt.Errorf("source root %q: %w", prefix+p.SourceRoot, inputfs.ErrPath)
	}
	err = fs.WalkDir(fsys, p.SourceRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == p.SourceRoot && !d.IsDir() {
			return inputfs.ErrPath
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".pert") {
			return nil
		}
		logical := prefix + path
		if !utf8.ValidString(path) || !plan.ValidPath(path) {
			return fmt.Errorf("%q: %w", logical, inputfs.ErrPath)
		}
		if _, ok := files[logical]; ok {
			return nil
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		files[logical] = plan.FileDigest(data)
		return nil
	})
	if err != nil {
		return "", bindings, fmt.Errorf("source tree %q: %w", prefix+p.SourceRoot, err)
	}
	return plan.TreeDigest(files), bindings, nil
}

// J17, J46: the caller has already checked the lock's shape.
func verifyDependencyPins(lock *plan.Lock, pkgDir string, deps map[string]ResolvedDependency, bindingFiles map[string][]byte) []diag.Occurrence {
	var ds []diag.Occurrence
	compare := func(what, got, pin string) {
		if got != pin {
			ds = append(ds, occ("PLAN.0021", what+" has digest "+got+", the lock pins "+pin+" (J17)"))
		}
	}

	for _, name := range sortedKeys(deps) {
		dep := deps[name]
		what := "the dependency " + quote(name) + " at " + quote(dep.Path)
		digest, bindings, err := dependencyDigests(pkgDir, dep, bindingFiles)
		if err != nil {
			code := "PLAN.0020"
			if errors.Is(err, inputfs.ErrPath) {
				code = "PLAN.0008"
			}
			ds = append(ds, occ(code, what+" cannot be digested: "+err.Error()+" (J38, J45)"))
		} else {
			compare(what, digest, lock.Dependencies[name].Digest)
		}
		for _, path := range sortedKeys(bindings) {
			compare("the binding file "+quote(path), bindings[path], lock.Bindings[path])
		}
	}
	return ds
}
