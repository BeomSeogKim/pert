package policy

import (
	"strings"
	"testing"

	"pert/internal/source"
)

func checkCodes(t *testing.T, srcs ...string) string {
	t.Helper()
	var files []*File
	for i, s := range srcs {
		f, ds := Parse(&source.File{Path: "app/rules/" + string(rune('a'+i)) + ".rules", Bytes: []byte("schema 1.0;\n" + s)})
		if len(ds) != 0 {
			t.Fatalf("parse %q: %v", s, ds)
		}
		files = append(files, f)
	}
	var c []string
	for _, d := range Check("app", files) {
		c = append(c, d.Code)
	}
	return strings.Join(c, " ")
}

func TestGivenCheckMilestone(t *testing.T) {
	src := `select codec   = Module where under(app::codec);
select api     = Decl where kind == fn and visibility == pub and under(app::codec);
select outside = Module where not under(app::os);
rule layers every codec must not exists(imports, under(to, app::os)) because "a";
rule hot every api must exists(contract, declared and status in {verified, trust_dependent}) because "b";
rule trust every outside must not exists(sites, true) because "c";
rule exits every api must not exists(calls, to == unknown or to == app::process::exit) because "d";
rule pure every api must not exists(params, exposes_io) because "e";
exempt app::trust at trust app::os::abi::decode_c foreign_call {Stdout, Network} because "f";
exempt layers at import app::codec::x -> app::os::y because "g";`
	if got := checkCodes(t, src); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestGivenCheckErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{`select a = Module; select a = Decl;`, "RULE.0013"},
		{`select a = Module; rule a every a must true because "x";`, "RULE.0013"},
		{`select a = Thing;`, "RULE.0014"},
		{`select a = Module; rule r every b must true because "x";`, "RULE.0014"},
		{`select a = Module where in_selector(zz);`, "RULE.0014"},
		{`select a = Module; rule r every a must exists(params, true) because "x";`, "RULE.0014"},
		{`select a = Module; rule r every a must exists(widgets, true) because "x";`, "RULE.0014"},
		{`select a = Module where kind == fn;`, "RULE.0014"},
		{`select a = Decl where kind == widget;`, "RULE.0014"},
		{`select a = Decl where kind == app::fn;`, "RULE.0014"},
		{`select a = Decl where exported == true;`, "RULE.0014"},
		{`select a = Decl where kind;`, "RULE.0014"},
		{`select a = Decl where under(kind, app::x);`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(contract, to == x) because "x";`, "RULE.0014"},
		{`select a = Decl; rule r every a must exists(calls, under(to, app::x) and to == unknown) because "x";`, ""},
		{`select a = Module where in_selector(b); select b = Module where in_selector(a);`, "RULE.0015"},
		{`select a = Module where in_selector(a);`, "RULE.0015"},
		{`select a = Module where in_selector(b); select b = Module;`, ""},
		{`exempt nothing at decl app::f because "x";`, "RULE.0016"},
		{`select a = Decl; rule r exemptible every a must true because "x"; exempt other::r at decl app::f because "x";`, "RULE.0016"},
		{`select a = Decl; rule r exemptible every a must true because "x"; exempt app::r at trust app::f weird because "x";`, "RULE.0010"},
		{`select a = Decl; rule r exemptible every a must true because "x"; exempt r at trust app::f trusted_fn {Network, Stdout} because "x";`, "RULE.0010"},
		{`select a = Decl; rule r exemptible every a must true because "x"; exempt r at trust app::f trusted_fn {Mail} because "x";`, "RULE.0010"},
	}
	for _, c := range cases {
		if got := checkCodes(t, c.src); got != c.want {
			t.Errorf("%s\ngot %q, want %q", c.src, got, c.want)
		}
	}
}

func TestGivenCheckAcrossFiles(t *testing.T) {
	if got := checkCodes(t, `select a = Module;`, `select a = Decl; rule r every a must true because "x";`); got != "RULE.0013" {
		t.Errorf("got %q", got)
	}
	if got := checkCodes(t, `exempt r at decl app::f because "x";`, `select a = Decl; rule r every a must true because "x";`); got != "" {
		t.Errorf("an exemption may precede its rule's file: got %q", got)
	}
}
