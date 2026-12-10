package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/golden"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/toolchain"
)

func TestCheckGoldens(t *testing.T) {
	for _, name := range []string{"ok", "syntax", "lexical", "noplan", "badplan", "nolock", "badlock", "badname", "deps", "undefined", "badtype", "policy", "noncanonical", "digest"} {
		t.Run(name, func(t *testing.T) {
			r, _ := run(t, name)
			// Keep V3's measured stage set in both snapshots, with deterministic
			// durations. The command's actual results use the measured values.
			for stage, ms := range r.ElapsedMS {
				if ms < 0 {
					t.Fatalf("%s duration is negative: %g", stage, ms)
				}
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
				golden.Check(t, filepath.Join("testdata", name, output.name), b.Bytes())
			}
		})
	}
}

func TestCheckStagesAndBindings(t *testing.T) {
	tc := fixtureToolchain(t)
	const binding = `"bindings":["api.bindings"]`
	dir := packageCopy(t, "ok", func(name, src string) string {
		switch name {
		case "build.plan.json":
			return strings.TrimSpace(src[:strings.LastIndex(src, "}")]) + "," + binding + "}"
		}
		return src
	})
	bindingPath := filepath.Join(dir, "api.bindings")
	writeFile(t, bindingPath, "binding")
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	r := Check(dir)
	if r.Outcome != "satisfied" || !r.End.Complete || len(r.ElapsedMS) != 8 || r.Format != "canonical" {
		t.Fatalf("outcome %s, end %+v, stages %v, diagnostics %v", r.Outcome, r.End, r.ElapsedMS, r.Diagnostics)
	}
	stages := r.Targets[0].(result.Target).Stages
	if stages.Check.Outcome != "ok" {
		t.Fatalf("check stage: %+v", stages.Check)
	}
	for _, s := range []result.Stage{stages.Emit, stages.Link, stages.Exec} {
		if s.Outcome != "not_requested" {
			t.Fatalf("unexpected completed stage: %+v", s)
		}
	}

	writeFile(t, bindingPath, "changed binding")
	r = Check(dir)
	if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PLAN.0021" {
		t.Fatalf("changed binding: outcome %s, diagnostics %v", r.Outcome, r.Diagnostics)
	}
	writeFile(t, bindingPath, "binding")

	root := filepath.Join(dir, "src")
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	r = Check(dir)
	if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PLAN.0022" || len(r.ElapsedMS) != 4 {
		t.Fatalf("outcome %s, stages %v, diagnostics %v", r.Outcome, r.ElapsedMS, r.Diagnostics)
	}
	if strings.Contains(r.Diagnostics[0].Msg, dir) {
		t.Fatalf("diagnostic contains a checkout path: %q", r.Diagnostics[0].Msg)
	}
}

func TestCheckOrdersAndGroupsTargetIndependentErrors(t *testing.T) {
	tc := fixtureToolchain(t)
	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	dir := packageCopy(t, "syntax", func(name, src string) string {
		switch name {
		case "build.plan.json":
			return strings.Replace(src, `"targets": [`, `"targets": [{"id":"`+linux+`"},`, 1)
		}
		return src
	})
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	writeFile(t, filepath.Join(dir, "src", "b.pert"), "\"unterminated\n")
	r := Check(dir)
	if r.Outcome != "violated" || r.End.Errors != 4 || len(r.Diagnostics) != 4 {
		t.Fatalf("outcome %s, end %+v, diagnostics %+v", r.Outcome, r.End, r.Diagnostics)
	}
	for i, want := range []struct{ code, target string }{
		{"LEX.0007", arm}, {"LEX.0007", linux}, {"SYN.0001", arm}, {"SYN.0001", linux},
	} {
		d := r.Diagnostics[i]
		if d.Code != want.code || d.Target != want.target {
			t.Fatalf("diagnostic %d got %s/%s, want %s/%s", i, d.Code, d.Target, want.code, want.target)
		}
	}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("diag\tcode=%q\ttargets=[%q,%q]", "LEX.0007", arm, linux)
	group := fmt.Sprintf("\tid=[%q,%q]", r.Diagnostics[0].ID, r.Diagnostics[1].ID)
	if !strings.Contains(b.String(), prefix) ||
		!strings.Contains(b.String(), group) || strings.Count(b.String(), "\ndiag\t") != 2 {
		t.Fatalf("target-independent diagnostics did not group: %s", b.String())
	}
}

