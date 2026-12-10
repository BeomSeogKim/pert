package driver

import (
	"bytes"
	"path/filepath"
	"testing"

	"pert/internal/golden"
	"pert/internal/result"
)

// G9, G10, F13: the fixture declares two targets, an if on
// target::os == target::Os::Linux whose arm holds a type error, and a match
// whose Windows arm neither declared target checks.
func TestCheckTargetArms(t *testing.T) {
	r, _ := run(t, "targets")
	for stage := range r.ElapsedMS {
		r.ElapsedMS[stage] = 0
	}
	for _, output := range []struct {
		name  string
		write func(*bytes.Buffer) error
	}{
		{"result.json", func(b *bytes.Buffer) error { return r.WriteJSON(b) }},
		{"result.txt", func(b *bytes.Buffer) error { return r.WriteText(b) }},
	} {
		var b bytes.Buffer
		if err := output.write(&b); err != nil {
			t.Fatal(err)
		}
		golden.Check(t, filepath.Join("testdata", "targets", output.name), b.Bytes())
	}

	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	var got []string
	for _, d := range r.Diagnostics {
		got = append(got, d.Code+"@"+d.Target)
	}
	want := []string{"TYPE.0001@" + linux, "TARGET.0002@" + arm, "TARGET.0002@" + linux}
	if len(got) != len(want) {
		t.Fatalf("diagnostics %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("diagnostics %v, want %v", got, want)
		}
	}
	checks := map[string]string{}
	for _, target := range r.Targets {
		target := target.(result.Target)
		checks[target.Target] = target.Stages.Check.Outcome
	}
	if r.Outcome != "violated" || checks[arm] != "ok" || checks[linux] != "failed" || r.End.Reports != 2 {
		t.Fatalf("outcome %s, check stages %v, end %+v", r.Outcome, checks, r.End)
	}
}
