package policy

import (
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

func checkDiags(t *testing.T, srcs ...string) []diag.Occurrence {
	t.Helper()
	var files []*File
	for i, s := range srcs {
		f, ds := Parse(&source.File{Path: "app/rules/" + string(rune('a'+i)) + ".rules", Bytes: []byte("schema 1.0;\n" + s)})
		if len(ds) != 0 {
			t.Fatalf("parse %q: %v", s, ds)
		}
		files = append(files, f)
	}
	return Check("app", files)
}

func TestCheckCodes(t *testing.T) {
	cases := []struct{ src, want string }{
		// Enum values.
		{`select a = Decl where kind in {fn, struct} and visibility == pub;`, ""},
		{`select a = Decl where kind in {fn, widget};`, "RULE.0014"},
		{`select a = Decl where visibility == app::pub;`, "RULE.0014"},
		// Paths: a declaration needs a package-qualified path, unknown is Call.to only.
		{`select a = Decl; rule r every a must exists(calls, to == fn) because "x";`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(calls, to in {unknown, app::f}) because "x";`, ""},
		{`select a = Module where id == app; select b = Module where id == unknown;`, ""},
		{`select a = Decl where id == app;`, "RULE.0014"},
		{`select a = Decl where id == unknown;`, "RULE.0014"},
		// Fields that cannot be compared.
		{`select a = Decl where signature == x;`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(params, index == x) because "x";`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(params, authority in {Stdout}) because "x";`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(imports, true) because "x";`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(params, exposes_io and not exposes_io) because "x";`, ""},
		// Subject stays through exists.
		{`select a = Decl; rule r every a must exists(calls, exists(params, true)) because "x";`, ""},
		{`select a = Decl; rule r every a must exists(calls, exists(imports, true)) because "x";`, "RULE.0014"},
		{`select a = Module; rule r every a must exists(sites, kind == trusted_fn) because "x";`, ""},
		{`select a = Module; rule r every a must exists(imports, under(to, app::x)) because "x";`, ""},
		{`select a = Module; rule r every a must exists(imports, under(site, app::x)) because "x";`, "RULE.0014"},
		// Selector references need a selector of the same relation.
		{`select a = Module where in_selector(b); select b = Decl;`, "RULE.0014"},
		{`select a = Module; rule r every r must true because "x";`, "RULE.0014"},
		// One diagnostic for an unknown relation; its predicate is not read.
		{`select a = Thing where kind == fn;`, "RULE.0014"},
		// Duplicates: the first declaration is the one selectors resolve to.
		{`select a = Module; select a = Module where kind == fn;`, "RULE.0013 RULE.0014"},
		// Cycles.
		{`select a = Module where in_selector(b); select b = Module where in_selector(c); select c = Module where in_selector(a);`, "RULE.0015"},
		{`select a = Module where in_selector(a) or in_selector(a); select b = Module where in_selector(a);`, "RULE.0015"},
		{`select a = Module where in_selector(b); select b = Module where in_selector(a); select c = Module where in_selector(c);`, "RULE.0015 RULE.0015"},
		// Exemptions.
		{`select a = Decl; rule r every a must true because "x"; exempt app::r at decl app::f because "x"; exempt r at decl app::f because "x";`, ""},
		{`select a = Decl; exempt a at decl app::f because "x";`, "RULE.0016"},
		{`select a = Decl; rule r every a must true because "x"; exempt app::sub::r at decl app::f because "x";`, "RULE.0016"},
		{`select a = Decl; rule r every a must true because "x"; exempt r at trust app::f unchecked_op {Stdin, Network} because "x";`, ""},
		{`select a = Decl; rule r every a must true because "x"; exempt r at trust app::f unchecked_op {Stdin, Stdin} because "x";`, "RULE.0010"},
		{`select a = Decl; rule r every a must true because "x"; exempt r at trust app::f unchecked_op {} because "x";`, ""},
		{`select a = Decl; rule r every a must true because "x"; exempt r at import app::a -> app::b because "x";`, ""},
	}
	for _, c := range cases {
		var got []string
		for _, d := range checkDiags(t, c.src) {
			got = append(got, d.Code)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%s\ngot %q, want %q", c.src, g, c.want)
		}
	}
}

func TestCheckOrder(t *testing.T) {
	ds := checkDiags(t,
		`select b = Module where kind == fn; select a = Thing;`,
		`select c = Module where kind == fn;`)
	var got []string
	for _, d := range ds {
		got = append(got, d.Span.(diag.Span).Path+":"+d.Code)
	}
	want := "app/rules/a.rules:RULE.0014 app/rules/a.rules:RULE.0014 app/rules/b.rules:RULE.0014"
	if g := strings.Join(got, " "); g != want {
		t.Errorf("got %q, want %q", g, want)
	}
	if s := ds[0].Span.(diag.Span); s.Start > ds[1].Span.(diag.Span).Start {
		t.Errorf("offsets out of order: %v", ds)
	}
}

func TestCheckCycleAt(t *testing.T) {
	src := "select z = Module;\nselect a = Module where in_selector(z) and in_selector(b);\nselect b = Module where in_selector(a);"
	ds := checkDiags(t, src)
	if len(ds) != 1 {
		t.Fatalf("got %v", ds)
	}
	d := ds[0]
	if want := "Selectors form a cycle: a -> b -> a."; d.Msg != want {
		t.Errorf("msg %q, want %q", d.Msg, want)
	}
	// The in_selector(b) of a, the first selector of the cycle in file order.
	sp := d.Span.(diag.Span)
	text := "schema 1.0;\n" + src
	if got := text[sp.Start:sp.End]; got != "in_selector(b)" {
		t.Errorf("at %q", got)
	}
}

func TestCheckNilFile(t *testing.T) {
	if ds := Check("app", []*File{nil}); len(ds) != 0 {
		t.Errorf("got %v", ds)
	}
}