func TestCheckAllocationContract(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	policyPath := filepath.Join(dir, "rules.rules")

	src := filepath.Join(dir, "src", "a.pert")
	writeFile(t, src, "@noalloc\nfn a() {}\n")
	r := Check(dir)
	p, ok := r.Policy.(result.Policy)
	if r.Outcome != "satisfied" || len(r.Diagnostics) != 0 || !ok || len(p.Rules) != 1 || p.Rules[0].Outcome != "satisfied" {
		t.Fatalf("verified Contract row: outcome %s, policy %+v, diagnostics %v", r.Outcome, r.Policy, r.Diagnostics)
	}

	writeFile(t, src, "@noalloc\nfn a(b: Buffer) { _ = b; }\n")
	r = Check(dir)
	if r.Outcome != "violated" || r.End.Errors != 2 || len(r.Diagnostics) != 2 ||
		r.Diagnostics[0].Code != "COST.0002" || r.Diagnostics[1].Code != "RULE.0001" {
		t.Fatalf("unknown allocation: outcome %s, diagnostics %v", r.Outcome, r.Diagnostics)
	}
	writeFile(t, src, "@noalloc\nfn a() -> u8 { return missing(); }\n")
	r = Check(dir)
	if len(r.Diagnostics) != 2 || r.Diagnostics[0].Code != "NAME.0001" ||
		r.Diagnostics[1].Code != "RULE.0002" || r.Diagnostics[1].Rule != "app::hot" || r.Diagnostics[1].Subject != "app::a::a" {
		t.Fatalf("failed binding with incomplete contract: diagnostics %v", r.Diagnostics)
	}
	p, ok = r.Policy.(result.Policy)
	if !ok || p.RuleResult != "indeterminate" || len(p.Rules) != 1 || p.Rules[0].Outcome != "indeterminate" {
		t.Fatalf("policy with incomplete contract: %+v", r.Policy)
	}

	writeFile(t, src, "fn a(unused: u8) {}\n")
	if err := os.Remove(policyPath); err != nil {
		t.Fatal(err)
	}
	r = Check(dir)
	if r.Outcome != "violated" || r.End.Errors != 1 || r.End.Reports != 1 || r.Diagnostics[0].Code != "PLAN.0022" ||
		r.Diagnostics[1].Code != "NAME.0009" || r.Diagnostics[1].Sev != diag.Report {
		t.Fatalf("missing policy and report: outcome %s, diagnostics %v", r.Outcome, r.Diagnostics)
	}
	writeFile(t, policyPath, "schema 1.0;\n")
	setFixtureMappings(t, dir, "{}")
	r = Check(dir)
	if r.Outcome != "satisfied" || r.End.Errors != 0 || r.End.Reports != 1 {
		t.Fatalf("report-only check: outcome %s, diagnostics %v", r.Outcome, r.Diagnostics)
	}
}

