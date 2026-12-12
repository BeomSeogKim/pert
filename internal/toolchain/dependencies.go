package toolchain

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

// The lock writer keeps its single-error interface and first failure order.
func dependencyDigests(pkgDir string, dep ResolvedDependency, bindingFiles map[string][]byte) (string, map[string]string, error) {
	fsys, err := dependencyFS(pkgDir, dep.Path)
	if err != nil {
		return "", nil, err
	}
	digest, bindings, failures := acquireDependencyInputs(fsys, dep.Plan, "", readDependencySources, bindingFiles)
	if len(failures) != 0 {
		return digest, bindings, failures[0].err
	}
	return digest, bindings, nil
}

func openDependencyFS(pkgDir, path string) (fs.FS, fs.FileInfo, error) {
	fsys, info, failure := openDependencyDirectory(pkgDir, path)
	return fsys, info, failure.err
}

// J45, D6: a failed package directory lookup leaves all inputs below it
// unknown. Establish this exact directory before verifying its files.
func openDependencyDirectory(pkgDir, path string) (fs.FS, fs.FileInfo, dependencyAcquisitionFailure) {
	failure := dependencyAcquisitionFailure{role: dependencyDirectory, request: path}
	fsys, err := dependencyFS(pkgDir, path)
	if err != nil {
		failure.err = err
		return nil, nil, failure
	}
	info, err := fs.Stat(fsys, ".")
	if err != nil {
		failure.err = err
		return nil, nil, failure
	}
	if !info.IsDir() {
		failure.entry = path
		failure.err = inputfs.ErrPath
		return nil, nil, failure
	}
	return fsys, info, dependencyAcquisitionFailure{}
}

type dependencyInputRole string

const (
	dependencyDirectory dependencyInputRole = "directory"
	dependencyPlan      dependencyInputRole = "plan"
	dependencySource    dependencyInputRole = "source"
	dependencyBinding   dependencyInputRole = "binding"
)

type dependencyAcquisitionFailure struct {
	role    dependencyInputRole
	request string // Directory route or logical package path (the root for a source walk).
	entry   string // Entry established by this lookup. A PathError may name only the request.
	err     error
}

type dependencySourceMode uint8

const (
	skipDependencySources dependencySourceMode = iota
	readDependencySources
	verifyDependencySources // retain independent source failures during verification
)

func acquireDependencyDigests(fsys fs.FS, p *plan.Plan, planDigest string, sourceMode dependencySourceMode, bindingFiles map[string][]byte) (string, map[string]string, []error) {
	digest, bindings, failures := acquireDependencyInputs(fsys, p, planDigest, sourceMode, bindingFiles)
	var errs []error
	for _, failure := range failures {
		errs = append(errs, failure.err)
	}
	return digest, bindings, errs
}

// J19, J20, J38, J45: hash the plan, sources and bindings at G25 paths.
// D6: keep each binding acquisition failure in declaration order and return
// readable binding digests even when the tree digest is unavailable. Keep
// the bytes used for hashing when target decoding needs them.
// A verified graph input can reuse the plan digest and skip a source root
// whose failure the graph already reported or whose tree row is ineligible
// (J16, J45, D6).
func acquireDependencyInputs(fsys fs.FS, p *plan.Plan, planDigest string, sourceMode dependencySourceMode, bindingFiles map[string][]byte) (string, map[string]string, []dependencyAcquisitionFailure) {
	prefix := p.Package + "/"
	const planFile = "build.plan.json"
	files := make(map[string]string)
	var failures []dependencyAcquisitionFailure
	if planDigest != "" {
		files[prefix+planFile] = planDigest
	} else {
		if data, err := fs.ReadFile(fsys, planFile); err != nil {
			failures = append(failures, dependencyAcquisitionFailure{
				role: dependencyPlan, request: prefix + planFile, err: fmt.Errorf("%s: %w", prefix+planFile, err),
			})
		} else {
			files[prefix+planFile] = plan.FileDigest(data)
		}
	}
	bindings := make(map[string]string, len(p.Bindings))
	var failedBindings []string
	for _, logical := range logicalBindingPaths(p) {
		if planDigest != "" && logical == prefix+planFile {
			bindings[logical] = planDigest
			continue
		}
		data, err := readBinding(p, fsys, logical)
		if err != nil {
			failures = append(failures, dependencyAcquisitionFailure{
				role: dependencyBinding, request: logical, err: fmt.Errorf("binding %q: %w", logical, err),
			})
			failedBindings = append(failedBindings, logical)
			continue
		}
		digest := plan.FileDigest(data)
		bindings[logical] = digest
		files[logical] = digest
		if bindingFiles != nil {
			bindingFiles[logical] = data
		}
	}
	if sourceMode == skipDependencySources || (len(failures) != 0 && sourceMode != verifyDependencySources) {
		return "", bindings, failures
	}

	source := dependencyAcquisitionFailure{role: dependencySource, request: prefix + p.SourceRoot}
	if !utf8.ValidString(p.SourceRoot) || !plan.ValidPath(p.SourceRoot) {
		source.err = fmt.Errorf("source root %q: %w", source.request, inputfs.ErrPath)
		return "", bindings, append(failures, source)
	}
	failSource := func(entry string, err, resume error) error {
		failure := source
		failure.entry = entry
		failure.err = fmt.Errorf("source tree %q: %w", source.request, err)
		failures = append(failures, failure)
		if sourceMode == readDependencySources {
			return fs.SkipAll
		}
		return resume
	}
	// WalkDir reports errors through the callback. D6, J17: verification
	// continues across siblings, but a failed listing establishes no children.
	_ = fs.WalkDir(fsys, p.SourceRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d == nil { // The initial root lookup failed.
				return failSource("", err, nil)
			}
			return failSource(prefix+path, err, fs.SkipDir)
		}
		if path == p.SourceRoot && !d.IsDir() {
			return failSource(source.request, inputfs.ErrPath, nil)
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".pert") {
			return nil
		}
		logical := prefix + path
		if !utf8.ValidString(path) || !plan.ValidPath(path) {
			return failSource(logical, fmt.Errorf("%q: %w", logical, inputfs.ErrPath), nil)
		}
		// The binding already attempted the same exact file read.
		if _, ok := files[logical]; ok || slices.Contains(failedBindings, logical) {
			return nil
		}
		data, err := fs.ReadFile(fsys, path)
		if err != nil {
			return failSource(logical, err, nil)
		}
		files[logical] = plan.FileDigest(data)
		return nil
	})
	if len(failures) != 0 {
		return "", bindings, failures
	}
	return plan.TreeDigest(files), bindings, nil
}

