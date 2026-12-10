package driver

import (
	"io/fs"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/policy"
	"pert/internal/source"
)

// Options configures CheckWith. The zero value is pert check itself.
type Options struct {
	// FactSource, when set, replaces the Pert source stages (load, lex,
	// parse, check and format) of the owner package and of every rule
	// fixture. Plan, lock, fixture discovery, policy parsing and
	// evaluation, identities and the result envelope are unchanged.
	FactSource FactSource
}

// FactSource supplies the schema 1.0 fact rows (P11-P14) of one target of
// the package whose build.plan.json is in pkgDir, which is the owner's
// directory or a rule fixture's. Module, span and site paths are G25
// logical paths under the owner package, as J21 gives them to fixture
// files; fixture markers are read from the files the Module rows name.
// The returned diagnostics are the check diagnostics of that target. The
// set is non-nil when err is nil; an error is reported as TOOL.0011 for
// the target, which is then not checked.
type FactSource func(pkgDir, target string) (*facts.Set, []diag.Occurrence, error)

// P9: policy evaluation reads fact rows from the source instead of the
// Pert checker; each target's own diagnostics stand for its check stage.
func (c *checkRun) checkFacts(targets []string, policies []*policy.File) []diag.Occurrence {
	c.failed = make(map[string]bool)
	c.checked = make(map[string]bool)
	c.factSets = make(map[string]*facts.Set, len(targets))
	done := c.measure("check")
	var checked []string
	var ds []diag.Occurrence
	for _, target := range targets {
		set, findings, err := c.factSource(c.dir, target)
		if err != nil {
			findings = inputError("TOOL.0011", "internal_failure", "The fact source failed: "+err.Error())
		} else {
			c.factSets[target] = set
			c.checked[target] = true
			checked = append(checked, target)
		}
		ds = append(ds, scopeDiagnostics(findings, []string{target})...)
	}
	done()
	ds = append(ds, c.evaluatePolicy(checked, policies, func(target string) *facts.Set { return c.factSets[target] })...)
	return scopeDiagnostics(ds, targets)
}

// J25: the module sources in which fixture markers are read, in bytewise
// order of logical path.
func (c *checkRun) moduleSources() []*source.File {
	var files []*source.File
	if c.factSource == nil {
		for _, mod := range c.program.Packages[0].Modules {
			files = append(files, mod.Src)
		}
		return files
	}
	var paths []string
	for _, set := range c.factSets {
		for _, mod := range set.Modules {
			paths = append(paths, mod.Path)
		}
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		name, ok := strings.CutPrefix(path, c.plan.Package+"/")
		if !ok {
			continue
		}
		if data, err := fs.ReadFile(c.fs, name); err == nil {
			files = append(files, &source.File{Path: path, Bytes: data})
		}
	}
	return files
}
