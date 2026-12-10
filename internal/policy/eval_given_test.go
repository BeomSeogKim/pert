package policy

import (
	"fmt"
	"strings"
	"testing"

	"pert/internal/facts"
	"pert/internal/source"
)

var (
	hotFile = &source.File{Path: "app/src/codec/hot.pert"}
	abiFile = &source.File{Path: "app/src/os/decoder_abi.pert"}
	uiFile  = &source.File{Path: "app/src/ui.pert"}
)

func sp(f *source.File, s, e int) source.Span { return source.Span{File: f, Start: s, End: e} }

func base() *facts.Set {
	return &facts.Set{
		Target: "aarch64-apple-darwin",
		Modules: []facts.Module{
			{ID: "app::codec::hot", Path: "app/src/codec/hot.pert"},
			{ID: "app::os::decoder_abi", Path: "app/src/os/decoder_abi.pert"},
			{ID: "app::ui", Path: "app/src/ui.pert"},
		},
		Decls: []facts.Decl{
			{ID: "app::codec::hot::DecodeError", Module: "app::codec::hot", Kind: "enum", Visibility: "pub"},
			{ID: "app::codec::hot::decode", Module: "app::codec::hot", Kind: "fn", Visibility: "pub"},
			{ID: "app::codec::hot::helper", Module: "app::codec::hot", Kind: "fn", Visibility: "private"},
			{ID: "app::os::decoder_abi::decode_c", Module: "app::os::decoder_abi", Kind: "fn", Visibility: "pub", Exported: true},
			{ID: "app::ui::f", Module: "app::ui", Kind: "fn", Visibility: "private"},
		},
		Imports: []facts.Import{
			{Owner: "app::os::decoder_abi", To: "app::codec::hot", Site: sp(abiFile, 0, 24)},
		},
		Contracts: []facts.Contract{
			{Owner: "app::codec::hot::decode", Declared: true, Status: "verified"},
			{Owner: "app::os::decoder_abi::decode_c", Declared: true, Status: "trust_dependent"},
		},
		Trusts: []facts.Trust{
			{Site: sp(abiFile, 40, 60), Owner: "app::os::decoder_abi::decode_c", Kind: "trusted_fn"},
			{Site: sp(abiFile, 200, 230), Owner: "app::os::decoder_abi::decode_c", Kind: "unchecked_op"},
		},
	}
}

const rules = `schema 1.0;
select codec   = Module where under(app::codec);
select api     = Decl where kind == fn and visibility == pub and under(app::codec);
select outside = Module where not under(app::os);
rule layers every codec must not exists(imports, under(to, app::os)) because "a";
rule hot every api must exists(contract, declared and status in {verified, trust_dependent}) because "b";
rule trust every outside must not exists(sites, true) because "c";
`

func eval(t *testing.T, src string, set *facts.Set) string {
	t.Helper()
	f, ds := Parse(&source.File{Path: "app/rules/r.rules", Bytes: []byte(src)})
	if len(ds) != 0 {
		t.Fatalf("parse: %v", ds)
	}
	var b strings.Builder
	for _, r := range Evaluate("app", []*File{f}, set) {
		fmt.Fprintf(&b, "%s empty=%v nocertain=%v\n", r.ID, r.Empty, r.NoCertain)
		for _, s := range r.Subjects {
			fmt.Fprintf(&b, "  %s %v uncertain=%v\n", s.ID, s.Status, s.Uncertain)
			for _, w := range s.Witnesses {
				fmt.Fprintf(&b, "    %q edge=%q", w.ID, w.Edge)
				for _, x := range w.Sites {
					fmt.Fprintf(&b, " %s:%d-%d", x.File.Path, x.Start, x.End)
				}
				b.WriteString("\n")
			}
		}
	}
	return b.String()
}

func TestGivenClean(t *testing.T) {
	want := `app::hot empty=false nocertain=false
  app::codec::hot::decode 0 uncertain=false
app::layers empty=false nocertain=false
  app::codec::hot 0 uncertain=false
app::trust empty=false nocertain=false
  app::codec::hot 0 uncertain=false
  app::ui 0 uncertain=false
`
	if got := eval(t, rules, base()); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestGivenViolations(t *testing.T) {
	set := base()
	set.Imports = append(set.Imports,
		facts.Import{Owner: "app::codec::hot", To: "app::os::decoder_abi", Site: sp(hotFile, 90, 120)},
		facts.Import{Owner: "app::codec::hot", To: "app::os::decoder_abi", Site: sp(hotFile, 10, 40)})
	set.Contracts = set.Contracts[1:]
	set.Trusts = append(set.Trusts,
		facts.Trust{Site: sp(uiFile, 70, 80), Owner: "app::ui::f", Kind: "unchecked_op"},
		facts.Trust{Site: sp(uiFile, 30, 40), Owner: "app::ui::f", Kind: "unchecked_op"},
		facts.Trust{Site: sp(uiFile, 50, 60), Owner: "app::ui::f", Kind: "trusted_fn"})
	want := `app::hot empty=false nocertain=false
  app::codec::hot::decode 1 uncertain=false
    "decl app::codec::hot::decode" edge=""
app::layers empty=false nocertain=false
  app::codec::hot 1 uncertain=false
    "import app::codec::hot -> app::os::decoder_abi" edge="imports" app/src/codec/hot.pert:10-40 app/src/codec/hot.pert:90-120
app::trust empty=false nocertain=false
  app::codec::hot 0 uncertain=false
  app::ui 1 uncertain=false
    "trust app::ui::f trusted_fn" edge="sites" app/src/ui.pert:50-60
    "trust app::ui::f unchecked_op" edge="sites" app/src/ui.pert:30-40 app/src/ui.pert:70-80
`
	if got := eval(t, rules, set); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestGivenUnknowns(t *testing.T) {
	set := base()
	set.Incomplete = map[facts.EdgeKey]bool{{Edge: "imports", Owner: "app::codec::hot"}: true}
	set.Modules = append(set.Modules, facts.Module{ID: "app::codec::maybe", Uncertain: true})
	set.Imports = append(set.Imports, facts.Import{Owner: "app::codec::maybe", To: "app::os::x", Site: sp(hotFile, 1, 2)})
	got := eval(t, rules+`select none = Module where under(app::nothing);
rule zero every none must true because "d";
select opt = Module where under(app::nothing) optional;
rule zero_opt every opt must true because "e";
select only_maybe = Module where under(app::codec::maybe);
rule maybe every only_maybe must true because "f";
`, set)
	for _, line := range []string{
		"app::layers empty=false nocertain=false\n  app::codec::hot 2 uncertain=false\n  app::codec::maybe 2 uncertain=true\n",
		"app::zero empty=true nocertain=false\n",
		"app::zero_opt empty=false nocertain=false\n",
		"app::maybe empty=false nocertain=true\n  app::codec::maybe 0 uncertain=true\n",
	} {
		if !strings.Contains(got, line) {
			t.Errorf("missing\n%s\nin\n%s", line, got)
		}
	}
}
