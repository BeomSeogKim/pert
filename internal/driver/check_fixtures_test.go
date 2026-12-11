package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/golden"
	"pert/internal/result"
	"pert/internal/source"
)

const fixturePlan = `{"schema":"1.0","package":"app","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"}]}`

func copyPolicyPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "policy"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func makeRuleFixture(t *testing.T, owner, path, src string) {
	t.Helper()
	dir := filepath.Join(owner, path)
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "build.plan.json"), fixturePlan)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), src)
}

func TestRuleFixtureContracts(t *testing.T) {
	fixtureToolchain(t)
	const marker = "//~ RULE.0001 rule=hot as=missing_contract \"fn a() {}\"\n"
	for _, tc := range []struct {
		name, change, src, failingItem string
		codes                          []string
	}{
		{name: "pair"},
		{name: "no-violation", change: "hot-fail", src: "@noalloc\nfn a() {}\n" + marker,
			failingItem: "hot-fail", codes: []string{"FIXTURE.0004"}},
		{name: "error-in-pass", change: "hot-pass", src: "const wrong: usize = false;\n",
			failingItem: "hot-pass", codes: []string{"TYPE.0001", "RULE.0007", "FIXTURE.0005"}},
		{name: "wrong-witness", change: "hot-fail", src: "fn a() {}\n" + strings.Replace(marker, "missing_contract", "wrong", 1),
			failingItem: "hot-fail", codes: []string{"RULE.0001", "FIXTURE.0003"}},
		{name: "wrong-span", change: "hot-fail", src: "fn a() {}\n" + strings.Replace(marker, "fn a() {}", "a", 1),
			failingItem: "hot-fail", codes: []string{"RULE.0001", "FIXTURE.0004"}},
		{name: "malformed-marker", change: "hot-fail", src: "fn a() {}\n" + strings.TrimSuffix(marker, "\n") + " \n",
			failingItem: "hot-fail", codes: []string{"RULE.0001", "FIXTURE.0001"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPolicyPackage(t)
			writeFile(t, filepath.Join(dir, "src", "a.pert"), "@noalloc\nfn a() {}\n")
			// J15: even an unreadable-as-JSON fixture lock is irrelevant.
			writeFile(t, filepath.Join(dir, "fixtures", "hot-fail", "build.lock.json"), "not a lock")
			if tc.change != "" {
				writeFile(t, filepath.Join(dir, "fixtures", tc.change, "src", "a.pert"), tc.src)
			}
			r := Check(dir)
			items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
			if !r.End.Complete || r.End.Reports != 0 || len(items) != 2 {
				t.Fatalf("end %+v, items %+v", r.End, items)
			}
			for i, name := range []string{"hot-fail", "hot-pass"} {
				item := items[i]
				if item.ID != "app/fixtures/"+name || !item.Entered {
					t.Fatalf("item %d: %+v", i, item)
				}
				expectedCodes := []string{}
				if name == tc.failingItem {
					expectedCodes = tc.codes
					if item.Outcome != "fail" || r.Outcome != "violated" || r.End.Errors != 1 || len(r.Diagnostics) != 1 {
						t.Fatalf("outcome %s, end %+v, item %+v, diagnostics %v", r.Outcome, r.End, item, r.Diagnostics)
					}
					d := r.Diagnostics[0]
					if d.Code != "RULE.0006" || d.Rule != "app::hot" ||
						!slices.Equal(d.Fact, []string{"item", item.ID, item.Target}) || !slices.Equal(item.Occurrences, []string{d.ID}) {
						t.Fatalf("item link: %+v, diagnostic %+v", item, d)
					}
				} else {
					if item.Outcome != "pass" || len(item.Occurrences) != 0 {
						t.Fatalf("passing item: %+v", item)
					}
					if name == "hot-fail" {
						expectedCodes = []string{"RULE.0001"}
					}
				}
				var actual []string
				for _, d := range item.Diagnostics {
					actual = append(actual, d.Code)
					if d.ID == "" || d.Target != item.Target {
						t.Errorf("unidentified fixture diagnosis: %+v", d)
					}
				}
				if !slices.Equal(actual, expectedCodes) {
					t.Fatalf("%s diagnostics = %v, want %v", name, actual, expectedCodes)
				}
			}
			if tc.failingItem == "" && (r.Outcome != "satisfied" || r.End.Errors != 0 || len(r.Diagnostics) != 0) {
				t.Fatalf("passing pair: outcome %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
			}
			if tc.name == "pair" || tc.name == "wrong-witness" {
				var output bytes.Buffer
				if err := r.WriteText(&output); err != nil {
					t.Fatal(err)
				}
				var records []string
				for line := range strings.SplitSeq(output.String(), "\n") {
					if strings.HasPrefix(line, "item\t") {
						records = append(records, line)
					}
				}
				golden.Check(t, filepath.Join("testdata", "rule-fixtures", tc.name+".txt"), []byte(strings.Join(records, "\n")+"\n"))
			}
		})
	}
}

func TestRuleFixturePlans(t *testing.T) {
	fixtureToolchain(t)
	const pass = "fixtures/hot-pass"
	for _, tc := range []struct {
		name, code string
		change     func(*testing.T, string)
	}{
		{"empty-prohibited-key", "PLAN.0023", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, pass, "build.plan.json"), strings.TrimSuffix(fixturePlan, "}")+`,"tests":{}}`)
		}},
		{"foreign-target", "PLAN.0023", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, pass, "build.plan.json"), strings.Replace(fixturePlan, "aarch64-apple-darwin", "x86_64-unknown-linux-gnu", 1))
		}},
		{"missing-mapping", "PLAN.0015", func(t *testing.T, dir string) {
			setFixtureMappings(t, dir, "{}")
		}},
		{"unlisted-rule", "PLAN.0015", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "rules.rules"), "schema 1.0;\n")
		}},
		{"duplicated-location", "PLAN.0024", func(t *testing.T, dir string) {
			setFixtureMappings(t, dir, `{"hot":{"pass":"fixtures/hot-pass","fail":"fixtures/hot-pass","witness":"missing_contract"}}`)
		}},
		{"owner-source-root", "PLAN.0024", func(t *testing.T, dir string) {
			setFixtureMappings(t, dir, `{"hot":{"pass":"src","fail":"fixtures/hot-fail","witness":"missing_contract"}}`)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := copyPolicyPackage(t)
			tc.change(t, dir)
			r := Check(dir)
			if r.Outcome != "invalid_invocation" || r.End.Complete || r.End.Errors != 1 || r.Diagnostics[0].Code != tc.code {
				t.Fatalf("outcome %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
			}
		})
	}
}

