package plan

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/source"
)

// ResolvedPackage is a package in the local dependency graph (J4, J5).
type ResolvedPackage struct {
	Plan         *Plan
	Dir          string // absolute package directory
	RelativePath string // "." for the root, a root-relative dep-path otherwise (J16)
}

// ResolveGraph resolves the dependencies of a successfully parsed root plan.
// On success it returns the root followed by dependencies in package-name
// order. On failure it returns no packages, a V4 outcome and diagnostics.
func ResolveGraph(root *Plan, dir string) ([]ResolvedPackage, string, []diag.Occurrence) {
	g := graphResolver{root: root, byName: make(map[string]*graphNode)}
	absolute, err := filepath.Abs(dir)
	if err == nil {
		absolute, err = filepath.EvalSymlinks(absolute)
	}
	var info fs.FileInfo
	if err == nil {
		absolute = directorySpelling(absolute)
		info, err = directoryInfo(inputfs.Dir(absolute), ".")
	}
	if err != nil {
		g.report("PLAN.0022", "missing_prerequisite", "Cannot resolve the root package directory.")
		return nil, "missing_prerequisite", g.diagnostics
	}

	g.walk(ResolvedPackage{Plan: root, Dir: absolute, RelativePath: "."}, info, graphPath{base: absolute, name: "."})
	packages := []ResolvedPackage{g.byName[root.Package].ResolvedPackage}
	for _, name := range sortedKeys(g.byName) {
		if name != root.Package {
			packages = append(packages, g.byName[name].ResolvedPackage)
		}
	}
	g.checkOverlaps(packages)
	// V4: a malformed plan wins over an unavailable pin input.
	if g.invalid {
		return nil, "invalid_invocation", g.diagnostics
	}
	if len(g.diagnostics) != 0 {
		return nil, "missing_prerequisite", g.diagnostics
	}
	return packages, "", nil
}

// J44: the caller's root may use an alias on a case-insensitive filesystem.
// Use entry spelling so a dependency that reenters through an ancestor
// compares in the same namespace. Ancestors that cannot be listed are
// still usable as part of the trusted root path.
func directorySpelling(dir string) string {
	parent := filepath.Dir(dir)
	if parent == dir {
		return dir
	}
	parent = directorySpelling(parent)
	name := filepath.Base(dir)
	dir = filepath.Join(parent, name)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return dir
	}
	for _, entry := range entries {
		if entry.Name() == name {
			return dir
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		return dir
	}
	for _, entry := range entries {
		if entry.IsDir() {
			if candidate, err := entry.Info(); err == nil && os.SameFile(info, candidate) {
				return filepath.Join(parent, entry.Name())
			}
		}
	}
	return dir
}

// graphPath keeps the checked portion of a dependency path below the root
// package or one of its ancestors (J3, B-4). The leading "../" prefix of a
// dependency path changes the base only after consuming the checked portion.
type graphPath struct {
	base, name string
}

func (p graphPath) dependency(written string) graphPath {
	for strings.HasPrefix(written, "../") {
		written = written[3:]
		if p.name == "." {
			p.base = filepath.Dir(p.base)
		} else {
			p.name = path.Dir(p.name)
		}
	}
	p.name = path.Join(p.name, written)
	return p
}

type graphNode struct {
	ResolvedPackage
	info   fs.FileInfo
	active bool
}

type graphResolver struct {
	root        *Plan
	byName      map[string]*graphNode
	invalid     bool
	diagnostics []diag.Occurrence
}

func (g *graphResolver) walk(pkg ResolvedPackage, info fs.FileInfo, loc graphPath) {
	node := &graphNode{ResolvedPackage: pkg, info: info, active: true}
	g.byName[pkg.Plan.Package] = node
	for _, name := range sortedKeys(pkg.Plan.Dependencies) {
		g.resolveDependency(name, loc.dependency(pkg.Plan.Dependencies[name].Path))
	}
	node.active = false
}

// J4, G7, J45
func (g *graphResolver) resolveDependency(name string, loc graphPath) {
	inputs := inputfs.Dir(loc.base)
	info, err := directoryInfo(inputs, loc.name)
	if err != nil {
		g.missingPin(err, name, "package directory")
		return
	}
	if prior := g.byName[name]; prior != nil {
		switch {
		case !os.SameFile(prior.info, info):
			g.report("PLAN.0009", "invalid_invocation", "Package "+quote(name)+" names more than one directory (J4).")
		case prior.active:
			g.report("PLAN.0010", "invalid_invocation", "A dependency cycle returns to package "+quote(name)+" (J4).")
		}
		return
	}
	for other, prior := range g.byName {
		if os.SameFile(prior.info, info) {
			g.nameMismatch(name, other)
			return
		}
	}

	const planFile = "build.plan.json"
	data, err := inputs.ReadFile(path.Join(loc.name, planFile))
	if err != nil {
		g.missingPin(err, name, planFile)
		return
	}
	p, ds := parsePlan(&source.File{Path: name + "/" + planFile, Bytes: data}, true)
	if len(ds) != 0 {
		g.invalid = true
		g.diagnostics = append(g.diagnostics, ds...)
		return
	}
	if p.Package != name {
		g.nameMismatch(name, p.Package)
		return
	}

	dir := filepath.Join(loc.base, filepath.FromSlash(loc.name))
	relative, err := filepath.Rel(g.byName[g.root.Package].Dir, dir)
	relative = filepath.ToSlash(relative)
	// J3, J16: a dep-path needs a named component after its "../" prefix.
	// For an ancestor, step up once more and reenter by its exact name.
	if path.Base(relative) == ".." {
		relative += "/../" + filepath.Base(dir)
	}
	if err != nil || !isDepPath(relative) {
		g.report("PLAN.0008", "invalid_invocation", "Cannot express the directory of "+quote(name)+" relative to the root (J3).")
		return
	}
	if _, err := directoryInfo(inputs, path.Join(loc.name, p.SourceRoot)); err != nil {
		g.missingPin(err, name, "source root "+quote(p.SourceRoot))
	}
	g.checkTargets(p)
	g.walk(ResolvedPackage{Plan: p, Dir: dir, RelativePath: relative}, info, loc)
}

