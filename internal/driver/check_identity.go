package driver

import (
	"io/fs"
	"slices"
	"strings"

	"pert/internal/plan"
	"pert/internal/source"
)

// V6, J20: this check slice resolves only the root package. Hash the source
// tree before module-name filtering, and use owner paths for fixture trees.
func inputIdentity(fsys fs.FS, p *plan.Plan, planDigest, lockDigest string) string {
	files, err := inputFiles(fsys, p, planDigest, lockDigest)
	if err != nil {
		return ""
	}
	return plan.TreeDigest(files)
}

// inputFiles maps the logical path of every V6 input file to its digest.
func inputFiles(fsys fs.FS, p *plan.Plan, planDigest, lockDigest string) (map[string]string, error) {
	prefix := p.Package + "/"
	files := map[string]string{
		prefix + "build.plan.json": planDigest,
		prefix + "build.lock.json": lockDigest,
	}
	paths := slices.Concat(p.Bindings, p.Policy, p.Tests.Inputs)
	for _, b := range p.Benchmarks {
		paths = append(paths, b.Fixture)
	}
	if err := addFileDigests(fsys, files, prefix, paths); err != nil {
		return nil, err
	}
	if err := addTreeDigests(fsys, files, prefix, p.SourceRoot, ".pert"); err != nil {
		return nil, err
	}
	for _, f := range p.Fixtures {
		for _, dir := range []string{f.Pass, f.Fail} {
			if err := addTreeDigests(fsys, files, prefix, dir, ""); err != nil {
				return nil, err
			}
		}
	}
	for _, f := range p.CompileFixtures {
		if err := addTreeDigests(fsys, files, prefix, f.Path, ""); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// P18, J35: the three groups are sorted separately. A rule fixture has its
// own package-relative paths and inherits the owner's lock, policy and bindings.
func policyIdentity(fsys fs.FS, p *plan.Plan, lockDigest string) string {
	prefix := p.Package + "/"
	files := make(map[string]string)
	if addFileDigests(fsys, files, prefix, p.Policy) != nil {
		return ""
	}
	fileLines := make([]string, 0, len(files))
	for path, digest := range files {
		fileLines = append(fileLines, "file "+digest+" "+path+"\n")
	}
	var fixtureLines, witnessLines []string
	if len(p.Fixtures) != 0 {
		if lockDigest == "" || addFileDigests(fsys, files, prefix, p.Bindings) != nil {
			return ""
		}
		files[prefix+"build.lock.json"] = lockDigest
	}
	for rule, f := range p.Fixtures {
		id := p.Package + "::" + rule
		pass := ruleFixtureIdentity(fsys, f.Pass, prefix, files)
		fail := ruleFixtureIdentity(fsys, f.Fail, prefix, files)
		if pass == "" || fail == "" {
			return ""
		}
		fixtureLines = append(fixtureLines, "fixture "+id+" pass "+pass+"\n", "fixture "+id+" fail "+fail+"\n")
		witnessLines = append(witnessLines, "witness "+id+" "+f.Witness+"\n")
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
	return plan.FileDigest([]byte(record.String()))
}

func ruleFixtureIdentity(fsys fs.FS, dir, prefix string, inherited map[string]string) string {
	fixture, err := fs.Sub(fsys, dir)
	if err != nil {
		return ""
	}
	name := prefix + "build.plan.json"
	b, err := fs.ReadFile(fixture, "build.plan.json")
	if err != nil {
		return ""
	}
	p, ds := plan.Parse(&source.File{Path: name, Bytes: b})
	if len(ds) != 0 {
		return ""
	}
	files := map[string]string{name: plan.FileDigest(b)}
	if addTreeDigests(fixture, files, prefix, p.SourceRoot, ".pert") != nil {
		return ""
	}
	for path, digest := range inherited {
		if prior, ok := files[path]; ok && prior != digest {
			return "" // P18 has one record per distinct logical input path.
		}
		files[path] = digest
	}
	return plan.TreeDigest(files)
}

func addFileDigests(fsys fs.FS, files map[string]string, prefix string, paths []string) error {
	for _, path := range paths {
		logical := prefix + path
		if _, ok := files[logical]; ok {
			continue
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		files[logical] = plan.FileDigest(b)
	}
	return nil
}

func addTreeDigests(fsys fs.FS, files map[string]string, prefix, root, suffix string) error {
	return fs.WalkDir(fsys, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root && !d.IsDir() {
			return fs.ErrInvalid
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, suffix) {
			return nil
		}
		return addFileDigests(fsys, files, prefix, []string{path})
	})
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
