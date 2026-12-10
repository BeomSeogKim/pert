package policy

import (
	"fmt"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
	"pert/internal/syntax"
)

// Check reports the static errors of the policy files of package pkg
// (their parse trees, in plan order) in file order, then offset order.
//
// It implements P1 (one namespace, RULE.0013), P3 to P6 and P12 (relations,
// edges, fields and literals, RULE.0014), P5 (acyclic selectors,
// RULE.0015), P17 (an exemption names a rule, RULE.0016) and J32 (the
// shape of a trust SITE, RULE.0010). Paths are not resolved against the
// project; whether an exemption's rule is exemptible and whether its SITE
// resolves are questions of evaluation.
func Check(pkg string, files []*File) []diag.Occurrence {
	c := &checker{pkg: pkg, selectors: map[string]*selectorInfo{}, rules: map[string]bool{}}
	c.declare(files)
	for i, f := range files {
		if f == nil {
			continue
		}
		c.file = i
		for _, it := range f.Items {
			switch n := it.(type) {
			case *Selector:
				c.selector(n)
			case *Rule:
				c.rule(n)
			case *Exemption:
				c.exemption(n)
			}
		}
	}
	c.cycles()
	sort.SliceStable(c.out, func(i, j int) bool {
		a, b := c.out[i], c.out[j]
		if a.file != b.file {
			return a.file < b.file
		}
		return a.d.Span.(diag.Span).Start < b.d.Span.(diag.Span).Start
	})
	ds := make([]diag.Occurrence, len(c.out))
	for i, o := range c.out {
		ds[i] = o.d
	}
	return ds
}

type located struct {
	file int
	d    diag.Occurrence
}

// selectorInfo is the first declaration of a selector ID.
type selectorInfo struct {
	sel      *Selector
	file     int
	relation string // "Module", "Decl", or "" when the relation is unknown
}

type checker struct {
	pkg       string
	file      int
	selectors map[string]*selectorInfo // by ID; the first declaration wins
	rules     map[string]bool
	order     []*selectorInfo // first declarations, in file order
	out       []located
}

func (c *checker) report(code string, sp source.Span, format string, args ...any) {
	c.out = append(c.out, located{c.file, diag.At(code, diag.Error, sp, fmt.Sprintf(format, args...))})
}

// declare collects the selector and rule IDs of every file (P1), in plan
// order, and reports each repeated one at its later ID (RULE.0013).
func (c *checker) declare(files []*File) {
	seen := map[string]bool{}
	for i, f := range files {
		if f == nil {
			continue
		}
		c.file = i
		for _, it := range f.Items {
			var id *syntax.Ident
			switch n := it.(type) {
			case *Selector:
				id = n.ID
			case *Rule:
				id = n.ID
			}
			if id == nil {
				continue
			}
			if seen[id.Name] {
				c.report("RULE.0013", id.Sp, "%q is already declared as a selector or rule of this package.", id.Name)
				continue
			}
			seen[id.Name] = true
			switch n := it.(type) {
			case *Selector:
				info := &selectorInfo{sel: n, file: i}
				if n.Relation != nil && (n.Relation.Name == "Module" || n.Relation.Name == "Decl") {
					info.relation = n.Relation.Name
				}
				c.selectors[id.Name] = info
				c.order = append(c.order, info)
			case *Rule:
				c.rules[id.Name] = true
			}
		}
	}
}

// ctx is where a predicate is read: subject is the relation of the
// selector's or rule's subject, table the table of the current row.
type ctx struct{ subject, table string }

func (c *checker) selector(s *Selector) {
	if s.Relation != nil && s.Relation.Name != "Module" && s.Relation.Name != "Decl" {
		c.report("RULE.0014", s.Relation.Sp, "Unknown relation %q; expected Module or Decl.", s.Relation.Name)
		return
	}
	if s.Where != nil && s.Relation != nil {
		c.pred(s.Where, ctx{s.Relation.Name, s.Relation.Name})
	}
}

func (c *checker) rule(r *Rule) {
	info := c.selectors[r.Every.Name]
	if info == nil {
		c.report("RULE.0014", r.Every.Sp, "%q names no selector.", r.Every.Name)
		return
	}
	if info.relation != "" && r.Must != nil {
		c.pred(r.Must, ctx{info.relation, info.relation})
	}
}

