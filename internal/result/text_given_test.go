package result

import (
	"bytes"
	"testing"

	"pert/internal/diag"
)

func TestValue(t *testing.T) {
	got, err := Value("a\nb<&>\x7f")
	if err != nil || got != `"a\u000ab<&>\u007f"` {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestWriteText(t *testing.T) {
	const tgt = "aarch64-apple-darwin"
	r := New("check", nil, "plan_error")
	r.Outcome = "violated"
	r.PlanID, r.InputHash, r.Configuration = "sha256:aa", "sha256:bb", "debug"
	r.Toolchain = diag.Unavailable{Reason: "missing_prerequisite"}
	r.RuleSet, r.Format = "sha256:cc", "canonical"
	r.Diagnostics = []diag.Occurrence{
		{ID: "occ:sha256:01", Code: "TYPE.0001", Sev: diag.Error, Target: tgt,
			At: "app/src/bad.pert:1:18", Span: diag.Span{Path: "app/src/bad.pert", Start: 17, End: 22},
			Msg: "Expected usize; found bool"},
		{ID: "occ:sha256:02", Code: "RULE.0001", Sev: diag.Error, Target: tgt,
			At: "app/src/codec/hot.pert:1:1", Span: diag.Span{Path: "app/src/codec/hot.pert", Start: 0, End: 24},
			Msg: "Forbidden direct import", Rule: "app::layers",
			Fact: []string{"imports", "app::codec::hot", "app::os::example"}, Exempt: "no"},
		{ID: "occ:sha256:03", Code: "TOOL.0099", Sev: diag.Report, Target: tgt,
			Span: diag.Unavailable{Reason: "not_observable"}, Msg: "line\tbreak"},
	}
	r.ElapsedMS = map[string]float64{"parse": 0.25, "check": 1.5}
	r.End = End{Complete: true, Errors: 2, Reports: 1}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := "result 1.1 check violated\n" +
		"plan\tid=\"sha256:aa\"\tinputs=\"sha256:bb\"\tconfig=\"debug\"\ttoolchain={\"unavailable\":\"missing_prerequisite\"}\trules=\"sha256:cc\"\tformat=\"canonical\"\n" +
		"diag\tcode=\"TYPE.0001\"\ttargets=[\"aarch64-apple-darwin\"]\tat=\"app/src/bad.pert:1:18\"\tspan=[\"app/src/bad.pert\",17,22]\tmsg=\"Expected usize; found bool\"\tid=[\"occ:sha256:01\"]\n" +
		"diag\tcode=\"RULE.0001\"\ttargets=[\"aarch64-apple-darwin\"]\tat=\"app/src/codec/hot.pert:1:1\"\tspan=[\"app/src/codec/hot.pert\",0,24]\tmsg=\"Forbidden direct import\"\trule=\"app::layers\"\tfact=[\"imports\",\"app::codec::hot\",\"app::os::example\"]\texempt=\"no\"\tid=[\"occ:sha256:02\"]\n" +
		"diag\tcode=\"TOOL.0099\"\tsev=\"report\"\ttargets=[\"aarch64-apple-darwin\"]\tspan={\"unavailable\":\"not_observable\"}\tmsg=\"line\\u0009break\"\tid=[\"occ:sha256:03\"]\n" +
		"time\tstage=\"check\"\tms=1.5\n" +
		"time\tstage=\"parse\"\tms=0.25\n" +
		"end\tcomplete=true\terrors=2\treports=1\tomitted=0\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestGroupByTarget(t *testing.T) {
	r := New("check", nil, "plan_error")
	r.Outcome = "violated"
	sp := diag.Span{Path: "a.pert", Start: 0, End: 1}
	r.Diagnostics = []diag.Occurrence{
		{ID: "occ:x86", Code: "TYPE.0001", Sev: diag.Error, Target: "x86_64-apple-darwin", Span: sp, Msg: "m"},
		{ID: "occ:other", Code: "TYPE.0002", Sev: diag.Error, Target: "x86_64-apple-darwin", Span: sp, Msg: "m"},
		{ID: "occ:arm", Code: "TYPE.0001", Sev: diag.Error, Target: "aarch64-apple-darwin", Span: sp, Msg: "m"},
	}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := "diag\tcode=\"TYPE.0001\"\ttargets=[\"aarch64-apple-darwin\",\"x86_64-apple-darwin\"]\tspan=[\"a.pert\",0,1]\tmsg=\"m\"\tid=[\"occ:arm\",\"occ:x86\"]\n" +
		"diag\tcode=\"TYPE.0002\"\ttargets=[\"x86_64-apple-darwin\"]\tspan=[\"a.pert\",0,1]\tmsg=\"m\"\tid=[\"occ:other\"]\n"
	if !bytes.Contains(b.Bytes(), []byte(want)) {
		t.Errorf("got\n%s\nwant to contain\n%s", b.String(), want)
	}
}
