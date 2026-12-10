package driver

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/policy"
	"pert/internal/source"
)

type ruleFixture struct {
	rule, path, witness string // witness is set on the failing fixture
	plan                *plan.Plan
	fs                  fs.FS
}

// J21, J22: discover the declared IDs without opening fixture plans, so
// even an unavailable owner can retain pending item evidence.
func (c *checkRun) readFixtureMappings() {
	// plan.Parse applies defaults and stores the mappings in a map. The
	// validated bytes retain the execution order of the mapping entries.
	if len(c.plan.Fixtures) == 0 {
		return
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(c.planFile.Bytes, &fields)
	order := json.NewDecoder(bytes.NewReader(fields["fixtures"]))
	_, _ = order.Token() // {
	for order.More() {
		key, _ := order.Token()
		var value json.RawMessage
		_ = order.Decode(&value)
		rule := key.(string)
		mapping := c.plan.Fixtures[rule]
		c.fixtures = append(c.fixtures,
			ruleFixture{rule: rule, path: mapping.Pass},
			ruleFixture{rule: rule, path: mapping.Fail, witness: mapping.Witness})
	}
}

// J21–J23: validate declarations after pin verification and before source checking.
func (c *checkRun) validateFixtures() []diag.Occurrence {
	if len(c.fixtures) == 0 && len(c.plan.CompileFixtures) == 0 {
		return nil
	}
	paths := make([]string, 0, len(c.fixtures)+len(c.plan.CompileFixtures))
	counts := make(map[string]int)
	for _, fixture := range c.fixtures {
		paths = append(paths, fixture.path)
		counts[fixture.path]++
	}
	for _, fixture := range c.plan.CompileFixtures {
		paths = append(paths, fixture.Path)
		counts[fixture.Path]++
	}

	sourceRoot := c.ownerPath(c.plan.SourceRoot)
	policies := make([]string, 0, len(c.plan.Policy)*2)
	for _, path := range c.plan.Policy {
		policies = append(policies, path, c.ownerPath(path))
	}
	var ds []diag.Occurrence
	invalid := make(map[string]bool)
	for _, path := range paths {
		if invalid[path] {
			continue
		}
		var reason string
		switch {
		case counts[path] > 1:
			reason = "is listed more than once"
		case within(path, sourceRoot) || within(sourceRoot, path) ||
			within(path, c.plan.SourceRoot) || within(c.plan.SourceRoot, path):
			reason = "overlaps the owner's source root"
		case slices.ContainsFunc(policies, func(file string) bool { return within(file, path) }):
			reason = "contains an owner policy file"
		}
		if reason != "" {
			invalid[path] = true
			ds = append(ds, planFinding("PLAN.0024", c.planFile, "Fixture "+path+" "+reason+"."))
		}
	}
	for i := range c.fixtures {
		f := &c.fixtures[i]
		if !invalid[f.path] {
			ds = append(ds, c.readFixture(f, paths)...)
		}
	}
	return ds
}

// J3, G25: inspect directory entries to enforce exact spelling even on a
// case-insensitive filesystem, and keep fixture inputs inside their roots.
func exactFixturePath(fsys fs.FS, name string, directory bool) bool {
	parts := strings.Split(name, "/")
	dir := "."
	for i, part := range parts {
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			return false
		}
		index := slices.IndexFunc(entries, func(e fs.DirEntry) bool { return e.Name() == part })
		if index < 0 {
			return false
		}
		entry := entries[index]
		if i == len(parts)-1 && !directory {
			return entry.Type().IsRegular()
		}
		if !entry.IsDir() {
			return false
		}
		if dir == "." {
			dir = part
		} else {
			dir += "/" + part
		}
	}
	return true
}

func within(path, dir string) bool {
	return path == dir || dir == "." || strings.HasPrefix(path, dir+"/")
}

// J22: also detect owner paths that reach the fixture through a symlink.
func (c *checkRun) ownerPath(path string) string {
	root, err := filepath.EvalSymlinks(c.dir)
	if err != nil {
		return path
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return path
	}
	relative, err := filepath.Rel(root, resolved)
	if err != nil {
		return path
	}
	return filepath.ToSlash(relative)
}

