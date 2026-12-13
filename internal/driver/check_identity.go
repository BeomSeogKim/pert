package driver

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/source"
)

// V6, J20: hash source trees before module-name filtering and use owner
// paths for fixture trees.
func inputIdentity(fsys fs.FS, p *plan.Plan, planDigest, lockDigest string, packages ...plan.ResolvedPackage) (string, []error) {
	files, errs := inputFiles(fsys, p, planDigest, lockDigest, packages...)
	if len(errs) != 0 {
		return "", errs
	}
	return plan.TreeDigest(files), nil
}

// inputFiles maps the logical path of every V6 input file to its digest.
func inputFiles(fsys fs.FS, p *plan.Plan, planDigest, lockDigest string, packages ...plan.ResolvedPackage) (map[string]string, []error) {
	prefix := p.Package + "/"
	files := map[string]string{
		prefix + "build.plan.json": planDigest,
		prefix + "build.lock.json": lockDigest,
	}
	paths := slices.Concat(p.Bindings, p.Policy, p.Tests.Inputs)
	for _, b := range p.Benchmarks {
		paths = append(paths, b.Fixture)
	}
	// D6: a failed read must not hide other independent inputs.
	var errs []error
	unreadable := make(map[string]bool)
	for _, path := range paths {
		if unreadable[path] {
			continue
		}
		if err := addFileDigest(fsys, files, prefix, path); err != nil {
			unreadable[path] = true
			errs = append(errs, err)
		}
	}
	if err := addTreeDigests(fsys, files, prefix, p.SourceRoot, ".pert"); err != nil {
		errs = append(errs, err)
	}
	for _, rule := range slices.Sorted(maps.Keys(p.Fixtures)) {
		f := p.Fixtures[rule]
		for _, dir := range []string{f.Pass, f.Fail} {
			if err := addTreeDigests(fsys, files, prefix, dir, ""); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, f := range p.CompileFixtures {
		if err := addTreeDigests(fsys, files, prefix, f.Path, ""); err != nil {
			errs = append(errs, err)
		}
	}
	if len(packages) > 1 {
		for _, pkg := range packages[1:] {
			errs = append(errs, dependencyInputFiles(files, packages[0].Dir, pkg)...)
		}
	}
	if len(errs) != 0 {
		return nil, errs
	}
	return files, nil
}

// J5, V6: only the non-root plan, sources and bindings are inputs.
func dependencyInputFiles(files map[string]string, root string, pkg plan.ResolvedPackage) []error {
	fsys, err := dependencyFS(root, pkg.RelativePath)
	if err != nil {
		return []error{err}
	}
	prefix := pkg.Plan.Package + "/"
	var errs []error
	for _, name := range append([]string{"build.plan.json"}, pkg.Plan.Bindings...) {
		if err := addFileDigest(fsys, files, prefix, name); err != nil {
			errs = append(errs, fmt.Errorf("%s%s: %w", prefix, name, err))
		}
	}
	if err := addTreeDigests(fsys, files, prefix, pkg.Plan.SourceRoot, ".pert"); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", pkg.Plan.Package, err))
	}
	return errs
}

// P18, J35: the three groups are sorted separately. A rule fixture has its
// own package-relative paths and inherits the owner's lock, policy and bindings.
func policyIdentity(fsys fs.FS, p *plan.Plan, lockDigest string) string {
	digest, _ := policyDigest(fsys, p, lockDigest)
	return digest
}

func policyDigest(fsys fs.FS, p *plan.Plan, lockDigest string) (string, error) {
	prefix := p.Package + "/"
	files := make(map[string]string)
	if err := addFileDigests(fsys, files, prefix, p.Policy); err != nil {
		return "", err
	}
	fileLines := make([]string, 0, len(files))
	for path, digest := range files {
		fileLines = append(fileLines, "file "+digest+" "+path+"\n")
	}
	var fixtureLines, witnessLines []string
	if len(p.Fixtures) != 0 {
		if lockDigest == "" {
			return "", nil
		}
		if err := addFileDigests(fsys, files, prefix, p.Bindings); err != nil {
			return "", err
		}
		files[prefix+"build.lock.json"] = lockDigest
	}
	complete := true
	for _, rule := range slices.Sorted(maps.Keys(p.Fixtures)) {
		f := p.Fixtures[rule]
		id := p.Package + "::" + rule
		pass, err := ruleFixtureIdentity(fsys, f.Pass, prefix, files)
		if err != nil {
			return "", err
		}
		fail, err := ruleFixtureIdentity(fsys, f.Fail, prefix, files)
		if err != nil {
			return "", err
		}
		if pass == "" || fail == "" {
			complete = false
			continue
		}
		fixtureLines = append(fixtureLines, "fixture "+id+" pass "+pass+"\n", "fixture "+id+" fail "+fail+"\n")
		witnessLines = append(witnessLines, "witness "+id+" "+f.Witness+"\n")
	}
	if !complete {
		return "", nil
	}
	// P15, P18: stage 0 implements fact schema 1.0 and uses evaluator version 0.
	var record strings.Builder
	record.WriteString("pert-policy 1\nevaluator 0\nschema 1.0\n")
	for _, lines := range [][]string{fileLines, fixtureLines, witnessLines} {
		slices.Sort(lines)
		for _, line := range lines {
			record.WriteString(line)
		}
	}
	return plan.FileDigest([]byte(record.String())), nil
}

type ruleFixturePlanError struct {
	diagnostics []diag.Occurrence
}

func (e *ruleFixturePlanError) Error() string {
	return e.diagnostics[0].Msg
}

func ruleFixtureIdentity(fsys fs.FS, dir, prefix string, inherited map[string]string) (string, error) {
	fixture, err := fs.Sub(fsys, dir)
	if err != nil {
		return "", err
	}
	name := prefix + "build.plan.json"
	b, err := fs.ReadFile(fixture, "build.plan.json")
	if err != nil {
		return "", fmt.Errorf("fixture %q: %w", dir, err)
	}
	// J21: diagnose the plan at its owner-relative path even though the
	// isolated fixture digest uses the path relative to the fixture.
	p, ds := plan.Parse(&source.File{Path: prefix + dir + "/build.plan.json", Bytes: b})
	if len(ds) != 0 {
		return "", &ruleFixturePlanError{diagnostics: ds}
	}
	files := map[string]string{name: plan.FileDigest(b)}
	if err := addTreeDigests(fixture, files, prefix, p.SourceRoot, ".pert"); err != nil {
		return "", fmt.Errorf("fixture %q: %w", dir, err)
	}
	for path, digest := range inherited {
		if prior, ok := files[path]; ok && prior != digest {
			return "", nil // P18 has one record per distinct logical input path.
		}
		files[path] = digest
	}
	return plan.TreeDigest(files), nil
}

func addFileDigests(fsys fs.FS, files map[string]string, prefix string, paths []string) error {
	for _, path := range paths {
		if err := addFileDigest(fsys, files, prefix, path); err != nil {
			return err
		}
	}
	return nil
}

func addFileDigest(fsys fs.FS, files map[string]string, prefix, path string) error {
	logical := prefix + path
	if _, ok := files[logical]; ok {
		return nil
	}
	b, err := fs.ReadFile(fsys, path)
	if err != nil {
		return err
	}
	files[logical] = plan.FileDigest(b)
	return nil
}

func addTreeDigests(fsys fs.FS, files map[string]string, prefix, root, suffix string) error {
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root && !d.IsDir() {
			return &fs.PathError{Op: "open", Path: path, Err: inputfs.ErrPath}
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, suffix) {
			return nil
		}
		// G25, J20: a discovered path must be valid before it enters a digest.
		if !plan.ValidPath(path) {
			return &fs.PathError{Op: "validate", Path: path, Err: inputfs.ErrPath}
		}
		return addFileDigest(fsys, files, prefix, path)
	})
}