type dependencyPinComparison struct {
	owner, route     string
	binding          string // Empty for the dependency tree keyed by owner.
	computed, pinned string
}

type dependencyPinMismatch struct {
	comparison dependencyPinComparison
	occurrence int // Index in the same result's occurrences.
}

type dependencyAcquisitionFinding struct {
	dependencyAcquisitionFailure
	owner, route string
	occurrence   int // Index in the same result's occurrences.
}

type dependencyPinResult struct {
	occurrences  []diag.Occurrence
	mismatches   []dependencyPinMismatch
	acquisitions []dependencyAcquisitionFinding
}

// J17, J46: the caller has already checked the lock's shape.
func (result *dependencyPinResult) verifyDependencyPins(lock *plan.Lock, pkgDir string, deps map[string]ResolvedDependency, bindingFiles map[string][]byte) {
	for _, name := range sortedKeys(deps) {
		dep := deps[name]
		fsys, _, failure := openDependencyDirectory(pkgDir, dep.Path)
		if failure.err != nil {
			result.addDependencyPinFindings(lock, name, dep.Path, "", nil, []dependencyAcquisitionFailure{failure})
			continue
		}
		digest, bindings, failures := acquireDependencyInputs(fsys, dep.Plan, "", verifyDependencySources, bindingFiles)
		result.addDependencyPinFindings(lock, name, dep.Path, digest, bindings, failures)
	}
}

// VerifyDependencyPinInputs checks independent dependency pins (J17, J38,
// J41, J45, J46, D6). Pass the same clean operational lock and canonical root
// used by CheckDependencyPinInputs. Keep graph, inventory and row findings
// separately. Use this on the diagnostic path only, in place of full
// verification. It supplies no target or publication inputs. A route that
// now identifies a different directory is returned as a gap.
func VerifyDependencyPinInputs(lock *plan.Lock, pkgDir string, inputs []plan.DependencyPinInput) (ds []diag.Occurrence, gaps []string) {
	result, gaps := verifyDependencyPinInputs(lock, pkgDir, inputs)
	return result.occurrences, gaps
}

func verifyDependencyPinInputs(lock *plan.Lock, pkgDir string, inputs []plan.DependencyPinInput) (result dependencyPinResult, gaps []string) {
	for _, input := range inputs {
		name := input.Plan.Package
		fsys, info, failure := openDependencyDirectory(pkgDir, input.Path)
		if failure.err != nil {
			result.addDependencyPinFindings(lock, name, input.Path, "", nil, []dependencyAcquisitionFailure{failure})
			continue
		}
		if !os.SameFile(info, input.Identity) {
			gaps = append(gaps, name)
			continue
		}
		sourceMode := skipDependencySources
		if input.TreeRowVerified && input.SourceRootAvailable {
			sourceMode = verifyDependencySources
		}
		digest, bindings, failures := acquireDependencyInputs(fsys, input.Plan, input.PlanDigest, sourceMode, nil)
		result.addDependencyPinFindings(lock, name, input.Path, digest, bindings, failures)
	}
	return result, gaps
}

// J17, D6: retain the operands of each mismatch beside its occurrence.
func (result *dependencyPinResult) compare(c dependencyPinComparison) {
	if c.pinned == "" || c.computed == c.pinned {
		return
	}
	var what string
	if c.binding == "" {
		what = "the dependency " + quote(c.owner) + " at " + quote(c.route)
	} else {
		what = "the binding file " + quote(c.binding)
	}
	result.mismatches = append(result.mismatches, dependencyPinMismatch{comparison: c, occurrence: len(result.occurrences)})
	result.occurrences = append(result.occurrences, occ("PLAN.0021", what+" has digest "+c.computed+", the lock pins "+c.pinned+" (J17)"))
}

func (result *dependencyPinResult) addDependencyPinFindings(lock *plan.Lock, name, path, digest string, bindings map[string]string, failures []dependencyAcquisitionFailure) {
	what := "the dependency " + quote(name) + " at " + quote(path)
	for _, failure := range failures {
		code := "PLAN.0020"
		if errors.Is(failure.err, inputfs.ErrPath) {
			code = "PLAN.0008"
		}
		result.acquisitions = append(result.acquisitions, dependencyAcquisitionFinding{
			dependencyAcquisitionFailure: failure, owner: name, route: path, occurrence: len(result.occurrences),
		})
		result.occurrences = append(result.occurrences, occ(code, what+" cannot be digested: "+failure.err.Error()+" (J38, J45)"))
	}
	if digest != "" {
		result.compare(dependencyPinComparison{owner: name, route: path, computed: digest, pinned: lock.Dependencies[name].Digest})
	}
	for _, logical := range sortedKeys(bindings) {
		result.compare(dependencyPinComparison{
			owner: name, route: path, binding: logical, computed: bindings[logical], pinned: lock.Bindings[logical],
		})
	}
}
