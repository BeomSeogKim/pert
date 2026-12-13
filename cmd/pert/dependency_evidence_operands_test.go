package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type dependencyEvidenceClaim struct {
	Package string                        `json:"package"`
	Paths   []dependencyEvidenceClaimPath `json:"paths"`
}

type dependencyEvidenceClaimPath struct {
	Path        string  `json:"path"`
	Key         *[2]int `json:"key"`
	Edge        *[2]int `json:"edge"`
	Target      string  `json:"target"`
	Declaration [2]int  `json:"declaration"`
}

type dependencyEvidencePlan struct {
	Schema       string
	Package      string
	Toolchain    string
	SourceRoot   string `json:"source_root"`
	Bindings     []string
	Dependencies map[string]struct{ Path string }
}

type dependencyEvidenceLockInputs struct {
	Targets      map[string]struct{ Descriptor string }
	Toolchains   map[string]struct{ Components map[string]string }
	Dependencies map[string]struct{ Path, Digest string }
	Bindings     map[string]string
}

type dependencyEvidenceProof struct {
	app, toolchain string
	plans          map[string]dependencyEvidencePlan
	claims         map[string]map[string]bool
	routes         map[string][]string
	suppliers      map[string]string
	lock           *dependencyEvidenceLockInputs
	installed      map[string]string
}

// J4, J16: read the fixture graph independently of the compiler, including
// claim edges below disputed packages, then restrict the supplier routes.
func newDependencyEvidenceProof(t *testing.T, root string) *dependencyEvidenceProof {
	t.Helper()
	proof := &dependencyEvidenceProof{
		app:       filepath.Join(root, "app"),
		toolchain: filepath.Join(root, "tc"),
		plans:     make(map[string]dependencyEvidencePlan),
		claims:    make(map[string]map[string]bool),
		routes:    make(map[string][]string),
		suppliers: make(map[string]string),
	}
	var project dependencyEvidencePlan
	dependencyEvidenceInputJSON(t, filepath.Join(proof.app, "build.plan.json"), &project)

	var visit func(string, dependencyEvidencePlan)
	visit = func(dir string, pkg dependencyEvidencePlan) {
		if _, seen := proof.plans[dir]; seen {
			return
		}
		proof.plans[dir] = pkg
		if proof.claims[pkg.Package] == nil {
			proof.claims[pkg.Package] = make(map[string]bool)
		}
		proof.claims[pkg.Package][dir] = true
		for name, edge := range pkg.Dependencies {
			child := path.Join(dir, edge.Path)
			raw, err := os.ReadFile(filepath.Join(proof.app, child, "build.plan.json"))
			var plan dependencyEvidencePlan
			if err != nil || json.Unmarshal(raw, &plan) != nil || plan.Schema != "1.0" || plan.Package != name {
				continue
			}
			if !dependencyEvidenceHasEntry(proof.app, path.Join(child, "build.plan.json")) {
				continue
			}
			proof.routes[dir] = append(proof.routes[dir], child)
			visit(child, plan)
		}
	}
	visit(".", project)

	eligible := make(map[string]map[string]bool)
	visited := make(map[string]bool)
	var collect func(string)
	collect = func(dir string) {
		if visited[dir] {
			return
		}
		visited[dir] = true
		for _, child := range proof.routes[dir] {
			name := proof.plans[child].Package
			if name != project.Package {
				if eligible[name] == nil {
					eligible[name] = make(map[string]bool)
				}
				eligible[name][child] = true
			}
			if len(proof.claims[name]) == 1 {
				collect(child)
			}
		}
	}
	collect(".")
	for name, dirs := range eligible {
		if len(dirs) == 1 {
			for dir := range dirs {
				proof.suppliers[name] = dir
			}
		}
	}
	return proof
}

func dependencyEvidenceHasEntry(root, rel string) bool {
	dir := root
	for _, element := range strings.Split(rel, "/") {
		if element == "." || element == ".." || element == "" {
			return false
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return false
		}
		at := slices.IndexFunc(entries, func(entry fs.DirEntry) bool {
			return entry.Name() == element && entry.Type()&os.ModeSymlink == 0
		})
		if at < 0 {
			return false
		}
		dir = filepath.Join(dir, element)
	}
	return true
}

