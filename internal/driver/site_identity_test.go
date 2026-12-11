package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/policy"
	"pert/internal/source"
)

const siteIdentityDir = "testdata/site-identity"

// siteRow is one Trust row of a fixture package as each identity sees it:
// the J32 witness ID of its edge, the site span of O9 and P11 (logical
// path and byte offsets) that the facts query reports, and the A32 site ID
// that query trusted-sites reports, with "unavailable" for A33.
type siteRow struct {
	witness, span, site string
}

const darwin, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"

// trustSites checks one variant with the declared targets (siteCheck) and
// answers query trusted-sites for the package on the first of them. It
// returns every Trust row of that target's facts, in the order of
// check.Facts, whether the collection is complete and the data of the
// final count row.
func trustSites(t *testing.T, variant string, targets ...string) ([]siteRow, bool, map[string]any) {
	t.Helper()
	if len(targets) == 0 {
		targets = []string{darwin}
	}
	c := siteCheck(t, variant, targets)
	target := targets[0]
	prog := c.program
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
	q := queryRun{c: c, kind: "trusted-sites", target: target, set: set}
	answer, complete := q.trustedSites("app", true)
	if len(answer) != len(set.Trusts)+1 {
		t.Fatalf("%s: %d rows for %d Trust rows", variant, len(answer), len(set.Trusts))
	}
	rows := make([]siteRow, len(set.Trusts))
	for i, tr := range set.Trusts {
		// D3, P11: the span covers exactly the site, so a shifted span
		// that the witness and the query row would share is caught.
		if text := string(tr.Site.File.Bytes[tr.Site.Start:tr.Site.End]); !siteText[tr.Kind].MatchString(text) {
			t.Fatalf("%s: the %s span covers %q", variant, tr.Kind, text)
		}
		sp := spanText(tr.Site)
		if witnessOf[sp] == "" {
			t.Fatalf("%s: no witness names the site %s", variant, sp)
		}
		if got := answer[i].Span.(diag.Span); got != diag.FromSource(tr.Site) {
			t.Fatalf("%s: row %d has the span %v", variant, i, got)
		}
		site, ok := answer[i].ID.(string)
		if !ok {
			site = "unavailable"
		}
		rows[i] = siteRow{witnessOf[sp], sp, site}
	}
	return rows, complete, answer[len(answer)-1].Data
}

// siteCheck runs the check pipeline of the driver on one variant with the
// declared targets. A variant whose name starts with "failed" may have
// check errors.
func siteCheck(t *testing.T, variant string, targets []string) *checkRun {
	t.Helper()
	p := &plan.Plan{Package: "app", SourceRoot: "src"}
	for _, id := range targets {
		p.Targets = append(p.Targets, plan.Target{ID: id})
	}
	c := checkRun{
		fs:      os.DirFS(filepath.Join(siteIdentityDir, variant)),
		plan:    p,
		elapsed: make(map[string]float64),
		checked: make(map[string]bool),
	}
	prog, ds := c.parse()
	if prog == nil || hasError(ds) {
		t.Fatalf("%s: parse: %v", variant, ds)
	}
	if ds := c.checkProgram(prog, targets, nil); hasError(ds) && !strings.HasPrefix(variant, "failed") {
		t.Fatalf("%s: check: %v", variant, ds)
	}
	for _, id := range targets {
		c.checked[id] = true
	}
	c.program = prog
	return &c

}

// siteText is the source text of a site span in the fixtures, by kind:
// a trusted declaration from its first attribute to the end of its body,
// and a call from its callee to its closing parenthesis.
var siteText = map[string]*regexp.Regexp{
	"trusted_fn":   regexp.MustCompile(`(?s)^@trusted\(.*\n}$`),
	"unchecked_op": regexp.MustCompile(`^raw_store\([^()]*\)$`),
	"foreign_call": regexp.MustCompile(`^(\w+::)?(c_tick|cb)\([^()]*\)$`),
}

func spanText(sp source.Span) string {
	return fmt.Sprintf("%s:%d-%d", sp.File.Path, sp.Start, sp.End)
}

