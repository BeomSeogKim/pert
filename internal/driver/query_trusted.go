package driver

import (
	"slices"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
	"pert/internal/syntax"
)

// siteKey is a J33 site span: one site, however many targets classify it.
type siteKey struct {
	path       string
	start, end int
}

func keyOf(sp source.Span) siteKey {
	return siteKey{sp.File.Path, sp.Start, sp.End}
}

// trustedSitesAnswer resolves the selector of query trusted-sites (D24)
// and answers it. A source position selects the declaration or module it
// resolves to, at. A bare ID denotes the declaration with exactly that ID
// or the subtree of modules whose IDs equal it or start with it followed by
// "::"; it is ambiguous, TOOL.0003, when it matches more than one
// declaration or both a declaration and a nonempty subtree.
func (q *queryRun) trustedSitesAnswer(id string, at check.Object, findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	if at != nil {
		_, module := at.(*check.ModuleObj)
		rows, complete := q.trustedSites(id, module)
		return "answered", rows, complete, findings
	}
	decls := 0
	for _, d := range q.set.Decls {
		if d.ID == id {
			decls++
		}
	}
	subtree := false
	for _, m := range q.set.Modules {
		subtree = subtree || m.ID == id || strings.HasPrefix(m.ID, id+"::")
	}
	switch {
	case decls > 1, decls == 1 && subtree:
		return "invalid_invocation", []queryRow{}, false, append(findings,
			inputError("TOOL.0003", "invalid_invocation", "The trusted-sites selector "+id+" matches "+ambiguity(decls, subtree)+".")...)
	case decls == 0 && !subtree:
		return "absent", []queryRow{}, true, findings
	}
	rows, complete := q.trustedSites(id, decls == 0)
	return "answered", rows, complete, findings
}

func ambiguity(decls int, subtree bool) string {
	if subtree {
		return "both a declaration and a module subtree"
	}
	return strconv.Itoa(decls) + " declarations"
}

// trustedSites answers query trusted-sites (A17) for a declaration ID or,
// with module, for a module ID: one row per Trust row of the queried
// target whose owner is that declaration or lies in that module or a
// module below it, in the order of check.Facts, and then one row with the
// counts of unique sites and of unknown foreign bodies. The collection is
// incomplete when a selected sites edge set is (P24) or a site ID is
// unavailable (A33); a site keeps an ID that the evidence fixes either way.
func (q *queryRun) trustedSites(id string, module bool) ([]queryRow, bool) {
	selected := func(owner string) bool {
		return owner == id || module && strings.HasPrefix(owner, id+"::")
	}
	siteID := q.siteIDs()
	attrs := q.declAttrs()
	callee := make(map[siteKey]string)
	for _, c := range q.set.Calls {
		callee[keyOf(c.Site)] = c.To
	}

	rows := []queryRow{}
	complete := true
	for key := range q.set.Incomplete {
		if key.Edge == "sites" && selected(key.Owner) {
			complete = false
		}
	}
	unique := make(map[siteKey]bool)
	foreign := make(map[string]bool)
	for _, t := range q.set.Trusts {
		if !selected(t.Owner) {
			continue
		}
		k := keyOf(t.Site)
		unique[k] = true
		sid := siteID(t)
		if _, ok := sid.(diag.Unavailable); ok {
			complete = false
		}
		// A34, A11-A13: the declared obligation texts that apply at the
		// site, each with its attribute, or the primitive's obligations.
		obligations := []map[string]any{}
		attr := func(owner, name string, provisions ...string) {
			if text, ok := check.AttrText(attrs[owner], name); ok {
				obligations = append(obligations, map[string]any{
					"attribute": name, "text": text, "provisions": provisions,
				})
			}
		}
		data := map[string]any{"kind": t.Kind, "owner": t.Owner}
		switch t.Kind {
		case "trusted_fn":
			attr(t.Owner, "trusted", "A11")
			// A12: a host caller of the export keeps this precondition.
			attr(t.Owner, "unsafe_call", "A12")
		case "unchecked_op":
			data["primitive"] = t.Primitive
			for _, o := range check.PrimitiveObligations(t.Primitive) {
				obligations = append(obligations, map[string]any{
					"kind": o.Kind, "text": o.Text, "provisions": o.Provisions,
				})
			}
		case "foreign_call":
			to := callee[k]
			data["callee"] = to
			foreign[to] = true
			attr(to, "unsafe_call", "A12", "A13")
		}
		data["obligations"] = obligations
		data["assumptions"] = t.Assumptions // P26
		rows = append(rows, q.row(sid, diag.FromSource(t.Site), data))
	}
	rows = append(rows, q.row(id, unavailable("not_observable"), map[string]any{
		"unique_sites": len(unique), "unknown_foreign_bodies": len(foreign),
	}))
	return rows, complete
}