func TestCheckPolicyTargetsAndExemptions(t *testing.T) {
	tc := fixtureToolchain(t)
	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	dir := packageCopy(t, "policy", func(name, contents string) string {
		if name == "build.plan.json" {
			return strings.Replace(contents, `"targets": [`, `"targets": [{"id":"`+linux+`"},`, 1)
		}
		return contents
	})
	writeFile(t, filepath.Join(dir, "src", "a.pert"), "fn a() -> u8 { return b(); }\nfn b() -> u8 { return 1; }\n")
	writeFile(t, filepath.Join(dir, "rules.rules"), `schema 1.0;
select all = Decl;
select none = Decl where under(app::missing);
rule z exemptible every all must not exists(calls, true) because "no calls";
rule missing every none must true because "required";
rule b every all must not true because "stop b";
rule a every all must not true because "stop a";
exempt z at call app::a::a -> app::a::b because "allowed";
`)
	var mappings []string
	for _, rule := range []string{"z", "missing", "b", "a"} {
		pass, fail := "fixtures/"+rule+"-pass", "fixtures/"+rule+"-fail"
		makeRuleFixture(t, dir, pass, "fn a() {}\n")
		makeRuleFixture(t, dir, fail, "fn a() {}\n//~ RULE.0001 rule="+rule+" as=witness \"fn a() {}\"\n")
		mappings = append(mappings, fmt.Sprintf(`%q:{"pass":%q,"fail":%q,"witness":"witness"}`, rule, pass, fail))
	}
	setFixtureMappings(t, dir, "{"+strings.Join(mappings, ",")+"}")
	lock := fixtureLock(t, tc, dir)
	lockPath := filepath.Join(dir, "build.lock.json")
	writeFile(t, lockPath, string(lock))
	r := Check(dir)
	items := r.Evidence.(result.CheckEvidence).Items.([]result.CheckFixture)
	if len(items) != 8 || slices.ContainsFunc(items, func(item result.CheckFixture) bool { return item.Target != arm }) {
		t.Fatalf("fixtures should only run on their declared target: %+v", items)
	}
	var parentPolicyDiagnostics []diag.Occurrence
	for _, d := range r.Diagnostics {
		if d.Code != "RULE.0006" {
			parentPolicyDiagnostics = append(parentPolicyDiagnostics, d)
		}
	}
	p, ok := r.Policy.(result.Policy)
	if r.Outcome != "violated" || !ok || p.Exemptions != 1 || len(p.Exempted) != 2 || len(p.Rules) != 8 || len(parentPolicyDiagnostics) != 10 {
		t.Fatalf("multi-target policy: outcome %s, policy %+v, diagnostics %v", r.Outcome, r.Policy, r.Diagnostics)
	}
	for i, target := range []string{arm, linux} {
		e := p.Exempted[i]
		if e.Target != target || e.Rule != "app::z" || e.Witness != "call app::a::a -> app::a::b" ||
			len(e.Spans) != 1 || e.Spans[0].Path != "app/src/a.pert" || e.Because != "allowed" {
			t.Errorf("exemption %d: %+v", i, e)
		}
		d := parentPolicyDiagnostics[i]
		if d.Code != "RULE.0007" || d.Target != target {
			t.Errorf("non-witness %d: %+v", i, d)
		}
	}
	for i, d := range parentPolicyDiagnostics[2:] {
		rule := []string{"app::a", "app::b"}[i/4]
		target := []string{arm, linux}[(i/2)%2]
		subject := []string{"app::a::a", "app::a::b"}[i%2]
		if d.Code != "RULE.0001" || d.Rule != rule || d.Target != target || d.Subject != subject {
			t.Errorf("witness %d: %+v", i, d)
		}
	}

	// J17: a target descriptor mismatch does not gate the other target.
	needle := []byte(`"` + linux + `": {` + "\n      " + `"descriptor": "`)
	before, after, ok := bytes.Cut(lock, needle)
	if !ok {
		t.Fatalf("fixture lock has no descriptor for %s", linux)
	}
	changed := append(append(append([]byte{}, before...), needle...), "sha256:"+strings.Repeat("0", 64)...)
	changed = append(changed, after[len("sha256:")+64:]...)
	writeFile(t, lockPath, string(changed))
	r = Check(dir)
	if r.Outcome != "missing_prerequisite" || r.Diagnostics[0].Code != "PLAN.0021" || r.Diagnostics[0].Target != linux {
		t.Fatalf("descriptor mismatch: outcome %s, diagnostics %v", r.Outcome, r.Diagnostics)
	}
	if r.Targets[0].(result.Target).Stages.Check.Reason != "missing_prerequisite" ||
		r.Targets[1].(result.Target).Stages.Check.Outcome != "failed" {
		t.Fatalf("descriptor mismatch stage records: %+v", r.Targets)
	}
	for _, d := range r.Diagnostics[1:] {
		if d.Target != arm {
			t.Errorf("unexpected diagnostic for an unverified target: %+v", d)
		}
	}
}