func TestRuleFixturesRunWhenOwnerSourceFails(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), "fn a( {\n")
	r := Check(dir)
	items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
	if r.End.Complete || len(items) != 2 || slices.ContainsFunc(items, func(item result.CheckFixture) bool {
		return !item.Entered || item.Outcome != "pass"
	}) {
		t.Fatalf("end %+v, items %+v", r.End, items)
	}
}

// J39: once a fixture plan and root are validated, an unreadable source
// is a missing prerequisite of that item and does not decide its contract.
func TestRuleFixtureUnreadableSource(t *testing.T) {
	fixtureToolchain(t)
	for _, name := range []string{"hot-pass", "hot-fail"} {
		t.Run(name, func(t *testing.T) {
			dir := copyPolicyPackage(t)
			writeFile(t, filepath.Join(dir, "src", "a.pert"), "@noalloc\nfn a() {}\n")
			id := "fixtures/" + name
			file := filepath.Join(dir, id, "src", "a.pert")
			if err := os.Chmod(file, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(file, 0o644) })
			if _, err := os.ReadFile(file); !os.IsPermission(err) {
				t.Skip("test requires a filesystem that enforces file read permissions")
			}
			r := Check(dir)
			if r.Outcome != "missing_prerequisite" || result.ExitStatus(r.Outcome) != 2 || r.End.Complete || len(r.Diagnostics) != 0 {
				t.Errorf("check: %s, end %+v, diagnostics %v", r.Outcome, r.End, r.Diagnostics)
			}
			items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
			if len(items) != 2 {
				t.Fatalf("items: %+v", items)
			}
			for _, item := range items {
				if item.ID != "app/"+id {
					if !item.Entered || item.Outcome != "pass" {
						t.Errorf("unaffected item: %+v", item)
					}
					continue
				}
				if !item.Entered || item.Outcome != "unavailable" || item.Reason != "missing_prerequisite" ||
					len(item.Occurrences) != 0 || len(item.Diagnostics) != 1 || item.Diagnostics[0].Code != "PLAN.0022" ||
					item.Diagnostics[0].Target != item.Target || item.Diagnostics[0].ID == "" {
					t.Errorf("unreadable item: %+v", item)
				}
			}
			if stage := r.Targets[0].(result.Target).Stages.Check; stage.Outcome != "ok" {
				t.Errorf("owner check stage: %+v", stage)
			}
		})
	}
}