func (c *checker) pred(p Pred, x ctx) {
	switch n := p.(type) {
	case *BinaryPred:
		c.pred(n.X, x)
		c.pred(n.Y, x)
	case *NotPred:
		c.pred(n.X, x)
	case *ParenPred:
		c.pred(n.X, x)
	case *UnderPred:
		if n.Field == nil {
			return
		}
		if f := c.field(n.Field, x); f != nil {
			switch f.Kind {
			case facts.ModuleRef, facts.DeclRef, facts.DeclOrUnknown:
			default:
				c.report("RULE.0014", n.Field.Sp, "under(%s, ...) needs a module or declaration field.", f.Name)
			}
		}
	case *InSelectorPred:
		info := c.selectors[n.ID.Name]
		switch {
		case info == nil:
			c.report("RULE.0014", n.ID.Sp, "%q names no selector.", n.ID.Name)
		case info.relation != "" && info.relation != x.subject:
			c.report("RULE.0014", n.ID.Sp, "Selector %q selects %s rows, not %s.", n.ID.Name, info.relation, x.subject)
		}
	case *ExistsPred:
		table, ok := facts.EdgeTable[n.Edge.Name]
		if !ok {
			c.report("RULE.0014", n.Edge.Sp, "Unknown edge %q.", n.Edge.Name)
			return
		}
		if !contains(facts.EdgeSubjects[n.Edge.Name], x.subject) {
			c.report("RULE.0014", n.Edge.Sp, "Edge %q does not take a %s subject.", n.Edge.Name, x.subject)
		}
		c.pred(n.P, ctx{x.subject, table})
	case *EqPred:
		c.compare(n.Field, []*syntax.Path{n.Value}, x)
	case *InPred:
		c.compare(n.Field, n.Values, x)
	case *FieldPred:
		if f := c.field(n.Field, x); f != nil && f.Kind != facts.Bool {
			c.report("RULE.0014", n.Field.Sp, "Field %q is not Boolean.", f.Name)
		}
	}
}

// field finds a field of the current row's table, reporting an unknown one.
func (c *checker) field(id *syntax.Ident, x ctx) *facts.Field {
	for _, f := range facts.Tables[x.table] {
		if f.Name == id.Name {
			return &f
		}
	}
	c.report("RULE.0014", id.Sp, "Table %s has no field %q.", x.table, id.Name)
	return nil
}

// compare checks `field == value` and `field in {values}` (P5, P6).
func (c *checker) compare(id *syntax.Ident, values []*syntax.Path, x ctx) {
	f := c.field(id, x)
	if f == nil {
		return
	}
	switch f.Kind {
	case facts.Enum:
		for _, v := range values {
			if len(v.Segs) != 1 || !contains(f.Enum, v.Segs[0].Name) {
				c.report("RULE.0014", v.Sp, "%q is not a value of %s.%s: %s.", pathText(v), x.table, f.Name, strings.Join(f.Enum, ", "))
			}
		}
	case facts.ModuleRef:
		// A module path has one segment or more (S19).
	case facts.DeclRef:
		for _, v := range values {
			if len(v.Segs) < 2 {
				c.report("RULE.0014", v.Sp, "%q is not a declaration path.", pathText(v))
			}
		}
	case facts.DeclOrUnknown:
		for _, v := range values {
			if len(v.Segs) < 2 && !(len(v.Segs) == 1 && v.Segs[0].Name == "unknown") {
				c.report("RULE.0014", v.Sp, "%q is neither a declaration path nor unknown.", pathText(v))
			}
		}
	default:
		c.report("RULE.0014", id.Sp, "Field %q cannot be compared with == or in.", f.Name)
	}
}