// A17, A32, J32, J33, O9, P11: for a trusted declaration, a primitive
// unchecked operation and a foreign call site, how a reformat, a move, a
// second identical operation and a rename change the witness ID, the site
// span and the site ID that query trusted-sites reports. The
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
	oneSite := []string{"unchecked_op #0", "foreign_call #0"}
	two := []string{"unchecked_op", "unchecked_op", "foreign_call", "foreign_call"}
	twoSite := []string{"unchecked_op #0", "unchecked_op #1", "foreign_call #0", "foreign_call #1"}
	cases := []struct {
		variant, owner string
		ops, site      []string
	}{
		{"base", poke, one, oneSite},
		// (a) Whitespace, line breaks and comments.
		{"reformat", poke, one, oneSite},
		// (b) The trusted function moved below another declaration and
		// the foreign declaration to the end of the file; the foreign
		// declaration moved to another module; the trusted function moved
		// to another module, whose path is part of its declaration ID
		// (D23).
		{"move-in-file", poke, one, oneSite},
		{"move-callee", poke, one, oneSite},
		{"move-file", "app::os::poke::poke", one, oneSite},
		// (c) A second identical operation of each kind after the first:
		// one witness ID for both (J33), two site IDs.
		{"second", poke, two, twoSite},
		{"second-edited", poke, two, twoSite},
		// (d) The enclosing function renamed.
		{"renamed", "app::os::io::poke_byte", one, oneSite},
	}
	all := make(map[string][]siteRow)
	for _, tc := range cases {
		rows, complete, _ := trustSites(t, tc.variant)
		if !complete {
			t.Errorf("%s: incomplete", tc.variant)
		}
		all[tc.variant] = rows
		var witness, site []string
		for _, r := range rows {
			witness = append(witness, r.witness)
			site = append(site, r.site)
		}
		if want := ids("trust ", tc.owner, tc.ops...); !slices.Equal(witness, want) {
			t.Errorf("%s: witness IDs\n got %q\nwant %q", tc.variant, witness, want)
		}
		if want := ids("", tc.owner, tc.site...); !slices.Equal(site, want) {
			t.Errorf("%s: site IDs\n got %q\nwant %q", tc.variant, site, want)
		}
	}

	// (a) The span is a location, not an identity: a reformat moves every
	// site while the witness and site IDs stay.
	for i, r := range all["reformat"] {
		if r.span == all["base"][i].span {
			t.Errorf("reformat: site %d kept its span %s", i, r.span)
		}
	}

	// (c) second-edited changes the arguments of the first operation of
	// each kind and leaves the second byte for byte where it was: the
	// second keeps its span and site ID, and the first keeps its ID.
	for i, r := range all["second-edited"] {
		if before := all["second"][i]; r.site != before.site {
			t.Errorf("second-edited: site %d is %q, was %q", i, r.site, before.site)
		}
	}
	for _, i := range []int{2, 4} { // the second unchecked_op and foreign_call
		if all["second-edited"][i].span != all["second"][i].span {
			t.Errorf("second-edited: the unedited site %d moved", i)
		}
	}

	// The limit of an index: read against base, second-edited inserts an
	// operation of each kind before the original one, whose text is
	// unchanged and whose site ID moves from #0 to #1.
	base, edited := all["base"][1], all["second-edited"][2]
	if base.site != poke+" unchecked_op #0" || edited.site != poke+" unchecked_op #1" {
		t.Errorf("insertion before a site: base %q, second-edited %q", base.site, edited.site)
	}
}