// J4: retain the offsets of both source claims independently of the CLI.
// No prescribed placement of a claim in the rendered diagnostic is assumed.
func (p *dependencyEvidenceProof) checkClaims(t *testing.T, claims []dependencyEvidenceClaim) {
	t.Helper()
	seen := make(map[string]bool)
	for _, claim := range claims {
		if seen[claim.Package] {
			t.Fatalf("duplicate claim evidence for %q", claim.Package)
		}
		seen[claim.Package] = true
		dirs := make(map[string]bool)
		for _, source := range claim.Paths {
			targetPlan := path.Join(source.Target, "build.plan.json")
			name := p.locationString(t, targetPlan, source.Declaration)
			if name != claim.Package || !p.claims[claim.Package][source.Target] {
				t.Fatalf("unestablished claim %q at %s: %q", claim.Package, targetPlan, name)
			}
			dirs[source.Target] = true
			if source.Key == nil || source.Edge == nil {
				if source.Key != nil || source.Edge != nil || source.Target != "." || source.Path != targetPlan {
					t.Fatalf("invalid root claim for %q: %+v", claim.Package, source)
				}
				continue
			}
			owner := path.Dir(source.Path)
			key := p.locationString(t, source.Path, *source.Key)
			written := p.locationString(t, source.Path, *source.Edge)
			if path.Base(source.Path) != "build.plan.json" || key != claim.Package || p.plans[owner].Dependencies[key].Path != written ||
				path.Join(owner, written) != source.Target || !slices.Contains(p.routes[owner], source.Target) {
				t.Fatalf("unestablished claim edge for %q at %s to %s", claim.Package, source.Path, source.Target)
			}
		}
		if len(dirs) < 2 || !maps.Equal(dirs, p.claims[claim.Package]) {
			t.Fatalf("claim directories for %q: evidence %v, reachable claims %v", claim.Package, dirs, p.claims[claim.Package])
		}
	}
	for name, dirs := range p.claims {
		if len(dirs) > 1 && !seen[name] {
			t.Fatalf("missing source claim evidence for %q: %v", name, dirs)
		}
	}
}

func (p *dependencyEvidenceProof) locationString(t *testing.T, file string, span [2]int) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(p.app, file))
	if err != nil {
		t.Fatal(err)
	}
	if span[0] < 0 || span[0] >= span[1] || span[1] > len(raw) {
		t.Fatalf("invalid source range %v in %s", span, file)
	}
	var value string
	if err := json.Unmarshal(raw[span[0]:span[1]], &value); err != nil {
		t.Fatalf("decode quoted source token in %s at %v: %v", file, span, err)
	}
	return value
}

// J16, J38, D6: prove the direct legal leaf supplier and independently
// inspect the missing declared terminal. Creation has no old-pin operand.
func (p *dependencyEvidenceProof) checkMissingBinding(t *testing.T, binding string) {
	t.Helper()
	dir, logical, _ := strings.Cut(binding, "/")
	name, member, _ := strings.Cut(logical, "/")
	edge, direct := p.plans["."].Dependencies[name]
	pkg := p.plans[dir]
	if !direct || path.Clean(edge.Path) != dir || p.suppliers[name] != dir ||
		pkg.Package != name || !slices.Contains(pkg.Bindings, member) {
		t.Fatalf("binding %s is not declared by a legal direct supplier", binding)
	}
	terminal := path.Join(dir, member)
	parent := path.Dir(terminal)
	if !dependencyEvidenceHasEntry(p.app, parent) {
		t.Fatalf("missing parent for exact binding lookup: %s", parent)
	}
	entries, err := os.ReadDir(filepath.Join(p.app, parent))
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(entries, func(entry fs.DirEntry) bool { return entry.Name() == path.Base(terminal) }) {
		t.Fatalf("declared binding terminal exists: %s", terminal)
	}
}

type dependencyEvidenceManifestSets struct {
	Installed []string
	Locked    []string
}

