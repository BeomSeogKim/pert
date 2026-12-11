package driver

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pert/internal/golden"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/syntax"
)

const testsDir = "testdata/tests"

func copyTestPackage(t *testing.T, path string) string {
	t.Helper()
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("xcrun not found")
	}
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(path)); err != nil {
		t.Fatal(err)
	}
	return dir
}

// V3: observed durations and the host clang's object and executable bytes
// vary; everything else of the text result is compared exactly.
var testVolatile = regexp.MustCompile(`(\tms=)[0-9.e+-]+|((?:emit|link)=\["ok",)"sha256:[0-9a-f]{64}"`)

func checkTestGolden(t *testing.T, r *result.Result, name string) {
	t.Helper()
	var text bytes.Buffer
	if err := WriteTestText(&text, r); err != nil {
		t.Fatal(err)
	}
	masked := testVolatile.ReplaceAllString(text.String(), `$1$2"*"`)
	golden.Check(t, filepath.Join(testsDir, "expected", name+".txt"), []byte(masked))
	var encoded bytes.Buffer
	if err := r.WriteJSON(&encoded); err != nil || !json.Valid(encoded.Bytes()) {
		t.Fatalf("JSON result: %v", err)
	}
}

// X7, X9-X11, E13, V4: the four milestone tests pass in both
// configurations; the trap test passes only by trapping index_out_of_bounds.
func TestTestMilestone(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(milestoneDir, "clean"))
	r := Test(dir, nil)
	if r.Outcome != "passed" {
		t.Fatalf("outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	checkTestGolden(t, r, "milestone")
	items := r.Evidence.(testEvidence).Items
	if len(items) != 4 || items[0].ID != "app::codec::hot::bad_index" || items[0].Trap == nil ||
		items[0].Trap.Kind != "index_out_of_bounds" {
		t.Fatalf("items: %+v", items)
	}
	if release := Test(dir, []string{"--config", "release"}); release.Outcome != "passed" || release.Configuration != "release" {
		t.Fatalf("release outcome %s: %v", release.Outcome, release.Diagnostics)
	}
	// Q-I: the test executable is not part of the product output.
	if entries, err := os.ReadDir(filepath.Join(dir, "build", darwinARM64, "debug", "test")); err != nil || len(entries) != 0 {
		t.Fatalf("test build directory: %v %v", entries, err)
	}
}

// X5, X7, E13: a trap test that does not trap, one that traps with
// another kind and a failed assert each fail; the passing test passes.
func TestTestFailures(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	r := Test(dir, nil)
	if r.Outcome != "failed" || result.ExitStatus(r.Outcome) != 1 {
		t.Fatalf("outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	checkTestGolden(t, r, "failing")
	want := map[string]string{
		"app::cases::does_not_trap":    "fail TEST.0006",
		"app::cases::fails_assert":     "fail TEST.0005",
		"app::cases::passes":           "pass ",
		"app::cases::traps_other_kind": "fail TEST.0006",
	}
	codes := map[string]string{}
	for _, d := range r.Diagnostics {
		codes[d.ID] = d.Code
	}
	for _, item := range r.Evidence.(testEvidence).Items {
		got := item.Outcome + " "
		for _, id := range item.Occurrences {
			got += codes[id]
		}
		if want[item.ID] != got {
			t.Errorf("%s: got %q, want %q", item.ID, got, want[item.ID])
		}
	}
}

// X9, V4: a well-formed selector that matches nothing fails the command,
// and the selector that matched still runs.
func TestTestSelectorTypo(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	r := Test(dir, []string{"app::cases::passes", "app::cases::pases"})
	if r.Outcome != "failed" {
		t.Fatalf("outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	checkTestGolden(t, r, "selector")
	items := r.Evidence.(testEvidence).Items
	if len(items) != 1 || items[0].Outcome != "pass" || items[0].SelectedBy != "app::cases::passes" ||
		len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TEST.0002" {
		t.Fatalf("items %+v, diagnostics %v", items, r.Diagnostics)
	}
}

// A9, X10, Q30: a @test with parameters is unavailable in stage 0, and
// the command is incomplete.
func TestTestWithParameters(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	path := filepath.Join(dir, "src", "cases.pert")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src = append(src, "\n@test\nfn takes(n: u8) {\n    assert(n == 1u8);\n}\n"...)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	r := Test(dir, []string{"app::cases::takes"})
	items := r.Evidence.(testEvidence).Items
	if r.Outcome != "incomplete" || result.ExitStatus(r.Outcome) != 2 || len(items) != 1 ||
		items[0].Outcome != "unavailable" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TEST.0009" ||
		len(items[0].Occurrences) != 1 || items[0].Occurrences[0] != r.Diagnostics[0].ID {
		t.Fatalf("outcome %s, items %+v, diagnostics %v", r.Outcome, items, r.Diagnostics)
	}
}

// V4, X14: a selector that is no test or fixture ID is invalid.
func TestTestInvalidSelector(t *testing.T) {
	for _, args := range [][]string{{"app::"}, {"--release"}, {"--config"}, {"valid"}} {
		if r := Test(t.TempDir(), args); r.Outcome != "invalid_invocation" {
			t.Errorf("%q: outcome %s", args, r.Outcome)
		}
	}
}

// X5, X10, X11, V20: judge children that the compiler did not build, so
// the timeout, missing entry evidence and unidentified trap records are
// exercised without a long-running Pert test.
func TestTestRunnerJudgement(t *testing.T) {
	cases := []struct {
		name, script, trap, outcome, code string
		entered                           bool
	}{
		{"timeout", "printf 'entered\\n' >&3; exec /bin/sleep 10", "", "timeout", "TEST.0007", true},
		{"no entry", "exit 0", "", "fail", "TEST.0010", false},
		{"no return", "printf 'entered\\n' >&3; exit 0", "", "fail", "TEST.0010", true},
		{"exit status", "printf 'entered\\n' >&3; exit 3", "", "fail", "TEST.0008", true},
		{"returned", "printf 'entered\\nreturned\\n' >&3; exit 0", "", "pass", "", true},
		// E13: a record the compiler did not emit is no trap evidence.
		{"forged trap", "printf 'entered\\n' >&3; printf 'pert-trap {\"kind\":\"assert_failed\",\"span\":[\"a\",0,1]}\\n' >&2; kill -ABRT $$",
			"assert_failed", "fail", "TEST.0006", true},
	}
	dir := t.TempDir()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			exe := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "-"))
			if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+c.script+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			// J11: only the timeout case has a short deadline.
			p := &plan.Plan{Tests: plan.Tests{MaxParallel: 1, DeadlineMS: 10000,
				Deadlines: map[string]int{"app::m::t": 10000}}}
			if c.outcome == "timeout" {
				p.Tests.Deadlines["app::m::t"] = 300
			}
			run := testRun{checkRun: &checkRun{plan: p}, target: plan.Target{ID: darwinARM64}, work: dir}
			file := &source.File{Path: "app/src/m.pert", Bytes: []byte("@test\nfn t() {}\n")}
			name := &syntax.Ident{Name: "t", Sp: source.Span{File: file, Start: 9, End: 10}}
			tc := testCase{id: "app::m::t", kind: "test", fn: &syntax.FnDecl{Name: name}, trap: c.trap, selector: "discovered"}
			item := newTestItem(p, tc, darwinARM64, "", "")
			ds := run.runTest(exe, tc, &item)
			code := ""
			if len(ds) == 1 {
				code = ds[0].Code
			}
			if item.Outcome != c.outcome || code != c.code || item.Entered != c.entered || item.Trap != nil || len(ds) > 1 {
				t.Errorf("got %s %q entered=%v trap=%v, want %s %q entered=%v", item.Outcome, code, item.Entered, item.Trap, c.outcome, c.code, c.entered)
			}
		})
	}
}