// A32, J33, G10: the index counts the sites of every declared target. tick
// has a foreign call in an arm that only Linux selects, before a second
// foreign call that every target selects.
func TestSiteIdentityTargetUnion(t *testing.T) {
	const tick = "app::os::io::tick"
	for _, tc := range []struct {
		targets []string
		want    []string
	}{
		// Darwin excludes the arm, but Linux classifies its call.
		{[]string{darwin, linux}, []string{"trusted_fn", "foreign_call #1"}},
		{[]string{linux, darwin}, []string{"trusted_fn", "foreign_call #0", "foreign_call #1"}},
		// With Darwin alone the arm holds no site of any declared target.
		{[]string{darwin}, []string{"trusted_fn", "foreign_call #0"}},
	} {
		rows, complete, _ := trustSites(t, "target-union", tc.targets...)
		var got, want []string
		for _, r := range rows {
			got = append(got, r.site)
		}
		for _, w := range tc.want {
			want = append(want, tick+" "+w)
		}
		if !complete || !slices.Equal(got, want) {
			t.Errorf("%v: complete %v, site IDs\n got %q\nwant %q", tc.targets, complete, got, want)
		}
	}
}

// A33, P24: poke fails checking on Linux only, in an arm that Darwin
// excludes and that precedes its sites. On Darwin its rows are known, but
// a site that Linux would classify before them could be missing, so its
// indexed site IDs are unavailable and the collection is incomplete; its
// trusted_fn ID and the sites of tock keep their IDs.
func TestSiteIdentityUnavailable(t *testing.T) {
	rows, complete, _ := trustSites(t, "failed-arm", darwin, linux)
	var got []string
	for _, r := range rows {
		got = append(got, r.site)
	}
	want := []string{
		"app::os::io::poke trusted_fn", "unavailable", "unavailable",
		"app::os::io::tock trusted_fn", "app::os::io::tock foreign_call #0",
	}
	if complete || !slices.Equal(got, want) {
		t.Errorf("complete %v, site IDs\n got %q\nwant %q", complete, got, want)
	}
	// With Darwin alone no declared target fails, and every ID is known.
	rows, complete, _ = trustSites(t, "failed-arm", darwin)
	if !complete || rows[1].site != "app::os::io::poke unchecked_op #0" {
		t.Errorf("Darwin alone: complete %v, rows %v", complete, rows)
	}
}

// A33, P24: an ID that the evidence fixes is kept while the collection is
// incomplete. In failed-later, the store precedes the unresolved call
// missing(), so no site can be missing before it and it keeps #0, while
// the later foreign call's index is unavailable. In failed-call, tick
// calls the unresolved target_tick in an arm that only Linux selects,
// before a foreign call that every target selects: had it resolved to a
// foreign function, the shared call would be #1 (TestSiteIdentityTargetUnion),
// so its ID is unavailable even in the Darwin query, and known with Darwin
// alone.
func TestSiteIdentityFixedIndex(t *testing.T) {
	for _, tc := range []struct {
		variant  string
		targets  []string
		complete bool
		want     []string
	}{
		{"failed-later", []string{darwin}, false,
			[]string{"app::os::io::poke trusted_fn", "app::os::io::poke unchecked_op #0", "unavailable"}},
		{"failed-call", []string{darwin, linux}, false,
			[]string{"app::os::io::tick trusted_fn", "unavailable"}},
		{"failed-call", []string{darwin}, true,
			[]string{"app::os::io::tick trusted_fn", "app::os::io::tick foreign_call #0"}},
	} {
		rows, complete, _ := trustSites(t, tc.variant, tc.targets...)
		var got []string
		for _, r := range rows {
			got = append(got, r.site)
		}
		if complete != tc.complete || !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: complete %v, site IDs\n got %q\nwant %q", tc.variant, tc.targets, complete, got, tc.want)
		}
	}
}

// A17, A32, P11: a call through a C function value is a foreign call
// site whose body is unknown (R03 finding 8).
func TestSiteIdentityCallback(t *testing.T) {
	rows, complete, counts := trustSites(t, "callback")
	var got []string
	for _, r := range rows {
		got = append(got, r.site)
	}
	want := []string{"app::callback::invoke trusted_fn", "app::callback::invoke foreign_call #0"}
	if !complete || !slices.Equal(got, want) {
		t.Errorf("complete %v, site IDs\n got %q\nwant %q", complete, got, want)
	}
	if counts["unique_sites"] != 2 || counts["unknown_foreign_bodies"] != 1 {
		t.Errorf("counts %v, want 2 unique sites and 1 unknown foreign body", counts)
	}
}