// D6, V6: prefer the source or policy reader's occurrence when it already
// reports this path and failure. A rule fixture keeps its own occurrences.
func (c *checkRun) inputErrorReported(err error, ds []diag.Occurrence) bool {
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		return false
	}
	logical := c.plan.Package + "/" + pathErr.Path
	if pathErr.Op == "validate" {
		moduleMsg := fmt.Sprintf("%q is not a module:", logical)
		return slices.ContainsFunc(ds, func(d diag.Occurrence) bool {
			return d.Code == "NAME.0011" && strings.HasPrefix(d.Msg, moduleMsg)
		})
	}
	code := inputCode(err, "PLAN.0022")
	sourceMsg := fmt.Sprintf("%q cannot be read: %v", logical, err)
	policyMsg := "Cannot read policy file " + logical + "."
	rootKindMsg := fmt.Sprintf("source root %q is not a directory", logical)
	if slices.ContainsFunc(ds, func(d diag.Occurrence) bool {
		return d.Code == code && (d.Msg == sourceMsg || d.Msg == policyMsg || d.Msg == rootKindMsg)
	}) {
		return true
	}
	for _, item := range c.items {
		if slices.ContainsFunc(item.Diagnostics, func(d diag.Occurrence) bool {
			return d.Code == code && d.Msg == sourceMsg
		}) {
			return true
		}
	}
	return false
}

// V8, V10, J18: the record identifies the pinned components even when J17
// cannot verify the installation on this host.
func toolchainIdentity(components map[string]string) string {
	lines := make([]string, 0, len(components))
	for name, digest := range components {
		lines = append(lines, "component "+digest+" "+name+"\n")
	}
	slices.Sort(lines)
	return plan.FileDigest([]byte(strings.Join(lines, "")))
}

// V7, V10, J19: target lines use the lock's descriptor pins and include every
// declared target. Neither configuration nor invocation metadata is an input.
func planIdentity(p *plan.Plan, lock *plan.Lock, inputs, toolchain, policy string) string {
	if inputs == "" || toolchain == "" || (len(p.Policy) != 0 && policy == "") {
		return ""
	}
	if len(p.Policy) == 0 {
		policy = "none"
	}
	lines := make([]string, 0, len(p.Targets))
	for _, target := range p.Targets {
		libc := target.MinLibc
		if libc == "" {
			libc = "-"
		}
		features := "-"
		if len(target.Features) != 0 {
			names := slices.Clone(target.Features)
			slices.Sort(names)
			features = strings.Join(names, ",")
		}
		lines = append(lines, strings.Join([]string{"target", target.ID, target.MinOS, libc, features, lock.Targets[target.ID]}, " "))
	}
	slices.Sort(lines)
	record := "pert-plan 1\ninput " + inputs + "\ntoolchain " + toolchain + "\npolicy " + policy + "\n" + strings.Join(lines, "\n") + "\n"
	return plan.FileDigest([]byte(record))
}
