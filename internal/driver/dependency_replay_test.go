package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
)

const (
	replayDepPlan   = `{"schema":"1.0","package":"dep","targets":[{"id":"aarch64-apple-darwin","min_os":"13.0"}],"toolchain":"milestone"}` + "\n"
	replayAppPlan   = `{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin","min_os":"13.0"}],"toolchain":"milestone","dependencies":{"dep":{"path":"../dep"}}}` + "\n"
	replayAppSource = `import dep::lib;

@test
fn reads(a: read Allocator) {
    assert(lib::value(a) > 0u8);
}

@test
fn unselected() {
    assert(true);
}
`
	replayClean = `@noalloc
pub fn value(a: read Allocator) -> u8 {
    return 41u8;
}
`
	replayChanged = "// Source edit.\n" + `@noalloc
pub fn value(a: read Allocator) -> u8 {
    return 42u8;
}
`
	replayBroken = `@noalloc
pub fn value(a: read Allocator) -> u8 {
    match alloc_bytes(a, 1usize, 0u8) {
        Ok(b) => { drop(move(b)); },
        Err(_) => {}
    }
    return 42u8;
}
`
	replayAllocation = "alloc_bytes(a, 1usize, 0u8)"
	replayDepFile    = "dep/src/lib.pert"
	replayDepValue   = "dep::lib::value"
	replaySelected   = "app::entry::reads"
	replayOtherTest  = "app::entry::unselected"
	replayColdState  = "PERT_T303_COLD_STATE"
)

type dependencyReplaySnapshot map[string]json.RawMessage

// P10, X25: replay against a cold checkout of each exact locked state.
func TestDependencyCheckoutReplay(t *testing.T) {
	states := []struct {
		name, source string
	}{
		{"clean", replayClean},
		{"changed", replayChanged},
		{"broken", replayBroken},
		{"restored", replayClean},
	}
	if name := os.Getenv(replayColdState); name != "" {
		i := slices.IndexFunc(states, func(state struct{ name, source string }) bool { return state.name == name })
		if i < 0 {
			t.Fatalf("unknown cold replay state %q", name)
		}
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		snapshot := captureDependencyReplay(t, dir, states[i].source)
		writeFile(t, filepath.Join(dir, "..", "snapshot.json"), string(replayJSON(t, snapshot)))
		return
	}

	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	evolving := t.TempDir()
	app := writeDependencyReplayInputs(t, evolving, replayClean)
	var cleanLock []byte
	var cleanSnapshot dependencyReplaySnapshot
	pins := map[string]string{}
	for _, state := range states {
		// Advance the input tree even when -run filters out a state.
		writeFile(t, filepath.Join(evolving, replayDepFile), state.source)
		p := Plan(app, []string{"--write-lock"})
		if p.Outcome != "resolved" || result.ExitStatus(p.Outcome) != 0 || !p.End.Complete || len(p.Diagnostics) != 0 {
			t.Fatalf("%s plan --write-lock: %s %+v %+v", state.name, p.Outcome, p.End, p.Diagnostics)
		}
		lock := readReplayFile(t, filepath.Join(app, "build.lock.json"))
		pin := checkDependencyReplayPin(t, evolving, state.source, lock)
		switch state.name {
		case "clean":
			cleanLock = lock
		case "restored":
			if pin != pins["clean"] || !bytes.Equal(lock, cleanLock) {
				t.Fatal("restored pin or lock bytes differ from clean")
			}
		default:
			for previous, digest := range pins {
				if pin == digest {
					t.Fatalf("%s pin did not change from %s: %s", state.name, previous, pin)
				}
			}
		}
		pins[state.name] = pin
		if !t.Run(state.name, func(t *testing.T) {
			t.Logf("dependency source %x, tree %s, lock %x", sha256.Sum256([]byte(state.source)), pin, sha256.Sum256(lock))

			cold := t.TempDir()
			coldApp := writeDependencyReplayInputs(t, cold, state.source)
			coldLockPath := filepath.Join(coldApp, "build.lock.json")
			writeFile(t, coldLockPath, string(lock))
			coldLock := readReplayFile(t, coldLockPath)
			if !bytes.Equal(coldLock, lock) || checkDependencyReplayPin(t, cold, state.source, coldLock) != pin {
				t.Fatal("cold checkout has different locked inputs")
			}

			got := captureDependencyReplay(t, app, state.source)
			cmd := exec.Command(executable, "-test.run=^TestDependencyCheckoutReplay$", "-test.count=1")
			cmd.Dir = coldApp
			cmd.Env = append(os.Environ(), replayColdState+"="+state.name)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("cold checkout: %v\n%s", err, output)
			}
			var want dependencyReplaySnapshot
			if err := json.Unmarshal(readReplayFile(t, filepath.Join(cold, "snapshot.json")), &want); err != nil {
				t.Fatal(err)
			}
			if field := dependencyReplayDifference(got, want); field != "" {
				t.Fatalf("%s differs\nevolving: %s\ncold:     %s", field, got[field], want[field])
			}
			switch state.name {
			case "clean":
				cleanSnapshot = got
			case "restored":
				if field := dependencyReplayDifference(got, cleanSnapshot); field != "" {
					t.Fatalf("%s differs between clean and restored", field)
				}
			}
		}) {
			return
		}
		if state.name == "clean" && cleanSnapshot == nil {
			cleanSnapshot = captureDependencyReplay(t, app, replayClean)
		}
	}
}

