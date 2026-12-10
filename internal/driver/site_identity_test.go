package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pert/internal/check"
	"pert/internal/facts"
	"pert/internal/plan"
	"pert/internal/policy"
	"pert/internal/source"
)

const siteIdentityDir = "testdata/site-identity"

// siteRow is one Trust row of a fixture package as each identity sees it:
// the J32 witness ID of its edge, the site span of O9 and P11 (logical
// path and byte offsets) that the facts query reports, and the site ID
// that docs/site-identity.md proposes for the open term of A17.
type siteRow struct {
	witness, span, proposed string
}

// trustSites runs the check pipeline of the driver on one variant and
// returns every Trust row of its facts, in the order of check.Facts.
func trustSites(t *testing.T, variant string) []siteRow {
	t.Helper()
	const target = "aarch64-apple-darwin"
	c := checkRun{
		fs:      os.DirFS(filepath.Join(siteIdentityDir, variant)),
		plan:    &plan.Plan{Package: "app", SourceRoot: "src"},
		elapsed: make(map[string]float64),
	}
	prog, ds := c.parse()
	if prog == nil || hasError(ds) {
		t.Fatalf("%s: parse: %v", variant, ds)
	}
	if ds := c.checkProgram(prog, []string{target}, nil); len(ds) != 0 {
		t.Fatalf("%s: check: %v", variant, ds)
	}
	set := check.Facts(prog, target)

	// J31-J33: a rule that every Trust row violates names each edge.
	rules, ds := policy.Parse(&source.File{Path: "app/rules/sites.rules", Bytes: []byte(
		`schema 1.0; select all = Module; rule sites every all must not exists(sites, true) because "List every site";`)})
	if len(ds) != 0 {
		t.Fatalf("policy: %v", ds)
	}
	witnessOf := make(map[string]string)
	for _, r := range policy.Evaluate("app", []*policy.File{rules}, set) {
		for _, s := range r.Subjects {
			for _, w := range s.Witnesses {
				for _, sp := range w.Sites {
					witnessOf[spanText(sp)] = w.ID
				}
			}
		}
	}
	proposed := proposedSiteIDs(set)
	rows := make([]siteRow, len(set.Trusts))
	for i, tr := range set.Trusts {
		sp := spanText(tr.Site)
		if witnessOf[sp] == "" {
			t.Fatalf("%s: no witness names the site %s", variant, sp)
		}
		rows[i] = siteRow{witnessOf[sp], sp, proposed[i]}
	}
	return rows
}

func spanText(sp source.Span) string {
	return fmt.Sprintf("%s:%d-%d", sp.File.Path, sp.Start, sp.End)
}

// proposedSiteIDs computes, for each Trust row of set in its order, the
// site ID that docs/site-identity.md proposes: the owner, the kind and,
// for an operation inside a body, its index among the sites of that owner
// and kind in source order. It is a proposal under review, not a rule,
// and nothing outside this test computes it.
func proposedSiteIDs(set *facts.Set) []string {
	ids := make([]string, len(set.Trusts))
	index := make(map[[2]string]int)
	for i, tr := range set.Trusts { // check.Facts orders by owner, then start
		ids[i] = tr.Owner + " " + tr.Kind
		if tr.Kind != "trusted_fn" {
			key := [2]string{tr.Owner, tr.Kind}
			ids[i] += fmt.Sprintf(" #%d", index[key])
			index[key]++
		}
	}
	return ids
}

// A17, J32, J33, O9, P11: for a trusted declaration, a primitive unchecked
// operation and a foreign call site, how a reformat, a move, a second
// identical operation and a rename change the identities that exist today
// (the witness ID and the site span) and the proposed site ID. The
// variants and the reasoning are in docs/site-identity.md.
func TestSiteIdentity(t *testing.T) {
	ids := func(prefix, owner string, ops ...string) []string {
		out := []string{prefix + owner + " trusted_fn"}
		for _, op := range ops {
			out = append(out, prefix+owner+" "+op)
		}
		return out
	}
	const poke = "app::os::io::poke"
	one := []string{"unchecked_op", "foreign_call"}
	oneProposed := []string{"unchecked_op #0", "foreign_call #0"}
	two := []string{"unchecked_op", "unchecked_op", "foreign_call", "foreign_call"}
	twoProposed := []string{"unchecked_op #0", "unchecked_op #1", "foreign_call #0", "foreign_call #1"}
	cases := []struct {
		variant, owner string
		ops, proposed  []string
	}{
		{"base", poke, one, oneProposed},
		// (a) Whitespace, line breaks and comments.
		{"reformat", poke, one, oneProposed},
		// (b) The trusted function moved below another declaration and
		// the foreign declaration to the end of the file; the foreign
		// declaration moved to another module; the trusted function moved
		// to another module, whose path is part of its declaration ID
		// (D23).
		{"move-in-file", poke, one, oneProposed},
		{"move-callee", poke, one, oneProposed},
		{"move-file", "app::os::poke::poke", one, oneProposed},
		// (c) A second identical operation of each kind after the first:
		// one witness ID for both (J33), two proposed IDs.
		{"second", poke, two, twoProposed},
		{"second-edited", poke, two, twoProposed},
		// (d) The enclosing function renamed.
		{"renamed", "app::os::io::poke_byte", one, oneProposed},
	}
	all := make(map[string][]siteRow)
	for _, tc := range cases {
		rows := trustSites(t, tc.variant)
		all[tc.variant] = rows
		var witness, proposed []string
		for _, r := range rows {
			witness = append(witness, r.witness)
			proposed = append(proposed, r.proposed)
		}
		if want := ids("trust ", tc.owner, tc.ops...); !slices.Equal(witness, want) {
			t.Errorf("%s: witness IDs\n got %q\nwant %q", tc.variant, witness, want)
		}
		if want := ids("", tc.owner, tc.proposed...); !slices.Equal(proposed, want) {
			t.Errorf("%s: proposed IDs\n got %q\nwant %q", tc.variant, proposed, want)
		}
	}

	// (a) The span is a location, not an identity: a reformat moves every
	// site while the witness and proposed IDs stay.
	for i, r := range all["reformat"] {
		if r.span == all["base"][i].span {
			t.Errorf("reformat: site %d kept its span %s", i, r.span)
		}
	}

	// (c) second-edited changes the arguments of the first operation of
	// each kind and leaves the second byte for byte where it was: the
	// second keeps its span and proposed ID, and the first keeps its ID.
	for i, r := range all["second-edited"] {
		if before := all["second"][i]; r.proposed != before.proposed {
			t.Errorf("second-edited: site %d is %q, was %q", i, r.proposed, before.proposed)
		}
	}
	for _, i := range []int{2, 4} { // the second unchecked_op and foreign_call
		if all["second-edited"][i].span != all["second"][i].span {
			t.Errorf("second-edited: the unedited site %d moved", i)
		}
	}

	// The limit of an index: read against base, second-edited inserts an
	// operation of each kind before the original one, whose text is
	// unchanged and whose proposed ID moves from #0 to #1.
	base, edited := all["base"][1], all["second-edited"][2]
	if base.proposed != poke+" unchecked_op #0" || edited.proposed != poke+" unchecked_op #1" {
		t.Errorf("insertion before a site: base %q, second-edited %q", base.proposed, edited.proposed)
	}
}
