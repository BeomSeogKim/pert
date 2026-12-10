package result

import (
	"bytes"
	"math"
	"testing"

	"pert/internal/diag"
)

func TestValueEscapes(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"\x00\x08\t\r\x0c\x1f", `"\u0000\u0008\u0009\u000d\u000c\u001f"`},
		{`back\slash "q" \n`, `"back\\slash \"q\" \\n"`},
		{"\\\n", `"\\\u000a"`},
		{"é世", `"é世"`},
		{[]string{"a", "b"}, `["a","b"]`},
		{map[string]int{"b": 1, "a": 2}, `{"a":2,"b":1}`},
		{diag.Unavailable{Reason: "r"}, `{"unavailable":"r"}`},
		{diag.Span{Path: "p", Start: 1, End: 2}, `["p",1,2]`},
		{0.25, `0.25`},
	} {
		got, err := Value(c.in)
		if err != nil || got != c.want {
			t.Errorf("Value(%q) = %s, %v; want %s", c.in, got, err, c.want)
		}
	}
	if _, err := Value(math.NaN()); err == nil {
		t.Error("NaN: want an error")
	}
}

func TestRecordOmitsAbsent(t *testing.T) {
	var nilSlice []string
	got, err := Record("t", []Field{
		{"a", nil}, {"b", ""}, {"c", nilSlice}, {"d", []string{}},
		{"e", map[string]int{}}, {"f", 0}, {"g", false}, {"h", 0.0},
		{"i", diag.Unavailable{Reason: "x"}}, {"j", "v"},
	})
	want := "t\tf=0\tg=false\th=0\ti={\"unavailable\":\"x\"}\tj=\"v\"\n"
	if err != nil || got != want {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	if got, _ := Record("end", nil); got != "end\n" {
		t.Errorf("got %q", got)
	}
}

func TestWriteTextDefaultsAndCommand(t *testing.T) {
	r := New("check", nil, "plan_error")
	r.Command = diag.Unavailable{Reason: "invalid_invocation"}
	r.Outcome = "invalid_invocation"
	r.End = End{Complete: false, Omitted: 3, More: "pert check --all"}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	u := `{"unavailable":"plan_error"}`
	want := "result 1.1 {\"unavailable\":\"invalid_invocation\"} invalid_invocation\n" +
		"plan\tid=" + u + "\tinputs=" + u + "\tconfig=" + u + "\ttoolchain=" + u +
		"\trules=" + u + "\tformat=\"unavailable\"\n" +
		"end\tcomplete=false\terrors=0\treports=0\tomitted=3\tmore=\"pert check --all\"\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestSelectorsWritten(t *testing.T) {
	r := New("check", []string{"app", "lib"}, "plan_error")
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte("\tselectors=[\"app\",\"lib\"]\n")) {
		t.Errorf("got\n%s", b.String())
	}
}

func TestGroupKeepsSameTargetApart(t *testing.T) {
	r := New("check", nil, "plan_error")
	sp := diag.Span{Path: "a.pert", Start: 0, End: 1}
	mk := func(id, tgt string) diag.Occurrence {
		return diag.Occurrence{ID: id, Code: "TYPE.0001", Sev: diag.Error, Target: tgt, Span: sp, Msg: "m"}
	}
	r.Diagnostics = []diag.Occurrence{mk("occ:1", "b"), mk("occ:2", "b"), mk("occ:3", "a")}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := "diag\tcode=\"TYPE.0001\"\ttargets=[\"a\",\"b\"]\tspan=[\"a.pert\",0,1]\tmsg=\"m\"\tid=[\"occ:3\",\"occ:1\"]\n" +
		"diag\tcode=\"TYPE.0001\"\ttargets=[\"b\"]\tspan=[\"a.pert\",0,1]\tmsg=\"m\"\tid=[\"occ:2\"]\n"
	if !bytes.Contains(b.Bytes(), []byte(want)) {
		t.Errorf("got\n%s\nwant to contain\n%s", b.String(), want)
	}
}

func TestWriteTextWritesNothingOnError(t *testing.T) {
	r := New("check", nil, "plan_error")
	r.ElapsedMS = map[string]float64{"parse": math.NaN()}
	var b bytes.Buffer
	if err := r.WriteText(&b); err == nil || b.Len() != 0 {
		t.Errorf("err %v, wrote %q", err, b.String())
	}
}

func TestDiagOptionalKeys(t *testing.T) {
	r := New("check", nil, "plan_error")
	rs := diag.Span{Path: "r.pert", Start: 2, End: 3}
	r.Diagnostics = []diag.Occurrence{{
		ID: "occ:1", Code: "RULE.0001", Sev: diag.Error, Target: "t", Span: rs, Msg: "m",
		Related: []diag.Related{{Role: "decl", Span: rs}}, Subject: "s",
		Witness: "w", RuleSpan: &rs, Because: "b", Repair: "r",
	}}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := "diag\tcode=\"RULE.0001\"\ttargets=[\"t\"]\tspan=[\"r.pert\",2,3]\tmsg=\"m\"\trelated=[[\"decl\",[\"r.pert\",2,3]]]\tsubject=\"s\"\twitness=\"w\"\trule_span=[\"r.pert\",2,3]\tbecause=\"b\"\trepair=\"r\"\tid=[\"occ:1\"]\n"
	if !bytes.Contains(b.Bytes(), []byte(want)) {
		t.Errorf("got\n%s\nwant to contain\n%s", b.String(), want)
	}
}

func TestValueNoHTMLEscapeInMarshalers(t *testing.T) {
	got, err := Value([]any{
		diag.Span{Path: "a&b<c>.pert", Start: 0, End: 1},
		diag.Related{Role: "x&y", Span: diag.Span{Path: "p"}},
		"\\" + "u003c", // a backslash and the characters u003c, not an escape
	})
	want := `[["a&b<c>.pert",0,1],["x&y",["p",0,0]],"\\u003c"]`
	if err != nil || got != want {
		t.Errorf("got %s, %v; want %s", got, err, want)
	}
}