// J36: regenerate the checked-in locks, including the CLI fixture's, from
// the test toolchain. The pin mismatch fixture changes only the compiler pin.
func TestCheckFixtureLocks(t *testing.T) {
	tc := fixtureToolchain(t)
	for _, name := range []string{"ok", "syntax", "lexical", "badname", "undefined", "badtype", "policy", "noncanonical", "digest"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			lock := fixtureLock(t, tc, dir)
			if name == "digest" {
				digest, err := tc.ComponentDigest("compiler")
				if err != nil {
					t.Fatal(err)
				}
				lock = bytes.Replace(lock, []byte(digest), []byte("sha256:"+strings.Repeat("0", 64)), 1)
			}
			golden.Check(t, filepath.Join(dir, "build.lock.json"), lock)
		})
	}
}

func fixtureToolchain(t *testing.T) *toolchain.Toolchain {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("testdata", "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", root)
	tc, ds := toolchain.Open(root)
	if len(ds) != 0 {
		t.Fatalf("fixture toolchain: %v", ds)
	}
	return tc
}

func fixtureLock(t *testing.T, tc *toolchain.Toolchain, dir string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "build.plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, ds := plan.Parse(&source.File{Path: "build.plan.json", Bytes: b})
	if len(ds) != 0 {
		t.Fatalf("fixture plan: %v", ds)
	}
	p.Bindings = logicalBindings(p)
	lock, err := toolchain.WriteLock(p, tc, dir)
	if err != nil {
		t.Fatal(err)
	}
	return lock
}

func TestOccurrenceOrdinals(t *testing.T) {
	const target = "aarch64-apple-darwin"
	span := diag.Span{Path: "app/src/a.pert", Start: 3, End: 4}
	makeOccurrence := func(msg string) diag.Occurrence {
		return diag.Occurrence{Code: "SYN.0001", Sev: diag.Error, Span: span, Msg: msg}
	}
	r := result.New("check", nil, "stage_not_reached")
	recordDiagnostics(r, []string{target}, []diag.Occurrence{makeOccurrence("b"), makeOccurrence("a")})
	for i, d := range r.Diagnostics {
		msg := []string{"a", "b"}[i]
		input := fmt.Sprintf("\n%s\n\nSYN.0001\n[\"app/src/a.pert\",3,4]\n\n\n\n%d\n", target, i+1)
		if want := fmt.Sprintf("occ:sha256:%x", sha256.Sum256([]byte(input))); d.ID != want || d.Msg != msg {
			t.Errorf("diagnostic %d: got %s %q, want %s %q", i, d.ID, d.Msg, want, msg)
		}
	}
}

func packageCopy(t *testing.T, fixture string, change func(name, content string) string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"build.plan.json", "build.lock.json", "src/a.pert"} {
		contents, err := os.ReadFile(filepath.Join("testdata", fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name), change(name, string(contents)))
	}
	if fixture == "policy" {
		if err := os.CopyFS(filepath.Join(dir, "fixtures"), os.DirFS(filepath.Join("testdata", fixture, "fixtures"))); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setFixtureMappings(t *testing.T, dir, mappings string) {
	t.Helper()
	path := filepath.Join(dir, "build.plan.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	fields["fixtures"] = json.RawMessage(mappings)
	data, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data))
}
