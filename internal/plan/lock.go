package plan

import (
	"bytes"
	"sort"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
)

// Lock is the value of one build.lock.json (J15-J19).
type Lock struct {
	Schema       string
	Toolchains   map[string]LockToolchain
	Targets      map[string]string // target ID -> descriptor digest
	Dependencies map[string]LockDependency
	Bindings     map[string]string // logical path (G25) -> digest

	// The spans CheckLock reports at.
	f        *source.File
	top      span                // the top-level object
	sections map[string]span     // section name -> span of its value
	keys     map[string]keySpans // section name -> entry key -> span of the key
	depPath  map[string]span     // dependency name -> span of its path value
}

type span struct{ start, end int }

type keySpans map[string]span

type LockToolchain struct {
	Version    string
	Components map[string]string // component name -> digest
}

type LockDependency struct{ Path, Digest string }

// entries reads an object whose keys have the form ok (code otherwise, at
// the key: PLAN.0008 for a path, PLAN.0005 for any other form), calls each for every such entry and returns the
// spans of their keys. It returns nil for a non-object.
func (c *checker) entries(n *node, ok func(string) bool, code, what string, each func(key string, v *node)) keySpans {
	if n.kind != kObj {
		c.mismatch(n, "expected an object, found "+n.kind.String())
		return nil
	}
	ks := keySpans{}
	for _, m := range n.mems {
		if !ok(m.key) {
			c.report(code, m.ks, m.ke, quote(m.key)+" is not "+what)
			continue
		}
		ks[m.key] = span{m.ks, m.ke}
		each(m.key, m.val)
	}
	return ks
}

// ParseLock reads the lock in f under J1, J2 and the lock schema. It returns
// the lock (nil when the schema version or the top level is unusable) and
// the diagnostics in increasing offset order.
func ParseLock(f *source.File) (*Lock, []diag.Occurrence) {
	b := f.Bytes
	whole := func(msg string) (*Lock, []diag.Occurrence) {
		return nil, []diag.Occurrence{diag.At("PLAN.0001", diag.Error,
			source.Span{File: f, Start: 0, End: len(b)}, msg)}
	}
	if bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")) {
		return whole("the lock starts with a byte-order mark")
	}
	if !utf8.Valid(b) {
		return whole("the lock is not UTF-8")
	}
	root, dups, err := parseJSON(f)
	if err != nil {
		return whole("the lock is not well-formed JSON")
	}
	if root.kind != kObj {
		return whole("the top level of the lock is not an object")
	}
	c := &checker{f: f, ds: dups}

	// J2: the schema is checked before any other key.
	schemaOK := false
	var schema string
	for _, m := range root.mems {
		if m.key != "schema" {
			continue
		}
		s, ok := c.form(m.val, isVersion, "a version such as \"1.0\"")
		if !ok {
			break
		}
		schema = s
		major, minor, _ := cutDot(s)
		if trimZeros(major) != "1" || trimZeros(minor) != "" {
			return nil, []diag.Occurrence{diag.At("PLAN.0006", diag.Error,
				source.Span{File: f, Start: m.val.start, End: m.val.end},
				"the schema "+quote(s)+" is not supported; this toolchain implements 1.0")}
		}
		schemaOK = true
	}
	l := &Lock{
		Schema:       schema,
		Toolchains:   map[string]LockToolchain{},
		Targets:      map[string]string{},
		Dependencies: map[string]LockDependency{},
		Bindings:     map[string]string{},
		f:            f,
		top:          span{root.start, root.end},
		sections:     map[string]span{},
		keys:         map[string]keySpans{},
		depPath:      map[string]span{},
	}
	got := c.object(root, []string{"schema", "toolchains", "targets", "dependencies", "bindings"},
		[]string{"schema", "toolchains", "targets"})
	for k, v := range got {
		l.sections[k] = span{v.start, v.end}
	}
	digest := func(n *node) (string, bool) { return c.form(n, isDigest, "a digest (X28)") }

	if v := got["toolchains"]; v != nil {
		l.keys["toolchains"] = c.entries(v, isName, "PLAN.0005", "a name", func(name string, tv *node) {
			tc := LockToolchain{Components: map[string]string{}}
			m := c.object(tv, []string{"version", "components"}, []string{"version", "components"})
			if x := m["version"]; x != nil {
				tc.Version, _ = c.str(x)
			}
			if x := m["components"]; x != nil {
				c.entries(x, isName, "PLAN.0005", "a name", func(comp string, dv *node) {
					if d, ok := digest(dv); ok {
						tc.Components[comp] = d
					}
				})
			}
			l.Toolchains[name] = tc
		})
	}
	if v := got["targets"]; v != nil {
		l.keys["targets"] = c.entries(v, isTargetID, "PLAN.0005", "a target ID (G1)", func(id string, tv *node) {
			m := c.object(tv, []string{"descriptor"}, []string{"descriptor"})
			if x := m["descriptor"]; x != nil {
				if d, ok := digest(x); ok {
					l.Targets[id] = d
				}
			}
		})
	}
	if v := got["dependencies"]; v != nil {
		l.keys["dependencies"] = c.entries(v, lex.IsIdent, "PLAN.0005", "an identifier", func(name string, dv *node) {
			m := c.object(dv, []string{"path", "digest"}, []string{"path", "digest"})
			var d LockDependency
			if x := m["path"]; x != nil {
				var ok bool
				if d.Path, ok = c.path(x, true); ok {
					l.depPath[name] = span{x.start, x.end}
				}
			}
			if x := m["digest"]; x != nil {
				d.Digest, _ = digest(x)
			}
			l.Dependencies[name] = d
		})
	}
	if v := got["bindings"]; v != nil {
		l.keys["bindings"] = c.entries(v, ValidPath, "PLAN.0008", "a path (G25)", func(path string, bv *node) {
			if d, ok := digest(bv); ok {
				l.Bindings[path] = d
			}
		})
	}

	sortLockDiags(c.ds)
	if !schemaOK {
		return nil, c.ds
	}
	return l, c.ds
}