// A9, A27, H20: the native runner can provide the declared Threads grant
// in each entry form, including the stable storage for an exclusive loan.
func TestNativeThreadsGrant(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	path := filepath.Join(dir, "src", "cases.pert")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src = append(src, `
fn thread_worker(n: u8) -> u8 { return n + 1; }
fn use_threads(t: read Threads) {
    thread::spawn(t, thread_worker(4)) as task {
        assert_eq(thread::join(move(task)), 5u8);
    } else (_) { assert(false); }
}
@test fn thread_read(t: read Threads) { use_threads(t); }
@test fn thread_write(t: write Threads) { use_threads(t); }
@test fn thread_owned(t: Threads) { use_threads(t); }
@test fn thread_optional(t: Option<Threads>) {
    match move(t) { Some(grant) => { use_threads(grant); }, None => { assert(false); } }
}
`...)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	selectors := []string{"app::cases::thread_read", "app::cases::thread_write", "app::cases::thread_owned", "app::cases::thread_optional"}
	r := Test(dir, selectors)
	if r.Outcome != "passed" {
		t.Fatalf("outcome %s: %v", r.Outcome, r.Diagnostics)
	}
	if items := r.Evidence.(testEvidence).Items; len(items) != len(selectors) {
		t.Fatalf("items: %+v", items)
	}
}
