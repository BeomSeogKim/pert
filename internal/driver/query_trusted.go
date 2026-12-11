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

// trustedSites answers query trusted-sites (A17) for a declaration ID or,
// with module, for a module ID: one row per Trust row of the queried
// target whose owner is that declaration or lies in that module or a
// module below it, in the order of check.Facts, and then one row with the
// counts of unique sites and of unknown foreign bodies. The collection is
// incomplete when a selected sites edge set is (P24) or a site ID is
// unavailable (A33).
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
		// A11-A13: the declared obligation texts that apply at the site.
		obligations := []string{}
		data := map[string]any{"kind": t.Kind, "owner": t.Owner}
		switch t.Kind {
		case "trusted_fn":
			if text, ok := check.AttrText(attrs[t.Owner], "trusted"); ok {
				obligations = append(obligations, text)
			}
		case "foreign_call":
			to := callee[k]
			data["callee"] = to
			foreign[to] = true
			if text, ok := check.AttrText(attrs[to], "unsafe_call"); ok {
				obligations = append(obligations, text)
			}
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
// end offset (D3). A33: when a declared target was not checked, or an
// owner failed checking on some declared target, a site could be missing
// before another, and the indexed IDs it could shift are unavailable.
func (q *queryRun) siteIDs() func(facts.Trust) any {
	type group struct{ owner, kind string }
	spans := make(map[group][]siteKey)
	failed := make(map[string]bool)
	var missing diag.Unavailable
	for _, t := range q.c.targets() {
		if !q.c.checked[t] {
			missing = unavailable("stage_not_reached")
			continue
		}
		set := q.set
		if t != q.target {
			set = check.Facts(q.c.program, t)
		}
		for _, tr := range set.Trusts {
			g := group{tr.Owner, tr.Kind}
			if tr.Kind != "trusted_fn" && !slices.Contains(spans[g], keyOf(tr.Site)) {
				spans[g] = append(spans[g], keyOf(tr.Site))
			}
		}
		for key := range set.Incomplete {
			if key.Edge == "sites" {
				failed[key.Owner] = true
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
	return func(t facts.Trust) any {
		if t.Kind == "trusted_fn" {
			return t.Owner + " trusted_fn"
		}
		switch {
		case missing.Reason != "":
			return missing
		case failed[t.Owner]:
			return unavailable("not_observable")
		}
		i := slices.Index(spans[group{t.Owner, t.Kind}], keyOf(t.Site))
		return t.Owner + " " + t.Kind + " #" + strconv.Itoa(i)
	}
}

// declAttrs maps the D23 ID of every function and foreign declaration of
// the package to its attributes.
func (q *queryRun) declAttrs() map[string][]*syntax.Attr {
	attrs := make(map[string][]*syntax.Attr)
	for _, m := range q.c.program.Packages[0].Modules {
		for _, decl := range m.File.Decls {
			switch d := decl.(type) {
			case *syntax.FnDecl:
				attrs[m.Path+"::"+d.Name.Name] = d.Attrs
			case *syntax.ExternDecl:
				attrs[m.Path+"::"+d.Name.Name] = d.Attrs
			}
		}
	}
	return attrs
}