// D24, D18, V4: a bare trusted-sites ID denotes one declaration or one
// module subtree. app::parent::child is a function of app::parent and also
// a module with a descendant, so the bare ID is ambiguous, TOOL.0003; a
// source position on the function's name selects the function alone, and
// on the module path the subtree.
func TestTrustedSitesSelector(t *testing.T) {
	c := siteCheck(t, "selector", []string{darwin})
	answer := func(sel querySelector) (string, []string, []string) {
		q := queryRun{c: c, kind: "trusted-sites", target: darwin, sel: sel}
		outcome, rows, _, ds := q.answer(nil)
		var ids, codes []string
		for _, r := range rows {
			if id, ok := r.ID.(string); ok {
				ids = append(ids, id)
			}
		}
		for _, d := range ds {
			codes = append(codes, d.Code)
		}
		return outcome, ids, codes
	}
	at := func(path, text string) querySelector {
		for _, m := range c.program.Packages[0].Modules {
			if m.Src.Path == path {
				return querySelector{path: path, digest: plan.FileDigest(m.Src.Bytes),
					offset: strings.Index(string(m.Src.Bytes), text), position: true}
			}
		}
		t.Fatalf("no module %s", path)
		return querySelector{}
	}
	const fn, leaf = "app::parent::child", "app::parent::child::leaf"
	for _, tc := range []struct {
		name    string
		sel     querySelector
		outcome string
		ids     []string
		codes   []string
	}{
		{"ambiguous", querySelector{id: fn, explicit: true}, "invalid_invocation", nil, []string{"TOOL.0003"}},
		{"declaration at", at("app/src/parent.pert", "child("), "answered",
			[]string{fn + " trusted_fn", fn + " unchecked_op #0", fn}, nil},
		{"module", querySelector{id: "app::parent", explicit: true}, "answered",
			[]string{fn + " trusted_fn", fn + " unchecked_op #0",
				leaf + "::poke trusted_fn", leaf + "::poke unchecked_op #0",
				fn + "::poke trusted_fn", fn + "::poke unchecked_op #0", "app::parent"}, nil},
		{"leaf", querySelector{id: leaf, explicit: true}, "answered",
			[]string{leaf + "::poke trusted_fn", leaf + "::poke unchecked_op #0", leaf}, nil},
		{"absent", querySelector{id: "app::parent::none", explicit: true}, "absent", nil, nil},
	} {
		outcome, ids, codes := answer(tc.sel)
		if outcome != tc.outcome || !slices.Equal(ids, tc.ids) || !slices.Equal(codes, tc.codes) {
			t.Errorf("%s: %s %q %q, want %s %q %q", tc.name, outcome, ids, codes, tc.outcome, tc.ids, tc.codes)
		}
	}
}

// A34: each obligation names its attribute or, for a primitive, the
// provisions that govern it. In base, poke has @trusted only, stores
// through raw_store and calls c_tick, whose @unsafe_call text is "none".
func TestTrustedSitesObligations(t *testing.T) {
	c := siteCheck(t, "base", []string{darwin})
	q := queryRun{c: c, kind: "trusted-sites", target: darwin, set: check.Facts(c.program, darwin)}
	rows, _ := q.trustedSites("app::os::io::poke", false)
	got := func(i int) string { return fmt.Sprint(rows[i].Data["obligations"]) }
	if want := "[map[attribute:trusted provisions:[A11] text:The pointer is writable for one byte.]]"; got(0) != want {
		t.Errorf("trusted_fn: %s, want %s", got(0), want)
	}
	if rows[1].Data["primitive"] != "raw_store" || !strings.Contains(got(1), "provisions:[B9 K14]") {
		t.Errorf("unchecked_op: %v", rows[1].Data)
	}
	if want := "[map[attribute:unsafe_call provisions:[A12 A13] text:none]]"; got(2) != want {
		t.Errorf("foreign_call: %s, want %s", got(2), want)
	}
}
