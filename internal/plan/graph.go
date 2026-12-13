package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"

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
	g := resolveGraph(root, dir, GraphPins, true)
	if g.Outcome != "" {
		return nil, g.Outcome, g.Diagnostics
	}
	return g.packages(), "", nil
}

// GraphMode selects the acquisition diagnostics for declared graph inputs.
type GraphMode uint8

const (
	GraphPins     GraphMode = iota // J45 verification or creation inputs
	GraphOrdinary                  // J40 non-pinned inputs
)

// GraphEdge identifies a declared dependency edge.
type GraphEdge struct{ From, Name, Path string }

// GraphConflict records the two directory observations behind a J4 conflict.
type GraphConflict struct {
	Edge      GraphEdge
	PriorName string
	Prior     fs.FileInfo
	Found     fs.FileInfo
}

// A graph source-root failure belongs to the dependency acquisition at index.
// The reader reports the whole request and need not identify a failed component.
type graphSourceRootFailure struct {
	index   int
	edge    GraphEdge
	route   graphPath
	request string
	err     error
}

// A graph plan read failure records the original J45 read at its diagnostic index.
type graphPlanReadFailure struct {
	index   int
	edge    GraphEdge
	route   graphPath
	request string
	err     error
}

// GraphEvidence separates declarations and directory observations from complete
// resolution. Unresolved contains reachable acquisition failures that can
// still supply declarations. Diagnostics retains findings even for closed edges.
type GraphEvidence struct {
	RootDir     string
	Outcome     string
	Diagnostics []diag.Occurrence
	Unresolved  []GraphEdge
	Conflicts   []GraphConflict

	root               *Plan
	mode               GraphMode
	byName             map[string]*graphNode
	established        map[string]*graphNode
	open               bool
	sourceRootFailures []graphSourceRootFailure
	planReadFailures   []graphPlanReadFailure
}

// ResolveGraphEvidence resolves a successfully parsed root plan. RootDir is
// the canonical root directory when acquired. The evidence is a read-only
// observation of this traversal, including on failure.
func ResolveGraphEvidence(root *Plan, dir string, mode GraphMode) GraphEvidence {
	g := resolveGraph(root, dir, mode, false)
	return g.GraphEvidence
}

// SourceRootFailure returns the original GraphPins source-root lookup for the
// given index in Diagnostics. Base and route are the reader base and its
// relative dependency directory. A nil error means no source-root lookup
// failed at that index.
func (g GraphEvidence) SourceRootFailure(index int) (edge GraphEdge, base, route, request string, err error) {
	for _, failure := range g.sourceRootFailures {
		if failure.index == index {
			return failure.edge, failure.route.base, failure.route.name, failure.request, failure.err
		}
	}
	return GraphEdge{}, "", "", "", nil
}

// PlanReadFailure returns the original GraphPins dependency plan read failure
// for the given index in Diagnostics. Base and route are the reader base and
// its relative dependency directory. A nil error means no plan read failed
// at that index.
func (g GraphEvidence) PlanReadFailure(index int) (edge GraphEdge, base, route, request string, err error) {
	for _, failure := range g.planReadFailures {
		if failure.index == index {
			return failure.edge, failure.route.base, failure.route.name, failure.request, failure.err
		}
	}
	return GraphEdge{}, "", "", "", nil
}

// Declaration returns the validated root or a matching plan observed by the
// walk. It can return a plan whose J4 identity was not established.
func (g GraphEvidence) Declaration(name string) *Plan {
	if g.root != nil && name == g.root.Package {
		return g.root
	}
	if node := g.byName[name]; node != nil {
		return node.Plan
	}
	return nil
}

// Identity returns the directory identity for an unambiguous reachable J4
// package. A conflicting route cannot supply identity for a lock comparison.
func (g GraphEvidence) Identity(name string) fs.FileInfo {
	if node := g.established[name]; node != nil {
		return node.info
	}
	return nil
}

// DependencyPinInput is the evidence for one established supplier (J4, J16).
// PlanDigest hashes the plan bytes validated by this traversal. When
// SourceRootAvailable is false, the graph already reported the acquisition
// failure. TreeRowVerified records successful J45 verification of a present
// dependency row. Its bindings can be acquired independently of either
// condition (J16, J38, D6).
type DependencyPinInput struct {
	Plan                *Plan
	Path                string
	Identity            fs.FileInfo
	PlanDigest          string
	SourceRootAvailable bool
	TreeRowVerified     bool
}

