package driver

import (
	"maps"
	"strings"
	"testing"
	"testing/fstest"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/plan"
)

// G9, G10, G25, G26, S31, K22, A12, A16, D6: validate each
// package, retaining independent errors on precisely the checked targets.
func TestPackageValidation(t *testing.T) {
	const mac = "aarch64-apple-darwin"
	const linux = "x86_64-unknown-linux-gnu"
	targets := []string{mac, linux}
	const valid = `@noalloc fn plain() {}
@trusted("The caller supplies a valid pointer.") fn accept(p: RawPtr<u8>) { _ = p; }
`
	type finding struct {
		code, target string
		span         diag.Span
	}
	type probeError struct{ code, text, target string }
	fixtures := []struct {
		pkg, probe string
		errors     []probeError
	}{
		{
			pkg: "app",
			probe: `@fast fn measured() {}
fn bad(p: RawPtr<u8>) { _ = p; }
`,
			errors: []probeError{
				{"ATTR.0001", "@fast", mac}, {"ATTR.0001", "@fast", linux},
				{"AUTH.0007", "RawPtr<u8>", mac}, {"AUTH.0007", "RawPtr<u8>", linux},
			},
		},
		{
			pkg: "alpha",
			probe: `@noalloc() fn measured() {}
@unsafe_call("caller obligation") fn restricted(value: u8) { _ = value; }
fn choose() {
    if target::os == target::Os::Macos { restricted(1u8); } else { plain(); }
}
fn plain() {}
`,
			errors: []probeError{
				{"ATTR.0004", "@noalloc()", mac}, {"ATTR.0004", "@noalloc()", linux},
				{"AUTH.0008", "restricted(1u8)", mac},
			},
		},
		{
			pkg: "beta",
			probe: `@fast fn measured() {}
@unsafe_call("caller obligation") fn restricted(value: u8) { _ = value; }
fn choose() {
    if target::os == target::Os::Macos { plain(); } else { restricted(1u8); }
}
fn plain() {}
`,
			errors: []probeError{
				{"ATTR.0001", "@fast", mac}, {"ATTR.0001", "@fast", linux},
				{"AUTH.0008", "restricted(1u8)", linux},
			},
		},
	}
	for _, name := range []string{"valid", "simultaneous"} {
		t.Run(name, func(t *testing.T) {
			var prog check.Program
			want := make(map[finding]int)
			for _, fixture := range fixtures {
				files := fstest.MapFS{
					"src/clean.pert": {Data: []byte(valid)},
				}
				if name == "simultaneous" {
					files["src/probe.pert"] = &fstest.MapFile{Data: []byte(fixture.probe)}
					for _, e := range fixture.errors {
						start := strings.Index(fixture.probe, e.text)
						if start < 0 || strings.Count(fixture.probe, e.text) != 1 {
							t.Fatalf("%s: expected one span anchor %q", fixture.pkg, e.text)
						}
						span := diag.Span{
							Path:  fixture.pkg + "/src/probe.pert",
							Start: start,
							End:   start + len(e.text),
						}
						want[finding{e.code, e.target, span}] = 1
					}
				}
				c := checkRun{
					fs:      files,
					plan:    &plan.Plan{Package: fixture.pkg, SourceRoot: "src"},
					elapsed: make(map[string]float64),
				}
				parsed, ds := c.parse()
				if len(ds) != 0 {
					t.Fatalf("%s: parse: %v", fixture.pkg, ds)
				}
				prog.Packages = append(prog.Packages, parsed.Packages[0])
			}
			c := checkRun{elapsed: make(map[string]float64)}
			got := make(map[finding]int)
			for _, d := range c.checkProgram(&prog, targets, nil) {
				span, ok := d.Span.(diag.Span)
				if !ok || d.Sev != diag.Error {
					t.Errorf("unexpected diagnostic: %+v", d)
				}
				got[finding{d.Code, d.Target, span}]++
			}
			if !maps.Equal(got, want) {
				t.Errorf("diagnostic counts by code, target and span:\n got %v\nwant %v", got, want)
			}
		})
	}
}