func (c *checkRun) readFixture(f *ruleFixture, paths []string) []diag.Occurrence {
	const name = "build.plan.json"
	if !exactFixturePath(c.fs, f.path+"/"+name, false) {
		return []diag.Occurrence{planFinding("PLAN.0024", c.planFile, "Fixture "+f.path+" needs a local "+name+".")}
	}
	fixtureFS, err := fs.Sub(c.fs, f.path)
	if err != nil {
		return []diag.Occurrence{planFinding("PLAN.0024", c.planFile, "Cannot open fixture "+f.path+".")}
	}
	data, err := fs.ReadFile(fixtureFS, name)
	if err != nil {
		return []diag.Occurrence{planFinding("PLAN.0024", c.planFile, "Cannot read the plan of fixture "+f.path+".")}
	}
	file := &source.File{Path: c.plan.Package + "/" + f.path + "/" + name, Bytes: data}
	p, ds := plan.Parse(file)
	if p == nil {
		return ds
	}

	// J22, J23: the key itself is prohibited, including an empty value.
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(data, &fields)
	for _, key := range []string{"dependencies", "bindings", "products", "fixtures", "compile_fixtures", "tests", "benchmarks", "policy"} {
		if _, exists := fields[key]; exists {
			return []diag.Occurrence{planFinding("PLAN.0023", file, "A rule fixture plan cannot declare "+key+".")}
		}
	}
	if len(ds) != 0 {
		return ds
	}
	if p.Package != c.plan.Package || p.Toolchain != c.plan.Toolchain {
		return []diag.Occurrence{planFinding("PLAN.0023", file, "A rule fixture must use its owner's package and toolchain.")}
	}
	// J22: use the owner's settings for the fixture's target subset.
	for i, target := range p.Targets {
		index := slices.IndexFunc(c.plan.Targets, func(owner plan.Target) bool { return owner.ID == target.ID })
		if index < 0 {
			return []diag.Occurrence{planFinding("PLAN.0023", file, "Fixture target "+target.ID+" is absent from the owner plan.")}
		}
		p.Targets[i] = c.plan.Targets[index]
	}
	// G25: keep the source root relative to the fixture plan for checking.
	ownerSourceRoot := f.path + "/" + p.SourceRoot
	if !exactFixturePath(c.fs, ownerSourceRoot, true) {
		return []diag.Occurrence{planFinding("PLAN.0024", file, "The fixture source root must be a local directory under the fixture.")}
	}
	for _, other := range paths {
		if other != f.path && within(other, ownerSourceRoot) {
			return []diag.Occurrence{planFinding("PLAN.0024", file, "The fixture source root contains fixture "+other+".")}
		}
	}

	p.Bindings = c.plan.Bindings
	f.plan, f.fs = p, fixtureFS
	return nil
}

func planFinding(code string, file *source.File, msg string) diag.Occurrence {
	return diag.At(code, diag.Error, source.Span{File: file, End: len(file.Bytes)}, msg)
}

// J10, P16: the validated owner policy and its mapping must name the
// same rules. The child never validates its own absent mapping.
func (c *checkRun) checkFixtureRules(files []*policy.File) []diag.Occurrence {
	rules := make(map[string]bool)
	for _, file := range files {
		for _, item := range file.Items {
			if rule, ok := item.(*policy.Rule); ok {
				rules[rule.ID.Name] = true
			}
		}
	}
	var ds []diag.Occurrence
	names := slices.AppendSeq(slices.Collect(maps.Keys(rules)), maps.Keys(c.plan.Fixtures))
	slices.Sort(names)
	for _, rule := range slices.Compact(names) {
		_, mapped := c.plan.Fixtures[rule]
		switch {
		case !rules[rule]:
			ds = append(ds, planFinding("PLAN.0015", c.planFile, "Fixture mapping names undeclared rule "+rule+"."))
		case !mapped:
			ds = append(ds, planFinding("PLAN.0015", c.planFile, "No fixture mapping for rule "+rule+"."))
		}
	}
	return ds
}