// CheckDependencyPinInputs runs the required-row path checks once and returns
// their outcome and diagnostics separately from eligible digest inputs.
// Pass a clean operational lock and fresh GraphPins evidence. Binding
// suppliers need an established identity and a proved graph route. The
// dependency row's identity check gates only the tree digest. Report route
// gaps separately from V4 findings. This view can contain individual
// suppliers on graph failure and cannot authorize target use.
func CheckDependencyPinInputs(l *Lock, g GraphEvidence) (outcome string, ds []diag.Occurrence, inputs []DependencyPinInput, gaps []string) {
	if l == nil || !l.checkedForms || g.mode != GraphPins || g.RootDir == "" {
		return "", nil, nil, nil
	}
	verified := make(map[string]bool)
	outcome, ds = checkDependencyLockPaths(l, g, verified)
	for _, name := range sortedKeys(g.established) {
		if name == g.root.Package {
			continue
		}
		node := g.established[name]
		if node.pinPath == "" {
			gaps = append(gaps, name)
			continue
		}
		inputs = append(inputs, DependencyPinInput{
			Plan: node.Plan, Path: node.pinPath, Identity: node.info,
			PlanDigest: node.planDigest, SourceRootAvailable: node.sourceRootAvailable,
			TreeRowVerified: verified[name],
		})
	}
	return outcome, ds, inputs, gaps
}

// PinPackages returns the complete graph in legacy package order with proved
// graph routes for reopening pin inputs, independent of any lock row.
func (g GraphEvidence) PinPackages() (packages []ResolvedPackage, gaps []string) {
	return g.routedPackages(false)
}

// WriterPackages returns the complete graph with the J36 writer spelling for
// each dependency. Both routed views return nil packages on any graph failure
// or if any required route is unproved. For a successful graph with unproved
// routes, gaps lists the affected package names.
func (g GraphEvidence) WriterPackages() (packages []ResolvedPackage, gaps []string) {
	return g.routedPackages(true)
}

func (g GraphEvidence) routedPackages(writer bool) ([]ResolvedPackage, []string) {
	if g.Outcome != "" || g.RootDir == "" || g.open {
		return nil, nil
	}
	packages := g.packages()
	var gaps []string
	for i := 1; i < len(packages); i++ {
		pkg := &packages[i]
		node := g.byName[pkg.Plan.Package]
		route := node.pinPath
		if writer {
			route = node.writerPath
		}
		if route == "" {
			gaps = append(gaps, pkg.Plan.Package)
			continue
		}
		pkg.RelativePath = route
		pkg.Dir = filepath.Join(g.RootDir, filepath.FromSlash(route))
	}
	if len(gaps) != 0 {
		return nil, gaps
	}
	return packages, nil
}

func (g GraphEvidence) packages() []ResolvedPackage {
	packages := []ResolvedPackage{g.byName[g.root.Package].ResolvedPackage}
	for _, name := range sortedKeys(g.byName) {
		if name != g.root.Package {
			packages = append(packages, g.byName[name].ResolvedPackage)
		}
	}
	return packages
}

func resolveGraph(root *Plan, dir string, mode GraphMode, legacy bool) *graphResolver {
	g := &graphResolver{
		GraphEvidence: GraphEvidence{root: root, mode: mode, byName: make(map[string]*graphNode)},
		legacy:        legacy,
	}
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
		for _, name := range sortedKeys(root.Dependencies) {
			g.Unresolved = append(g.Unresolved, GraphEdge{root.Package, name, root.Dependencies[name].Path})
		}
		g.open = len(g.Unresolved) != 0
		return g
	}

	g.RootDir = absolute
	g.walk(&graphNode{
		ResolvedPackage: ResolvedPackage{Plan: root, Dir: absolute, RelativePath: "."},
		info:            info,
	}, graphPath{base: absolute, name: "."})
	g.checkOverlaps(g.packages())
	if !legacy {
		g.establishSuppliers()
	}
	return g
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
	info                fs.FileInfo
	active              bool
	disputed            bool
	children            []string
	pinPath, writerPath string
	planDigest          string
	sourceRootAvailable bool
}

type graphResolver struct {
	GraphEvidence
	legacy  bool
	pending []GraphEdge
}

func (g *graphResolver) walk(node *graphNode, loc graphPath) {
	node.active = true
	g.byName[node.Plan.Package] = node
	for _, name := range sortedKeys(node.Plan.Dependencies) {
		written := node.Plan.Dependencies[name].Path
		edge := GraphEdge{node.Plan.Package, name, written}
		if g.resolveDependency(edge, loc.dependency(written)) {
			node.children = append(node.children, name)
		}
	}
	node.active = false
}