// CheckLock checks the lock against the plan (J9, J16). deps maps every
// package of the resolved plan other than the root, transitive ones
// included, to its path relative to the root plan; bindings lists the
// logical paths of the binding files of every package. It returns
// PLAN.0018 diagnostics in increasing offset order.
func CheckLock(p *Plan, l *Lock, deps map[string]string, bindings []string) []diag.Occurrence {
	if l == nil {
		return nil
	}
	c := &checker{f: l.f}
	want := func(items []string) map[string]bool {
		m := map[string]bool{}
		for _, s := range items {
			m[s] = true
		}
		return m
	}
	var depNames, tids []string
	for name := range deps {
		depNames = append(depNames, name)
	}
	for _, t := range p.Targets {
		tids = append(tids, t.ID)
	}

	l.exact(c, "toolchains", "toolchain", want([]string{p.Toolchain}))
	l.exact(c, "targets", "target", want(tids))
	l.exact(c, "dependencies", "dependency", want(depNames))
	l.exact(c, "bindings", "binding", want(bindings))

	for _, name := range sortedKeys(l.depPath) {
		if w, ok := deps[name]; ok && l.Dependencies[name].Path != w {
			s := l.depPath[name]
			c.report("PLAN.0018", s.start, s.end, "the path of the dependency "+quote(name)+
				" is "+quote(l.Dependencies[name].Path)+", the plan resolves "+quote(w)+" (J16)")
		}
	}
	sortLockDiags(c.ds)
	return c.ds
}

// exact reports each entry of a section that the plan wants and the lock
// lacks, at the section's value or, when the section is absent, at the
// whole lock, and each entry the lock holds that the plan does not want,
// at its key (J16).
func (l *Lock) exact(c *checker, section, noun string, want map[string]bool) {
	have := l.keys[section]
	at, ok := l.sections[section]
	if !ok {
		at = l.top
	}
	for _, name := range sortedKeys(want) {
		if _, ok := have[name]; !ok {
			c.report("PLAN.0018", at.start, at.end, "the lock has no "+noun+" entry "+quote(name)+" (J16)")
		}
	}
	for _, name := range sortedKeys(have) {
		if !want[name] {
			s := have[name]
			c.report("PLAN.0018", s.start, s.end, "the lock has an extra "+noun+" entry "+quote(name)+" (J16)")
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// sortLockDiags orders diagnostics by increasing start offset.
func sortLockDiags(ds []diag.Occurrence) {
	sort.SliceStable(ds, func(i, j int) bool {
		return ds[i].Span.(diag.Span).Start < ds[j].Span.(diag.Span).Start
	})
}