func writeDependencyReplayInputs(t *testing.T, root, depSource string) string {
	t.Helper()
	for path, contents := range map[string]string{
		"app/build.plan.json": replayAppPlan,
		"app/src/entry.pert":  replayAppSource,
		"dep/build.plan.json": replayDepPlan,
		replayDepFile:         depSource,
	} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, file, contents)
	}
	return filepath.Join(root, "app")
}

func readReplayFile(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// J19, J20: derive the complete dependency tree record from the declared
// fixture bytes without using the lock writer's hash helpers.
func checkDependencyReplayPin(t *testing.T, root, depSource string, lockBytes []byte) string {
	t.Helper()
	for path, want := range map[string]string{
		"app/build.plan.json": replayAppPlan,
		"app/src/entry.pert":  replayAppSource,
		"dep/build.plan.json": replayDepPlan,
		replayDepFile:         depSource,
	} {
		if got := readReplayFile(t, filepath.Join(root, path)); string(got) != want {
			t.Fatalf("%s has unexpected source or plan bytes", path)
		}
	}
	lines := []string{
		fmt.Sprintf("file sha256:%x dep/build.plan.json\n", sha256.Sum256([]byte(replayDepPlan))),
		fmt.Sprintf("file sha256:%x %s\n", sha256.Sum256([]byte(depSource)), replayDepFile),
	}
	slices.Sort(lines)
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(strings.Join(lines, ""))))
	lock, ds := plan.ParseLock(&source.File{Path: "app/build.lock.json", Bytes: lockBytes})
	want := plan.LockDependency{Path: "../dep", Digest: digest}
	if len(ds) != 0 || len(lock.Dependencies) != 1 || lock.Dependencies["dep"] != want {
		t.Fatalf("lock: %s, diagnostics %+v, want sole dependency %+v", lockBytes, ds, want)
	}
	return digest
}