func (g *graphResolver) nameMismatch(edge, actual string) {
	g.report("PLAN.0009", "invalid_invocation", "Dependency "+quote(edge)+" names the directory of package "+quote(actual)+" (J4).")
}

func directoryInfo(inputs *inputfs.Reader, name string) (fs.FileInfo, error) {
	dir, err := inputs.OpenDir(name)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Stat()
}

func (g *graphResolver) missingPin(err error, name, what string) {
	code := "PLAN.0020"
	if errors.Is(err, inputfs.ErrPath) {
		code = "PLAN.0008"
	}
	g.report(code, "missing_prerequisite", "Cannot resolve "+what+" for dependency "+quote(name)+" (J45).")
}

func (g *graphResolver) report(code, outcome, msg string) {
	if outcome == "invalid_invocation" {
		g.invalid = true
	}
	g.diagnostics = append(g.diagnostics, diag.Occurrence{
		Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: outcome}, Msg: msg,
	})
}

// J5, J7: the comparison is with the root target for every dependency.
func (g *graphResolver) checkTargets(dep *Plan) {
	for _, root := range g.root.Targets {
		i := slices.IndexFunc(dep.Targets, func(t Target) bool { return t.ID == root.ID })
		context := " for target " + quote(root.ID) + " in dependency " + quote(dep.Package) + " (J5)."
		if i < 0 {
			g.report("PLAN.0011", "invalid_invocation", "A root target is missing"+context)
			continue
		}
		t := dep.Targets[i]
		if CompareVersions(t.MinOS, root.MinOS) > 0 {
			g.report("PLAN.0012", "invalid_invocation", "The minimum OS exceeds the root floor"+context)
		}
		if CompareVersions(t.MinLibc, root.MinLibc) > 0 {
			g.report("PLAN.0012", "invalid_invocation", "The minimum libc exceeds the root floor"+context)
		}
		for _, feature := range t.Features {
			if !slices.Contains(root.Features, feature) {
				g.report("PLAN.0012", "invalid_invocation", "Feature "+quote(feature)+" is absent from the root plan"+context)
			}
		}
	}
}

type packagePaths struct {
	dir, source string
	fixtures    []string
}

// J21, J44: compare paths relative to their declaring packages without
// acquiring any fixture inputs.
func pathsOf(pkg ResolvedPackage) packagePaths {
	dir := filepath.ToSlash(pkg.Dir)
	p := packagePaths{dir: dir, source: path.Join(dir, pkg.Plan.SourceRoot)}
	for _, fixture := range pkg.Plan.Fixtures {
		p.fixtures = append(p.fixtures, path.Join(dir, fixture.Pass), path.Join(dir, fixture.Fail))
	}
	for _, fixture := range pkg.Plan.CompileFixtures {
		p.fixtures = append(p.fixtures, path.Join(dir, fixture.Path))
	}
	return p
}

func (g *graphResolver) checkOverlaps(packages []ResolvedPackage) {
	paths := make([]packagePaths, len(packages))
	for i, pkg := range packages {
		paths[i] = pathsOf(pkg)
		for j := range i {
			if paths[i].overlaps(paths[j]) || paths[j].overlaps(paths[i]) {
				g.report("PLAN.0008", "invalid_invocation", "Packages "+quote(packages[j].Plan.Package)+
					" and "+quote(pkg.Plan.Package)+" overlap a source or fixture directory (J44).")
			}
		}
	}
}

func (a packagePaths) overlaps(b packagePaths) bool {
	if atOrBelow(a.dir, b.source) || atOrBelow(a.source, b.source) {
		return true
	}
	for _, fixture := range b.fixtures {
		if atOrBelow(a.dir, fixture) || atOrBelow(a.source, fixture) || atOrBelow(fixture, a.source) {
			return true
		}
	}
	return false
}

func atOrBelow(child, dir string) bool {
	return child == dir || strings.HasPrefix(child, strings.TrimSuffix(dir, "/")+"/")
}
