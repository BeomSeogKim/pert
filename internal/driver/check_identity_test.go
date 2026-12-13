package driver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/result"
)

func TestInputAndPolicyIdentities(t *testing.T) {
	const (
		pass        = "fixtures/pass"
		fail        = "fixtures/fail"
		compile     = "fixtures/compile"
		fixturePlan = `{"schema":"1.0","package":"app","source_root":"code","targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"test"}`
	)
	p := &plan.Plan{
		Package: "app", SourceRoot: "src", Bindings: []string{"api.bind"}, Policy: []string{"z.rules", "a.rules"},
		Fixtures:        map[string]plan.RuleFixture{"hot": {Pass: pass, Fail: fail, Witness: "missing"}},
		CompileFixtures: []plan.CompileFixture{{Path: compile}},
		Tests:           plan.Tests{Inputs: []string{"data", "src/bad-name.pert"}}, Benchmarks: []plan.Benchmark{{Fixture: "data"}},
	}
	files := fstest.MapFS{
		"src/bad-name.pert":       {Data: []byte("fn a() {}\n")},
		"src/ignored":             {Data: []byte("not Pert")},
		"api.bind":                {Data: []byte("binding")},
		"a.rules":                 {Data: []byte("schema 1.0;\n")},
		"z.rules":                 {Data: []byte("schema 1.0; // hot\n")},
		pass + "/build.plan.json": {Data: []byte(fixturePlan)},
		pass + "/code/a.pert":     {Data: []byte("fn a() {}\n")},
		fail + "/build.plan.json": {Data: []byte(fixturePlan)},
		fail + "/code/a.pert":     {Data: []byte("fn b() {}\n")},
		fail + "/build.lock.json": {Data: []byte("fixture lock is ignored by J15")},
		compile + "/data":         {Data: []byte("compile data")},
		"data":                    {Data: []byte("shared test and benchmark data")},
	}
	digest := func(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
	fileLine := func(logical, content string) string { return "file " + digest(content) + " " + logical + "\n" }
	sorted := func(lines []string) string {
		slices.Sort(lines)
		return strings.Join(lines, "")
	}
	const planBytes, lockBytes = "root plan", "owner lock"
	var inputLines []string
	for path, file := range files {
		if path != "src/ignored" {
			inputLines = append(inputLines, fileLine("app/"+path, string(file.Data)))
		}
	}
	inputLines = append(inputLines, fileLine("app/build.plan.json", planBytes), fileLine("app/build.lock.json", lockBytes))
	identity := func(planBytes, lockBytes string) string {
		id, _ := inputIdentity(files, p, digest(planBytes), digest(lockBytes))
		return id
	}
	inputs := func() string { return identity(planBytes, lockBytes) }
	if got, want := inputs(), digest(sorted(inputLines)); got != want {
		t.Fatalf("V6 identity got %q, want %q", got, want)
	}

	policyLines := []string{fileLine("app/a.rules", string(files["a.rules"].Data)), fileLine("app/z.rules", string(files["z.rules"].Data))}
	fixtureLine := func(kind, dir string) string {
		lines := slices.Concat(policyLines, []string{
			fileLine("app/"+dir+"/build.plan.json", fixturePlan), fileLine("app/build.lock.json", lockBytes),
			fileLine("app/api.bind", "binding"), fileLine("app/"+dir+"/code/a.pert", string(files[dir+"/code/a.pert"].Data)),
		})
		return "fixture app::hot " + kind + " " + digest(sorted(lines)) + "\n"
	}
	const header = "pert-policy 1\nevaluator 0\nschema 1.0\n"
	policy := func() string { return policyIdentity(files, p, digest(lockBytes)) }
	want := digest(header + sorted(policyLines) + fixtureLine("fail", fail) + fixtureLine("pass", pass) + "witness app::hot missing\n")
	if got := policy(); got != want {
		t.Fatalf("P18 identity got %q, want %q", got, want)
	}
	if got := policyIdentity(files, &plan.Plan{Package: "app"}, ""); got != digest(header) {
		t.Fatalf("P18 empty policy got %q", got)
	}
	baseInput, basePolicy := inputs(), policy()
	changed := digest("changed")
	if identity("changed", lockBytes) == baseInput ||
		identity(planBytes, "changed") == baseInput ||
		policyIdentity(files, p, changed) == basePolicy {
		t.Fatal("V6 must include the root plan and lock, and P18 fixtures must include the inherited lock")
	}
	f := p.Fixtures["hot"]
	p.Fixtures["hot"] = plan.RuleFixture{Pass: f.Pass, Fail: f.Fail, Witness: "other"}
	if policy() == basePolicy {
		t.Error("P18 must include the configured witness anchor")
	}
	p.Fixtures["hot"] = f
	for _, change := range []struct {
		path           string
		inputs, policy bool
	}{
		{"src/bad-name.pert", true, false}, {"src/ignored", false, false}, {"data", true, false},
		{"a.rules", true, true}, {"api.bind", true, true},
		{pass + "/code/a.pert", true, true}, {fail + "/build.lock.json", true, false}, {compile + "/data", true, false},
	} {
		t.Run(change.path, func(t *testing.T) {
			original := files[change.path]
			files[change.path] = &fstest.MapFile{Data: []byte("changed")}
			defer func() { files[change.path] = original }()
			if got := inputs(); got == "" || (got != baseInput) != change.inputs {
				t.Errorf("V6 identity got %q after %s edit", got, change.path)
			}
			if got := policy(); got == "" || (got != basePolicy) != change.policy {
				t.Errorf("P18 identity got %q after %s edit", got, change.path)
			}
		})
	}
	delete(files, "data")
	if inputs() != "" || policy() != basePolicy {
		t.Error("missing test input must only prevent the V6 digest")
	}
}

func TestPlanAndToolchainIdentities(t *testing.T) {
	digest := func(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	low, high := "sha256:"+strings.Repeat("1", 64), "sha256:"+strings.Repeat("2", 64)
	components := map[string]string{"compiler": high, "stdlib": low}
	tc := toolchainIdentity(components)
	if want := digest("component " + low + " stdlib\ncomponent " + high + " compiler\n"); tc != want {
		t.Fatalf("V8 identity got %q, want %q", tc, want)
	}
	p := &plan.Plan{Targets: []plan.Target{
		{ID: linux, MinOS: "5.15", MinLibc: "2.35", Features: []string{"z", "a"}}, {ID: arm, MinOS: "13.0"},
	}}
	l := &plan.Lock{Targets: map[string]string{arm: low, linux: high}}
	input, policy := digest("inputs"), digest("policy")
	header := "pert-plan 1\ninput " + input + "\ntoolchain " + tc + "\npolicy "
	targets := "\ntarget " + arm + " 13.0 - - " + low + "\ntarget " + linux + " 5.15 2.35 a,z " + high + "\n"
	if got, want := planIdentity(p, l, input, tc, policy), digest(header+"none"+targets); got != want {
		t.Fatalf("V7 no-policy identity got %q, want %q", got, want)
	}
	p.Policy = []string{"rules"}
	base := planIdentity(p, l, input, tc, policy)
	if want := digest(header + policy + targets); base != want {
		t.Fatalf("V7 identity got %q, want %q", base, want)
	}
	slices.Reverse(p.Targets[0].Features)
	slices.Reverse(p.Targets)
	if got := planIdentity(p, l, input, tc, policy); got != base {
		t.Fatalf("V7 identity depends on target/feature enumeration order: %q", got)
	}
	components["compiler"] = low
	changedTC := toolchainIdentity(components)
	if changedTC == tc || planIdentity(p, l, input, changedTC, policy) == base ||
		planIdentity(p, l, low, tc, policy) == base || planIdentity(p, l, input, tc, low) == base {
		t.Fatal("component, input or policy edit did not change V7/V8 as specified")
	}
	l.Targets[arm] = high
	if planIdentity(p, l, input, tc, policy) == base {
		t.Fatal("descriptor edit did not change V7")
	}
}

func TestCheckConfigurationCommand(t *testing.T) {
	fixtureToolchain(t)
	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/pert").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}
	dir := filepath.Join("testdata", "policy")
	debug := Check(dir)
	cmd := exec.Command(bin, "check", "--config", "release", "--json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("pert check --config release: %v\n%s", err, out)
	}
	var release struct {
		PlanID        string `json:"plan_id"`
		InputHash     string `json:"input_hash"`
		Configuration string `json:"configuration"`
		Toolchain     string `json:"toolchain"`
		RuleSet       string `json:"rule_set"`
		Diagnostics   []struct{ ID string }
	}
	if err := json.Unmarshal(out, &release); err != nil {
		t.Fatal(err)
	}
	policy, ok := debug.Policy.(result.Policy)
	if !ok || policy.Identity == "" || policy.Identity != debug.RuleSet || policy.Report != "no_baseline" {
		t.Fatalf("policy identity/baseline: %+v", debug.Policy)
	}
	if debug.Configuration != "debug" || release.Configuration != "release" || release.PlanID != debug.PlanID ||
		release.InputHash != debug.InputHash || release.Toolchain != debug.Toolchain || release.RuleSet != debug.RuleSet {
		t.Fatalf("unexpected configuration dependence: debug %+v, release %+v", debug, release)
	}
	if len(debug.Diagnostics) != 1 || len(release.Diagnostics) != 1 || debug.Diagnostics[0].ID == release.Diagnostics[0].ID {
		t.Fatalf("V15 should distinguish configurations: debug %+v, release %+v", debug.Diagnostics, release.Diagnostics)
	}
	for _, args := range [][]string{{"--config"}, {"--config", "other"}, {"--config", "debug", "--config", "release"}} {
		if got := Check(dir, args...); got.Outcome != "invalid_invocation" || got.Configuration != unavailable("invalid_invocation") {
			t.Errorf("check %v: %+v", args, got)
		}
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(t.TempDir(), "missing"))
	missing := Check(dir)
	if missing.Outcome != "missing_prerequisite" || missing.PlanID != debug.PlanID || missing.InputHash != debug.InputHash ||
		missing.Toolchain != debug.Toolchain || missing.RuleSet != debug.RuleSet || missing.Policy != unavailable("stage_not_reached") {
		t.Fatalf("V10 identities must derive from the pinned record even without the installed toolchain: %+v", missing)
	}
}

func TestOccurrenceIdentityInputs(t *testing.T) {
	r := result.New("check", nil, "stage_not_reached")
	r.PlanID, r.Configuration = "sha256:"+strings.Repeat("1", 64), "release"
	d := diag.Occurrence{
		Code: "RULE.0001", Target: "aarch64-apple-darwin", Rule: "app::hot", Witness: "decl app::hot",
		Span: unavailable("not_observable"),
	}
	// These two diagnostics are equal in all V15 inputs. D7 sorts by subject
	// before the message, while the compact JSON comparison sees the message first.
	a, b := d, d
	a.Subject, a.Msg = "a", "y"
	b.Subject, b.Msg = "b", "x"
	for _, item := range []string{"", "app/fixtures/fail"} {
		got := rankOccurrences(r, item, []diag.Occurrence{a, b})
		for i, o := range got {
			record := fmt.Sprintf("%s\n%s\nrelease\nRULE.0001\n\napp::hot\ndecl app::hot\n%s\n%d\n", r.PlanID, d.Target, item, 2-i)
			if want := fmt.Sprintf("occ:sha256:%x", sha256.Sum256([]byte(record))); o.ID != want || o.Subject != []string{"a", "b"}[i] {
				t.Errorf("item %q occurrence %d: got %s (%s), want %s", item, i, o.ID, o.Subject, want)
			}
		}
	}
}