func captureDependencyReplay(t *testing.T, dir, depSource string) dependencyReplaySnapshot {
	t.Helper()
	broken := depSource == replayBroken
	snapshot := dependencyReplaySnapshot{}
	checked := Check(dir)
	checkOutcome, checkStage, checkExit := "satisfied", "ok", 0
	if broken {
		checkOutcome, checkStage, checkExit = "violated", "failed", 1
	}
	if checked.Outcome != checkOutcome || result.ExitStatus(checked.Outcome) != checkExit ||
		!checked.End.Complete || checked.End.Omitted != 0 {
		t.Fatalf("check: %s %+v %+v, want complete %s", checked.Outcome, checked.End, checked.Diagnostics, checkOutcome)
	}
	if stage := dependencyReplayStages(t, checked).Check; stage.Outcome != checkStage {
		t.Fatalf("check stage: %+v, want %s", stage, checkStage)
	}

	var declaration, allocation diag.Span
	status := "verified"
	if broken {
		start := strings.Index(replayBroken, replayAllocation)
		declaration = diag.Span{Path: replayDepFile, End: len(strings.TrimSuffix(replayBroken, "\n"))}
		allocation = diag.Span{Path: replayDepFile, Start: start, End: start + len(replayAllocation)}
		status = "may_allocate"
		if ds := checked.Diagnostics; checked.End.Errors != 1 || checked.End.Reports != 0 ||
			len(ds) != 1 || ds[0].Code != "COST.0001" ||
			ds[0].Sev != diag.Error || ds[0].Target != darwinARM64 || ds[0].Span != declaration ||
			!slices.Equal(ds[0].Related, []diag.Related{{Role: "allocation", Span: allocation}}) {
			t.Fatalf("COST.0001: %+v, want declaration %+v and allocation %+v", ds, declaration, allocation)
		}
	} else {
		// S27, D13: the unused grant is the parameter of dep::lib::value.
		start := strings.Index(depSource, "a: read Allocator")
		span := diag.Span{Path: replayDepFile, Start: start, End: start + 1}
		prefix := depSource[:start]
		at := fmt.Sprintf("%s:%d:%d", replayDepFile, strings.Count(prefix, "\n")+1, start-strings.LastIndexByte(prefix, '\n'))
		if ds := checked.Diagnostics; checked.End.Errors != 0 || checked.End.Reports != 1 ||
			len(ds) != 1 || ds[0].Code != "NAME.0009" || ds[0].Sev != diag.Report ||
			ds[0].Target != darwinARM64 || ds[0].Span != span || ds[0].At != at || len(ds[0].Related) != 0 {
			t.Fatalf("NAME.0009: %+v, want one report at %s (%+v)", ds, at, span)
		}
	}
	snapshot["check"] = replayResult(t, checked)

	run := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool),
	}
	if outcome, ds := run.run(); outcome != checkOutcome || !run.checked[darwinARM64] {
		t.Fatalf("fact stage: %s %+v", outcome, ds)
	}
	set := check.Facts(run.programFor(darwinARM64), darwinARM64)
	if len(set.Modules) != 2 || !slices.Contains(set.Contracts, facts.Contract{Owner: replayDepValue, Declared: true, Status: status}) {
		t.Fatalf("fact modules or contract unavailable: %+v / %+v", set.Modules, set.Contracts)
	}
	// Encode struct-keyed map entries as JSON object keys without dropping
	// any completeness values or sorting any row sequences.
	var incomplete map[string]map[string]bool
	if set.Incomplete != nil {
		incomplete = make(map[string]map[string]bool)
	}
	for key, value := range set.Incomplete {
		if incomplete[key.Edge] == nil {
			incomplete[key.Edge] = make(map[string]bool)
		}
		incomplete[key.Edge][key.Owner] = value
	}
	snapshot["facts"] = replayJSON(t, struct {
		*facts.Set
		Incomplete map[string]map[string]bool
	}{set, incomplete})

	for _, args := range [][]string{
		{"facts", "app::entry"},
		{"facts", "dep::lib"},
		{"facts", replayDepValue},
		{"definition", replayDepValue},
		{"noalloc-witness", replayDepValue},
		{"test-ids"},
	} {
		q := Query(dir, args)
		rows := q.Evidence.(queryEvidence).Rows
		if q.Outcome != "answered" || result.ExitStatus(q.Outcome) != 0 || !q.End.Complete || len(rows) == 0 {
			t.Fatalf("query %v: %s %+v %+v %+v", args, q.Outcome, q.End, rows, q.Diagnostics)
		}
		switch args[0] {
		case "test-ids":
			if len(rows) != 2 || rows[0].ID != replaySelected || rows[1].ID != replayOtherTest {
				t.Fatalf("discovered test IDs: %+v", rows)
			}
		case "noalloc-witness":
			witness := []map[string]any{}
			if broken {
				witness = append(witness, map[string]any{"owner": replayDepValue, "span": allocation, "kind": "allocation"})
			}
			if len(rows) != 1 || rows[0].ID != replayDepValue || rows[0].Data["declared"] != true ||
				rows[0].Data["status"] != status || !reflect.DeepEqual(rows[0].Data["witness"], witness) ||
				broken && rows[0].Span != declaration {
				t.Fatalf("allocation witness: %+v, want owner %s, status %s, steps %v", rows, replayDepValue, status, witness)
			}
		default:
			if rows[0].ID != args[1] {
				t.Fatalf("query %v: first row has ID %v", args, rows[0].ID)
			}
		}
		snapshot["query "+strings.Join(args, " ")] = replayResult(t, q)
	}

	tested := Test(dir, []string{replaySelected})
	assertDependencyReplayTest(t, tested, broken)
	snapshot["test"] = replayResult(t, tested)
	t.Logf("check %s, dependency %s, test %s", checkOutcome, status, tested.Outcome)
	if broken {
		mutant := maps.Clone(snapshot)
		withoutCost := *checked
		withoutCost.Diagnostics = []diag.Occurrence{}
		mutant["check"] = replayResult(t, &withoutCost)
		if field := dependencyReplayDifference(mutant, snapshot); field != "check" {
			t.Fatalf("comparator failed to reject a dropped COST.0001: %q", field)
		}
		t.Log("comparator rejected dropping the sole COST.0001 occurrence")
	}
	return snapshot
}