// siteIDs returns the A32 site ID of a Trust row. The index counts the
// distinct site spans of one owner and kind classified on any declared
// target of the plan (J33), ordered by start offset and then by decreasing
// end offset (D3). A33: the ID is unavailable when the owner is not one
// declaration, when a declared target was not checked, or when the owner
// failed checking on some declared target and the site does not start
// before the offset from which a site of that target could be missing
// (check.SitesUncertainFrom); a site before it keeps its index.
func (q *queryRun) siteIDs() func(facts.Trust) any {
	type group struct{ owner, kind string }
	spans := make(map[group][]siteKey)
	uncertain := make(map[string]int)
	var missing diag.Unavailable
	for _, t := range q.c.targets() {
		if !q.c.checked[t] {
			missing = unavailable("stage_not_reached")
			continue
		}
		set := q.set
		if t != q.target {
			set = check.Facts(q.c.programFor(t), t)
		}
		for _, tr := range set.Trusts {
			g := group{tr.Owner, tr.Kind}
			if tr.Kind != "trusted_fn" && !slices.Contains(spans[g], keyOf(tr.Site)) {
				spans[g] = append(spans[g], keyOf(tr.Site))
			}
		}
		for owner, from := range check.SitesUncertainFrom(q.c.programFor(t), t) {
			if prev, ok := uncertain[owner]; !ok || from < prev {
				uncertain[owner] = from
			}
		}
	}
	for _, s := range spans {
		slices.SortFunc(s, func(a, b siteKey) int {
			if a.start != b.start {
				return a.start - b.start
			}
			return b.end - a.end
		})
	}
	decls := make(map[string]int)
	for _, d := range q.set.Decls {
		decls[d.ID]++
	}
	return func(t facts.Trust) any {
		if decls[t.Owner] > 1 {
			return unavailable("not_observable")
		}
		if t.Kind == "trusted_fn" {
			return t.Owner + " trusted_fn"
		}
		if missing.Reason != "" {
			return missing
		}
		if from, ok := uncertain[t.Owner]; ok && t.Site.Start >= from {
			return unavailable("not_observable")
		}
		i := slices.Index(spans[group{t.Owner, t.Kind}], keyOf(t.Site))
		return t.Owner + " " + t.Kind + " #" + strconv.Itoa(i)
	}
}

// declAttrs maps the D23 ID of every function and foreign declaration in
// the checked packages to its attributes.
func (q *queryRun) declAttrs() map[string][]*syntax.Attr {
	attrs := make(map[string][]*syntax.Attr)
	for _, pkg := range q.program().Packages {
		for _, m := range pkg.Modules {
			for _, decl := range m.File.Decls {
				switch d := decl.(type) {
				case *syntax.FnDecl:
					attrs[m.Path+"::"+d.Name.Name] = d.Attrs
				case *syntax.ExternDecl:
					attrs[m.Path+"::"+d.Name.Name] = d.Attrs
				}
			}
		}
	}
	return attrs
}
