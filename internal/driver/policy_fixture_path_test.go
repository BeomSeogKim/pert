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

	"pert/internal/result"
)

// G25, J20–J23, J35, P18–P19, P22: construct external baselines from
// explicit logical names and raw bytes before asking Check to compare them.
func TestPolicyFixtureOwnerPaths(t *testing.T) {
	tc := fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), "@noalloc\nfn a() {}\n")
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	ownerPlan := filepath.Join(dir, "build.plan.json")
	const config = `{"schema":"1.0","package":"app","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"}],"bindings":["api.bind"],"policy":["rules.rules"]`
	const fixtures = `,"fixtures":{"hot":{"pass":"fixtures/hot-pass","fail":"fixtures/hot-fail","witness":"missing_contract"}}`
	writeFile(t, ownerPlan, config+fixtures+"}")
	writeFile(t, filepath.Join(dir, "api.bind"), "binding input")
	for _, kind := range []string{"fail", "pass"} {
		fixture := filepath.Join(dir, "fixtures", "hot-"+kind)
		if err := os.Rename(filepath.Join(fixture, "src"), filepath.Join(fixture, "code")); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(fixture, "build.plan.json"),
			strings.Replace(fixturePlan, `"toolchain":`, `"source_root":"code","toolchain":`, 1))
	}
	digest := func(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }
	line := func(logical, disk string) string { return "file " + digest(read(disk)) + " app/" + logical + "\n" }
	const header = "pert-policy 1\nevaluator 0\nschema 1.0\n"
	policyRecord := func(ownerRelative bool) string {
		record := header + line("rules.rules", "rules.rules")
		for _, kind := range []string{"fail", "pass"} {
			disk := "fixtures/hot-" + kind + "/"
			logical := ""
			if ownerRelative {
				logical = disk
			}
			lines := []string{
				line("rules.rules", "rules.rules"), line("build.lock.json", "build.lock.json"),
				line("api.bind", "api.bind"), line(logical+"build.plan.json", disk+"build.plan.json"),
				line(logical+"code/a.pert", disk+"code/a.pert"),
			}
			slices.Sort(lines)
			record += "fixture app::hot " + kind + " " + digest([]byte(strings.Join(lines, ""))) + "\n"
		}
		return record + "witness app::hot missing_contract\n"
	}
	baselines := func() (string, string) {
		t.Helper()
		writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
		return digest([]byte(policyRecord(true))), digest([]byte(policyRecord(false)))
	}
	owner, legacy := baselines()
	t.Run("fixtures", func(t *testing.T) {
		assertFixturePolicyBaseline(t, Check(dir, "--expect-policy", owner), owner, owner)
		assertFixturePolicyBaseline(t, Check(dir, "--expect-policy", legacy), owner, legacy)
	})
	t.Run("inherited_binding", func(t *testing.T) {
		writeFile(t, filepath.Join(dir, "api.bind"), "changed binding input")
		current, _ := baselines()
		if current == owner {
			t.Fatal("the inherited binding edit and relock must change the external digest")
		}
		assertFixturePolicyBaseline(t, Check(dir, "--expect-policy", current), current, current)
		assertFixturePolicyBaseline(t, Check(dir, "--expect-policy", owner), current, owner)
	})
	t.Run("no_fixtures", func(t *testing.T) {
		writeFile(t, filepath.Join(dir, "rules.rules"), "schema 1.0;\n")
		noFixtures := digest([]byte(header + line("rules.rules", "rules.rules")))
		writeFile(t, ownerPlan, config+"}")
		assertFixturePolicyBaseline(t, Check(dir, "--expect-policy", noFixtures), noFixtures, noFixtures)
	})
}

func assertFixturePolicyBaseline(t *testing.T, r *result.Result, identity, expected string) {
	t.Helper()
	outcome, baseline, report := "satisfied", "equal", "clean_match"
	var facts []string
	if expected != identity {
		outcome, baseline, report = "violated", "differs", "mismatch"
		facts = []string{"expected", expected, "identity", identity}
	}
	type diagnostic struct {
		Code string   `json:"code"`
		Fact []string `json:"fact"`
		Rule string   `json:"rule"`
	}
	verify := func(format, gotOutcome string, policy result.Policy, diagnostics []diagnostic) {
		t.Helper()
		if gotOutcome != outcome || policy.Identity != identity || policy.Expected != expected ||
			policy.Baseline != baseline || policy.RuleResult != "satisfied" || policy.Report != report {
			t.Errorf("%s: outcome %s, policy %+v; want %s, %s, %s, %s, %s", format, gotOutcome, policy,
				outcome, identity, expected, baseline, report)
		}
		if (facts == nil && len(diagnostics) != 0) ||
			(facts != nil && (len(diagnostics) != 1 || diagnostics[0].Code != "RULE.0003" ||
				diagnostics[0].Rule != "" || !slices.Equal(diagnostics[0].Fact, facts))) {
			t.Errorf("%s: diagnostics %+v, want RULE.0003 facts %v on mismatch only", format, diagnostics, facts)
		}
	}
	var rendered bytes.Buffer
	var wire struct {
		Outcome     string        `json:"outcome"`
		Policy      result.Policy `json:"policy"`
		Diagnostics []diagnostic  `json:"diagnostics"`
	}
	if err := r.WriteJSON(&rendered); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rendered.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	verify("JSON", wire.Outcome, wire.Policy, wire.Diagnostics)
	rendered.Reset()
	if err := r.WriteText(&rendered); err != nil {
		t.Fatal(err)
	}
	header, body, _ := strings.Cut(rendered.String(), "\n")
	var policy result.Policy
	var diagnostics []diagnostic
	for line := range strings.SplitSeq(body, "\n") {
		tag, rest, _ := strings.Cut(line, "\t")
		if tag != "diag" && tag != "policy" {
			continue
		}
		fields := make(map[string]json.RawMessage)
		for field := range strings.SplitSeq(rest, "\t") {
			key, value, _ := strings.Cut(field, "=")
			fields[key] = json.RawMessage(value)
		}
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if tag == "policy" {
			err = json.Unmarshal(data, &policy)
		} else {
			var d diagnostic
			err = json.Unmarshal(data, &d)
			diagnostics = append(diagnostics, d)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	verify("text", strings.TrimPrefix(header, "result 1.1 check "), policy, diagnostics)
}
