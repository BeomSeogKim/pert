package driver

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/result"
)

// V4, X14, TOOL.0015: an unsupported construct selects `unsupported`
// (exit 2) ahead of `violated`, and after `missing_prerequisite`.
func TestUnsupportedOutcome(t *testing.T) {
	const src = `
fn a() -> u8 { return missing(); }
fn worker(xs: read Slice<View<Bytes>>) { _ = len(xs); }
fn b(t: read Threads) {
    let bytes = [0u8];
    var views = [bytes[..]];
    split_write(write views[..], 0usize) as left, _ {
        thread::spawn(t, worker(left)) as h { thread::join(move(h)); } else (_) {}
    } else {}
}
`
	withSource := func(name, content string) string {
		if name == "src/a.pert" {
			return src
		}
		return content
	}
	codes := func(r *result.Result) []string {
		var out []string
		for _, d := range r.Diagnostics {
			out = append(out, d.Code)
		}
		slices.Sort(out)
		return out
	}
	tc := fixtureToolchain(t)
	for _, run := range []struct {
		name string
		run  func(string) *result.Result
	}{
		{"check", func(dir string) *result.Result { return Check(dir) }},
		{"build", func(dir string) *result.Result { return Build(dir, nil) }},
	} {
		t.Run(run.name, func(t *testing.T) {
			r := run.run(packageCopy(t, "undefined", withSource))
			got := codes(r)
			if r.Outcome != "unsupported" || result.ExitStatus(r.Outcome) != 2 ||
				!slices.Contains(got, "TOOL.0015") || !slices.Contains(got, "NAME.0001") {
				t.Fatalf("outcome %s, codes %v", r.Outcome, got)
			}
		})
	}

	// J17: a missing pin of one target outranks an unsupported construct
	// that the other, verified target reports.
	const linux = "x86_64-unknown-linux-gnu"
	dir := packageCopy(t, "undefined", func(name, content string) string {
		if name == "build.plan.json" {
			return strings.Replace(content, `"targets": [`, `"targets": [{"id":"`+linux+`"},`, 1)
		}
		return withSource(name, content)
	})
	lock := fixtureLock(t, tc, dir)
	needle := []byte(`"` + linux + `": {` + "\n      " + `"descriptor": "`)
	before, after, ok := bytes.Cut(lock, needle)
	if !ok {
		t.Fatalf("fixture lock has no descriptor for %s", linux)
	}
	changed := append(append(append([]byte{}, before...), needle...), "sha256:"+strings.Repeat("0", 64)...)
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(append(changed, after[len("sha256:")+64:]...)))
	r := Check(dir)
	if got := codes(r); r.Outcome != "missing_prerequisite" || !slices.Contains(got, "TOOL.0015") ||
		!slices.Contains(got, "PLAN.0021") {
		t.Fatalf("outcome %s, codes %v", r.Outcome, got)
	}
}