func assertDependencyReplayTest(t *testing.T, r *result.Result, broken bool) {
	t.Helper()
	stages := dependencyReplayStages(t, r)
	items := r.Evidence.(testEvidence).Items
	outcome, exit, item, reason, entered := "passed", 0, "pass", "", true
	stage, stageReason := "ok", ""
	switch {
	case broken:
		outcome, exit, item, reason, entered = "violated", 1, "unavailable", "stage_not_reached", false
		stage, stageReason = "unavailable", reason
	case runtime.GOOS != "darwin" || runtime.GOARCH != "arm64":
		outcome, exit, item, entered = "incomplete", 2, "unavailable", false
		stage, stageReason = "unavailable", "no_runner"
		reason = "no runner for " + darwinARM64 + " on this host"
	}
	if r.Outcome != outcome || result.ExitStatus(r.Outcome) != exit || !r.End.Complete ||
		len(items) != 1 || items[0].ID != replaySelected || items[0].SelectedBy != replaySelected ||
		items[0].Target != darwinARM64 || items[0].Outcome != item || items[0].Entered != entered || items[0].Reason != reason {
		t.Fatalf("test: %s %+v, items %+v, diagnostics %+v", r.Outcome, r.End, items, r.Diagnostics)
	}
	for _, actual := range []result.Stage{stages.Emit, stages.Link, stages.Exec} {
		if actual.Outcome != stage || actual.Reason != stageReason {
			t.Fatalf("test stages: %+v, want %s / %s", stages, stage, stageReason)
		}
	}
}

func dependencyReplayStages(t *testing.T, r *result.Result) result.Stages {
	t.Helper()
	if len(r.Targets) != 1 {
		t.Fatalf("expected one target: %+v", r.Targets)
	}
	target, ok := r.Targets[0].(result.Target)
	if !ok || target.Target != darwinARM64 {
		t.Fatalf("expected %s target: %+v", darwinARM64, r.Targets)
	}
	return target.Stages
}

func replayResult(t *testing.T, r *result.Result) json.RawMessage {
	t.Helper()
	normalized := *r
	normalized.ElapsedMS = nil
	return replayJSON(t, &normalized)
}

func replayJSON(t *testing.T, value any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func dependencyReplayDifference(got, want dependencyReplaySnapshot) string {
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if !bytes.Equal(got[name], want[name]) {
			return name
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if _, ok := want[name]; !ok {
			return name
		}
	}
	return ""
}