func pathText(p *syntax.Path) string {
	names := make([]string, len(p.Segs))
	for i, s := range p.Segs {
		names[i] = s.Name
	}
	return strings.Join(names, "::")
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// exemption checks the rule it names (RULE.0016) and its SITE (RULE.0010).
func (c *checker) exemption(e *Exemption) {
	if e.Rule != nil {
		n := len(e.Rule.Segs)
		name := e.Rule.Segs[n-1].Name
		qualifier := pathText(&syntax.Path{Segs: e.Rule.Segs[:n-1]})
		if (n > 1 && qualifier != c.pkg) || !c.rules[name] {
			c.report("RULE.0016", e.Rule.Sp, "%q names no rule of package %q.", pathText(e.Rule), c.pkg)
		}
	}
	s := e.Site
	if s == nil || s.Head != "trust" {
		return
	}
	if s.Kind != nil && !contains(facts.TrustKinds, s.Kind.Name) {
		c.report("RULE.0010", s.Sp, "%q is not a trust kind: %s.", s.Kind.Name, strings.Join(facts.TrustKinds, ", "))
		return
	}
	last := -1
	for _, a := range s.Authority {
		i := indexOf(facts.Authorities, a.Name)
		switch {
		case i < 0:
			c.report("RULE.0010", s.Sp, "%q is not an authority.", a.Name)
			return
		case i <= last:
			c.report("RULE.0010", s.Sp, "Authority %q repeats or is out of order; write each once, in the order %s.", a.Name, strings.Join(facts.Authorities, ", "))
			return
		}
		last = i
	}
}

func indexOf(list []string, s string) int {
	for i, e := range list {
		if e == s {
			return i
		}
	}
	return -1
}

// cycles reports each cycle of in_selector references (P5): one
// diagnostic per strongly connected component that holds a cycle, at the
// in_selector of the component's first selector in file order that
// continues the cycle.
func (c *checker) cycles() {
	edges := map[*selectorInfo][]*InSelectorPred{}
	for _, s := range c.order {
		collectRefs(s.sel.Where, &edges, s)
	}
	target := func(r *InSelectorPred) *selectorInfo { return c.selectors[r.ID.Name] }

	// Tarjan's algorithm over the first declarations.
	index := map[*selectorInfo]int{}
	low := map[*selectorInfo]int{}
	on := map[*selectorInfo]bool{}
	var stack []*selectorInfo
	var comps [][]*selectorInfo
	next := 0
	var visit func(v *selectorInfo)
	visit = func(v *selectorInfo) {
		next++
		index[v], low[v] = next, next
		stack = append(stack, v)
		on[v] = true
		for _, r := range edges[v] {
			w := target(r)
			if w == nil {
				continue
			}
			if index[w] == 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if on[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var comp []*selectorInfo
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			comps = append(comps, comp)
		}
	}
	for _, s := range c.order {
		if index[s] == 0 {
			visit(s)
		}
	}

	pos := map[*selectorInfo]int{}
	for i, s := range c.order {
		pos[s] = i
	}
	for _, comp := range comps {
		in := map[*selectorInfo]bool{}
		first := comp[0]
		for _, s := range comp {
			in[s] = true
			if pos[s] < pos[first] {
				first = s
			}
		}
		// The first in_selector of first that stays in the component.
		var start *InSelectorPred
		for _, r := range edges[first] {
			if w := target(r); w != nil && in[w] {
				start = r
				break
			}
		}
		if start == nil {
			continue // a single selector that does not refer to itself
		}
		// The shortest way back to first from the start's target.
		from := target(start)
		prev := map[*selectorInfo]*selectorInfo{from: nil}
		for queue := []*selectorInfo{from}; len(queue) > 0; queue = queue[1:] {
			for _, r := range edges[queue[0]] {
				if w := target(r); w != nil && in[w] {
					if _, seen := prev[w]; !seen {
						prev[w] = queue[0]
						queue = append(queue, w)
					}
				}
			}
		}
		path := []string{first.sel.ID.Name}
		var back []string
		for v := first; ; v = prev[v] {
			back = append([]string{v.sel.ID.Name}, back...)
			if v == from {
				break
			}
		}
		path = append(path, back...)
		c.file = first.file
		c.report("RULE.0015", start.Sp, "Selectors form a cycle: %s.", strings.Join(path, " -> "))
	}
}

// collectRefs gathers the in_selector uses of a selector's predicate in
// offset order.
func collectRefs(p Pred, edges *map[*selectorInfo][]*InSelectorPred, owner *selectorInfo) {
	switch n := p.(type) {
	case *BinaryPred:
		collectRefs(n.X, edges, owner)
		collectRefs(n.Y, edges, owner)
	case *NotPred:
		collectRefs(n.X, edges, owner)
	case *ParenPred:
		collectRefs(n.X, edges, owner)
	case *ExistsPred:
		collectRefs(n.P, edges, owner)
	case *InSelectorPred:
		(*edges)[owner] = append((*edges)[owner], n)
	}
}