// J16: a second route to an established name supplies no additional legal
// declarations. Keep the failed edge's diagnostic and visit the established
// plan's own edges independently. A disputed name cannot establish a chain
// of suppliers until another unambiguous chain reaches them.
func (g *graphResolver) establishSuppliers() {
	g.established = make(map[string]*graphNode)
	var visit func(string)
	visit = func(name string) {
		if _, seen := g.established[name]; seen {
			return
		}
		node := g.byName[name]
		if node.disputed && name != g.root.Package {
			g.open = true
			return
		}
		g.established[name] = node
		for _, child := range node.children {
			visit(child)
		}
	}
	visit(g.root.Package)
	for _, edge := range g.pending {
		if g.established[edge.From] != nil && g.established[edge.Name] == nil {
			g.Unresolved = append(g.Unresolved, edge)
		}
	}
	g.open = g.open || len(g.Unresolved) != 0
}

// J4, G7, J40, J45
func (g *graphResolver) resolveDependency(edge GraphEdge, loc graphPath) bool {
	name := edge.Name
	inputs := inputfs.Dir(loc.base)
	info, err := directoryInfo(inputs, loc.name)
	if err != nil {
		g.unread(edge, err, "package directory")
		return false
	}
	dir := filepath.Join(loc.base, filepath.FromSlash(loc.name))
	prior := g.byName[name]
	if prior != nil && os.SameFile(prior.info, info) {
		if prior.active {
			g.report("PLAN.0010", "invalid_invocation", "A dependency cycle returns to package "+quote(name)+" (J4).")
			return false
		}
		g.recordRoutes(prior, loc, dir)
		return true
	}
	if prior == nil {
		for other, known := range g.byName {
			if os.SameFile(known.info, info) {
				g.Conflicts = append(g.Conflicts, GraphConflict{edge, other, known.info, info})
				g.nameMismatch(name, other)
				return false
			}
		}
	}

	const planFile = "build.plan.json"
	planRequest := path.Join(loc.name, planFile)
	data, err := inputs.ReadFile(planRequest)
	if err != nil {
		index := len(g.Diagnostics)
		g.unread(edge, err, planFile)
		if !g.legacy && g.mode == GraphPins {
			g.planReadFailures = append(g.planReadFailures, graphPlanReadFailure{
				index: index, edge: edge, route: loc, request: planRequest, err: err,
			})
		}
		return false
	}
	p, ds := parsePlan(&source.File{Path: name + "/" + planFile, Bytes: data}, true)
	if len(ds) != 0 {
		g.Outcome = "invalid_invocation"
		g.Diagnostics = append(g.Diagnostics, ds...)
		return false
	}
	if p.Package != name {
		g.nameMismatch(name, p.Package)
		return false
	}
	// J4: only a validated matching plan can dispute a prior directory.
	if prior != nil {
		prior.disputed = true
		g.Conflicts = append(g.Conflicts, GraphConflict{edge, name, prior.info, info})
		g.report("PLAN.0009", "invalid_invocation", "Package "+quote(name)+" names more than one directory (J4).")
		return false
	}

	node := &graphNode{ResolvedPackage: ResolvedPackage{Plan: p, Dir: dir}, info: info}
	if g.legacy {
		relative := relativePackagePath(g.RootDir, dir)
		if relative == "" {
			g.report("PLAN.0008", "invalid_invocation", "Cannot express the directory of "+quote(name)+" relative to the root (J3).")
			return false
		}
		node.RelativePath = relative
	}
	g.recordRoutes(node, loc, dir)
	request := path.Join(loc.name, p.SourceRoot)
	_, err = directoryInfo(inputs, request)
	if !g.legacy && g.mode == GraphPins {
		node.planDigest = FileDigest(data)
		node.sourceRootAvailable = err == nil
	}
	if err != nil {
		index := len(g.Diagnostics)
		g.missingInput(err, name, "source root "+quote(p.SourceRoot))
		if !g.legacy && g.mode == GraphPins {
			g.sourceRootFailures = append(g.sourceRootFailures, graphSourceRootFailure{
				index: index, edge: edge, route: loc, request: request, err: err,
			})
		}
	}
	g.checkTargets(p)
	g.walk(node, loc)
	return true
}

// J3, J16: preserve the legacy relative spelling, including reentry by
// basename for a bare ancestor.
func relativePackagePath(root, dir string) string {
	relative, err := filepath.Rel(root, dir)
	relative = filepath.ToSlash(relative)
	if path.Base(relative) == ".." {
		relative += "/../" + filepath.Base(dir)
	}
	if err != nil || !isDepPath(relative) {
		return ""
	}
	return relative
}