func TestRuleFixtureDiagnosticUsesEnvelopeIdentity(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	debug := Check(dir)
	release := Check(dir, "--config", "release")
	if id, ok := debug.PlanID.(string); !ok || id == "" || release.PlanID != id || release.RuleSet != debug.RuleSet {
		t.Fatalf("identities for debug and release: plan %v / %v, rules %v / %v", debug.PlanID, release.PlanID, debug.RuleSet, release.RuleSet)
	}
	var ids []string
	for _, r := range []*result.Result{debug, release} {
		items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
		if len(items) != 2 || len(items[0].Diagnostics) != 1 || items[0].Diagnostics[0].ID == "" {
			t.Fatalf("missing occurrence identity in %v: %+v", r.Configuration, items)
		}
		ids = append(ids, items[0].Diagnostics[0].ID)
	}
	if ids[0] == ids[1] {
		t.Fatalf("fixture occurrence reused ID %s across debug and release", ids[0])
	}
}

func TestFixtureMarkerLocators(t *testing.T) {
	const target = "aarch64-apple-darwin"
	file := &source.File{Path: "app/fixtures/fail/src/a.pert", Bytes: []byte(
		"fn  a() { _ = false; _ = false; }\r\n" +
			"//~ RULE.0001 rule=hot as=witness \"fn a() { _ = false; _ = false; }\"..\r\n" +
			"//~ TYPE.0001 target=" + target + " ^\"false\"#2\r\n" +
			"//~ TYPE.0001 \"fals\"#2^\r\n")}
	markers, ds := fixtureMarkers([]*source.File{file}, []string{target}, "app", "hot", "witness")
	if len(ds) != 0 || len(markers) != 3 {
		t.Fatalf("markers %+v, diagnostics %v", markers, ds)
	}
	start := strings.LastIndex(string(file.Bytes[:markers[0].span.End]), "false")
	multiline := diag.Span{Path: file.Path, Start: 0, End: markers[0].span.End + 3}
	errors := []diag.Occurrence{
		{Code: "RULE.0001", Rule: "app::hot", Span: multiline, Msg: "message text does not enter the comparison"},
		{Code: "TYPE.0001", Span: diag.Span{Path: file.Path, Start: start, End: start}},
		{Code: "TYPE.0001", Span: diag.Span{Path: file.Path, Start: start + 4, End: start + 4}},
	}
	if !matchFixtureErrors(markers, errors, target) || matchFixtureErrors(markers, errors[:2], target) {
		t.Fatalf("markers %+v, errors %v", markers, errors)
	}
}

// V4, G13, J22: a rule fixture that needs a signature set its inherited
// pins cannot supply is a missing prerequisite of its target, not a failed
// fixture contract (RULE.0006).
func TestRuleFixtureMissingSignatures(t *testing.T) {
	tc := fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), "@noalloc\nfn a() {}\n")
	plan, err := os.ReadFile(filepath.Join(dir, "build.plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "build.plan.json"),
		strings.Replace(string(plan), `"policy":`, `"bindings": ["catalog.json"], "policy":`, 1))
	writeFile(t, filepath.Join(dir, "catalog.json"), `{"schema":"1.0","targets":null}`)
	passSrc := filepath.Join(dir, "fixtures", "hot-pass", "src", "a.pert")
	src, err := os.ReadFile(passSrc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, passSrc, string(src)+`@assume_abi("Project signature.")
@unsafe_call("Fixture obligation.")
@authority(none)
extern(C, "fixture_size") fn fixture_size();
`)
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	r := Check(dir)
	if r.Outcome != "missing_prerequisite" || result.ExitStatus(r.Outcome) != 2 || r.End.Complete {
		t.Fatalf("outcome %s, end %+v, diagnostics %+v", r.Outcome, r.End, r.Diagnostics)
	}
	if slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool { return d.Code == "RULE.0006" }) {
		t.Errorf("a missing prerequisite is reported as a failed fixture: %+v", r.Diagnostics)
	}
	items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
	for _, item := range items {
		if item.ID == "app/fixtures/hot-pass" &&
			(item.Outcome != "unavailable" || item.Reason != "missing_prerequisite" ||
				!slices.ContainsFunc(item.Diagnostics, func(d diag.Occurrence) bool { return d.Code == "TARGET.0003" })) {
			t.Errorf("item %+v", item)
		}
	}
}