// J17, J19, J20, J37: derive operands from the fixture files and the
// unchanged input lock. These checks do not take the rendered Msg as input.
func (p *dependencyEvidenceProof) checkOperand(t *testing.T, code, role string, raw json.RawMessage, ineligible bool) {
	t.Helper()
	if code != "PLAN.0019" && code != "PLAN.0021" {
		if len(raw) != 0 && string(raw) != "null" {
			t.Fatalf("unexpected pin or manifest operands for %s %s", code, role)
		}
		return
	}
	if p.lock == nil {
		p.lock = new(dependencyEvidenceLockInputs)
		dependencyEvidenceInputJSON(t, filepath.Join(p.app, "build.lock.json"), p.lock)
		dependencyEvidenceInputJSON(t, filepath.Join(p.toolchain, "components.json"), &p.installed)
	}
	project := p.plans["."]
	components := p.lock.Toolchains[project.Toolchain].Components
	kind, subject, _ := strings.Cut(role, " ")
	if code == "PLAN.0019" {
		var want dependencyEvidenceManifestSets
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("manifest operands for %s: %v", role, err)
		}
		got := dependencyEvidenceManifestSets{slices.Sorted(maps.Keys(p.installed)), slices.Sorted(maps.Keys(components))}
		extra := strings.TrimPrefix(role, "installed extra ")
		_, actual := p.installed[extra]
		_, locked := components[extra]
		if !slices.Equal(got.Installed, want.Installed) || !slices.Equal(got.Locked, want.Locked) ||
			extra == role || !actual || locked {
			t.Fatalf("manifest operands for %s: got %+v, want %+v", role, got, want)
		}
		return
	}
	var want [2]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("pin operands for %s: %v", role, err)
	}
	var computed, pinned string
	switch kind {
	case "component":
		dir, ok := p.installed[subject]
		if !ok {
			t.Fatalf("no installed component %s", subject)
		}
		computed = dependencyEvidenceHashTree(t, filepath.Join(p.toolchain, dir), "", "", nil)
		pinned = components[subject]
	case "descriptor":
		computed = dependencyEvidenceHashTree(t, filepath.Join(p.toolchain, "targets", subject), "", "", nil)
		pinned = p.lock.Targets[subject].Descriptor
	case "tree":
		dir := p.supplierDir(t, subject, ineligible)
		row := p.lock.Dependencies[subject]
		if row.Path == "" || filepath.Join(p.app, row.Path) != filepath.Join(p.app, dir) {
			t.Fatalf("dependency row path %q is not supplier %s", row.Path, dir)
		}
		pkg := p.plans[dir]
		source := pkg.SourceRoot
		if source == "" {
			source = "src"
		}
		members := append([]string{"build.plan.json"}, pkg.Bindings...)
		computed = dependencyEvidenceHashTree(t, filepath.Join(p.app, dir), source, subject, members)
		pinned = row.Digest
	case "binding":
		pkg, member, ok := strings.Cut(subject, "/")
		dir := p.supplierDir(t, pkg, ineligible)
		if !ok || !slices.Contains(p.plans[dir].Bindings, member) {
			t.Fatalf("binding %s was not declared by package at %s", subject, dir)
		}
		computed = dependencyEvidenceDigestFile(t, filepath.Join(p.app, dir, member))
		pinned = p.lock.Bindings[subject]
	default:
		t.Fatalf("unrecognized pin role %q", role)
	}
	got := [2]string{computed, pinned}
	if pinned == "" || computed == pinned || got != want {
		t.Fatalf("pin operands for %s: got %v, want distinct %v", role, got, want)
	}
}

func (p *dependencyEvidenceProof) supplierDir(t *testing.T, name string, ineligible bool) string {
	t.Helper()
	if name == p.plans["."].Package && !ineligible {
		return "."
	}
	dir, legal := p.suppliers[name]
	if ineligible {
		// The archived spurious comparison names an established binding
		// reached only below a disputed prefix. Recompute its arithmetic
		// without admitting the package as an eligible supplier.
		claims := p.claims[name]
		if legal || len(claims) != 1 {
			t.Fatalf("unproved barred supplier %q: legal=%t, claims=%v", name, legal, claims)
		}
		for candidate := range claims {
			return candidate
		}
	}
	if !legal {
		t.Fatalf("no legal supplier for %s", name)
	}
	return dir
}

func dependencyEvidenceInputJSON(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, dst)
	}
	if err != nil {
		t.Fatalf("decode fixture input %s: %v", path, err)
	}
}

func dependencyEvidenceDigestFile(t *testing.T, path string) string {
	t.Helper()
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read digest input %s: %v", path, err)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(bytes))
}

// J19, J20: source is empty for a toolchain tree and relative to root for
// a package tree, where only .pert files and explicit members participate.
func dependencyEvidenceHashTree(t *testing.T, root, source, pkg string, members []string) string {
	t.Helper()
	files := make(map[string]bool)
	for _, member := range members {
		files[member] = true
	}
	err := fs.WalkDir(os.DirFS(root), path.Join(".", source), func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && (source == "" || path.Ext(name) == ".pert") {
			files[name] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk digest tree %s: %v", root, err)
	}
	lines := make([]string, 0, len(files))
	for name := range files {
		logical := name
		if pkg != "" {
			logical = path.Join(pkg, name)
		}
		digest := dependencyEvidenceDigestFile(t, filepath.Join(root, name))
		lines = append(lines, fmt.Sprintf("file %s %s\n", digest, logical))
	}
	slices.Sort(lines)
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(strings.Join(lines, ""))))
}