func (g *graphResolver) recordRoutes(node *graphNode, loc graphPath, dir string) {
	if g.legacy {
		return
	}
	// Preserve the exact suffix of the observed edge for pin reads.
	climb, err := filepath.Rel(g.RootDir, loc.base)
	pin := loc.name
	if climb != "." {
		pin = filepath.ToSlash(climb) + "/" + pin
	}
	pinProved := err == nil && routeMatches(g.RootDir, pin, node.info)
	if pinProved && (node.pinPath == "" || pin < node.pinPath) {
		node.pinPath = pin
	}

	writer := writerCandidate(g.RootDir, dir)
	if writer == "" || node.writerPath != "" && node.writerPath <= writer {
		return
	}
	writerProved := pinProved
	if writer != pin {
		writerProved = routeMatches(g.RootDir, writer, node.info)
	}
	if writerProved {
		node.writerPath = writer
	}
}

// J36: compare exact components, leaving at least one dependency component
// for the suffix even when the dependency is an ancestor.
func writerCandidate(root, dir string) string {
	volume := filepath.VolumeName(root)
	if volume != filepath.VolumeName(dir) {
		return ""
	}
	components := func(dir string) []string {
		return strings.FieldsFunc(filepath.ToSlash(dir[len(volume):]), func(r rune) bool { return r == '/' })
	}
	rootChain, depChain := components(root), components(dir)
	if len(depChain) == 0 {
		return ""
	}
	common := 0
	for common < len(rootChain) && common < len(depChain)-1 && rootChain[common] == depChain[common] {
		common++
	}
	return strings.Repeat("../", len(rootChain)-common) + strings.Join(depChain[common:], "/")
}

func routeMatches(root, written string, want fs.FileInfo) bool {
	if !isDepPath(written) {
		return false
	}
	info, err := openDependencyPath(root, written)
	return err == nil && os.SameFile(info, want)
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

// J45: visit each actual parent, then exact-open the unchecked suffix.
func openDependencyPath(root, written string) (fs.FileInfo, error) {
	for strings.HasPrefix(written, "../") {
		parent := filepath.Dir(root)
		if parent == root {
			return nil, fs.ErrNotExist
		}
		if err := checkParentStep(root, parent); err != nil {
			return nil, err
		}
		root, written = parent, written[3:]
	}
	return directoryInfo(inputfs.Dir(root), written)
}

// J45: Darwin can open the directory but reject the concatenated pathname.
// Its volume/file ID spelling lets the kernel resolve a literal ".." with
// the same search checks, and both ends must match the canonical pathname.
func checkParentStep(dir, parent string) error {
	_, err := os.Stat(dir + string(filepath.Separator) + "..")
	if runtime.GOOS != "darwin" || !errors.Is(err, syscall.ENAMETOOLONG) {
		return err
	}
	child, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !child.IsDir() {
		return fs.ErrNotExist
	}
	// Darwin FileInfo.Sys is *syscall.Stat_t. That type is unavailable on
	// some other platforms, so read its two fields only on this fallback.
	stat := reflect.Indirect(reflect.ValueOf(child.Sys()))
	if stat.Kind() != reflect.Struct {
		return fs.ErrNotExist
	}
	dev, ino := stat.FieldByName("Dev"), stat.FieldByName("Ino")
	if !dev.CanInt() || !ino.CanUint() {
		return fs.ErrNotExist
	}
	byID := fmt.Sprintf("/.vol/%d/%d", uint32(dev.Int()), ino.Uint())
	alias, err := os.Lstat(byID)
	if err != nil {
		return err
	}
	if !os.SameFile(alias, child) {
		return fs.ErrNotExist
	}
	reached, err := os.Lstat(byID + "/..")
	if err != nil {
		return err
	}
	expected, err := os.Lstat(parent)
	if err != nil {
		return err
	}
	if !expected.IsDir() || !os.SameFile(reached, expected) {
		return fs.ErrNotExist
	}
	return nil
}

func (g *graphResolver) unread(edge GraphEdge, err error, what string) {
	if !g.legacy {
		g.pending = append(g.pending, edge)
	}
	g.missingInput(err, edge.Name, what)
}

func (g *graphResolver) missingInput(err error, name, what string) {
	code, rule := "PLAN.0020", "J45"
	if g.mode == GraphOrdinary {
		code, rule = "PLAN.0022", "J40"
	}
	if errors.Is(err, inputfs.ErrPath) {
		code = "PLAN.0008"
	}
	g.report(code, "missing_prerequisite", "Cannot resolve "+what+" for dependency "+quote(name)+" ("+rule+").")
}

func (g *graphResolver) report(code, outcome, msg string) {
	if g.Outcome == "" || outcome == "invalid_invocation" {
		g.Outcome = outcome
	}
	g.Diagnostics = append(g.Diagnostics, diag.Occurrence{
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
