package toolchain

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/source"
)

type sourceBindingState string

const (
	sourceBindingPresent sourceBindingState = ""
	sourceBindingMissing sourceBindingState = "missing"
	sourceBindingWrong   sourceBindingState = "wrong-kind"
	sourceBindingStale   sourceBindingState = "stale"

	sourceBindingRoot  = "code/src"
	sourceBindingOther = "os/other.bindings"
	sourceBindingSys   = "os/sys.bindings"
	sourceBindingPlan  = "build.plan.json"
	sourceBindingLeaf  = "vendor/leaf"
)

type sourceBindingCell struct {
	source, other, sys, plan, directory sourceBindingState
	restore                             bool
}

// D6–D8, J4, J16–J20, J38, J41, J45–J47, V4. Start at the complete
// lexical verification boundary. An exact leaf failure does not erase a
// disjoint acquisition finding or a comparison against a real pin. A failed
// directory premise proves only the required directory's failure.
func TestSourceBindingOracle(t *testing.T) {
	faults := []sourceBindingState{sourceBindingMissing, sourceBindingWrong}
	states := append([]sourceBindingState{sourceBindingPresent}, faults...)
	run := func(name string, cell sourceBindingCell) {
		t.Run(name, func(t *testing.T) { runSourceBindingCell(t, cell) })
	}
	for _, src := range states {
		label := src
		if src == sourceBindingPresent {
			label = "present"
		}
		for _, other := range states {
			binding := other
			if other == sourceBindingPresent {
				binding = "present"
			}
			run(fmt.Sprintf("matrix/source-%s_binding-%s", label, binding), sourceBindingCell{source: src, other: other})
		}
		run(fmt.Sprintf("stale/source-%s", label), sourceBindingCell{source: src, sys: sourceBindingStale})
		for _, other := range faults {
			if src != sourceBindingPresent {
				run(fmt.Sprintf("stale/source-%s_binding-%s", label, other),
					sourceBindingCell{source: src, other: other, sys: sourceBindingStale})
			}
			for _, sys := range faults {
				run(fmt.Sprintf("dual/source-%s_other-%s_sys-%s", label, other, sys),
					sourceBindingCell{source: src, other: other, sys: sys})
			}
		}
	}
	run("plan/missing", sourceBindingCell{plan: sourceBindingMissing})
	run("plan/wrong-kind", sourceBindingCell{plan: sourceBindingWrong})
	run("plan/missing_with_source-missing", sourceBindingCell{plan: sourceBindingMissing, source: sourceBindingMissing})
	run("plan/missing_with_binding-wrong-kind_and_stale",
		sourceBindingCell{plan: sourceBindingMissing, other: sourceBindingWrong, sys: sourceBindingStale})
	run("plan/wrong-kind_with_source-wrong-kind_and_binding-missing",
		sourceBindingCell{plan: sourceBindingWrong, source: sourceBindingWrong, other: sourceBindingMissing})
	run("package-directory/missing", sourceBindingCell{directory: sourceBindingMissing})
	run("package-directory/wrong-kind", sourceBindingCell{directory: sourceBindingWrong})
	run("restored", sourceBindingCell{restore: true})
}

func runSourceBindingCell(t *testing.T, cell sourceBindingCell) {
	t.Helper()
	// The V246s-1 fixture supplies the complete app -> lib -> leaf route.
	f, leafDir := newIndependentBindingFixture(t)
	original, lock := f.lock(t)
	lockFile := filepath.Join(f.dir, "build.lock.json")
	write(t, lockFile, string(original))
	if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
		t.Fatalf("complete lexical lock gate: %v", ds)
	}
	leaf := f.deps["leaf"]
	if leaf.Path != sourceBindingLeaf || leaf.Plan.Package != "leaf" || leaf.Plan.SourceRoot != sourceBindingRoot ||
		!slices.Equal(leaf.Plan.Bindings, []string{sourceBindingSys, sourceBindingOther}) {
		t.Fatalf("unexpected V246s-1 leaf: %+v", leaf)
	}
	graphLock, ds := plan.ParseLockForOperation(&source.File{Path: "app/build.lock.json", Bytes: original})
	if len(ds) != 0 || graphLock == nil {
		t.Fatalf("operational lock gate: %v", ds)
	}
	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	packages, gaps := g.PinPackages()
	if g.Outcome != "" || len(g.Diagnostics) != 0 || len(g.Unresolved) != 0 || len(g.Conflicts) != 0 ||
		len(packages) != 3 || len(gaps) != 0 {
		t.Fatalf("baseline graph: outcome=%q findings=%v packages=%v gaps=%v", g.Outcome, g.Diagnostics, packages, gaps)
	}
	leafInfo, err := os.Stat(leafDir)
	if err != nil || g.Identity("leaf") == nil || !os.SameFile(leafInfo, g.Identity("leaf")) {
		t.Fatalf("baseline graph did not establish the fixture leaf: %v", err)
	}
	checkSourceBindingGraphLock(t, graphLock, g)

	// Independently compute the J20 digests from actual, original member bytes.
	files := make(map[string]string)
	for _, path := range []string{sourceBindingPlan, sourceBindingRoot + "/nested/a.pert", sourceBindingOther, sourceBindingSys} {
		files["leaf/"+path] = sourceBindingHash(readSourceBindingBytes(t, filepath.Join(leafDir, path)))
	}
	for _, path := range []string{"leaf/" + sourceBindingSys, "leaf/" + sourceBindingOther} {
		if got := lock.Bindings[path]; got != files[path] {
			t.Fatalf("binding pin %s = %s, want %s", path, got, files[path])
		}
	}
	treePin := sourceBindingTreeHash(files)
	if got := lock.Dependencies["leaf"].Digest; got != treePin {
		t.Fatalf("leaf tree pin = %s, want %s", got, treePin)
	}

	if cell.restore {
		saved := t.TempDir()
		paths := []string{sourceBindingRoot, sourceBindingOther}
		for _, path := range paths {
			original := filepath.Join(leafDir, path)
			backup := filepath.Join(saved, filepath.Base(path))
			if err := os.Rename(original, backup); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(original); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("moved entry %s: %v", path, err)
			}
		}
		for _, path := range paths {
			if err := os.Rename(filepath.Join(saved, filepath.Base(path)), filepath.Join(leafDir, path)); err != nil {
				t.Fatal(err)
			}
		}
	}

	var want []diag.Occurrence
	owner := fmt.Sprintf(`the dependency "leaf" at %q`, sourceBindingLeaf)
	if cell.directory != sourceBindingPresent {
		setSourceBindingFault(t, f.dir, sourceBindingLeaf, cell.directory, true)
		cause := sourceBindingError(cell.directory)
		if cell.directory == sourceBindingMissing {
			cause = "open .: " + cause
		}
		want = append(want, sourceBindingFailure(sourceBindingCode(cell.directory),
			owner+" cannot be digested: "+cause+" (J38, J45)"))
	}
	for _, input := range []struct {
		path  string
		state sourceBindingState
	}{
		{sourceBindingRoot, cell.source},
		{sourceBindingOther, cell.other},
		{sourceBindingSys, cell.sys},
		{sourceBindingPlan, cell.plan},
	} {
		switch input.state {
		case sourceBindingMissing, sourceBindingWrong:
			setSourceBindingFault(t, leafDir, input.path, input.state, input.path == sourceBindingRoot)
			want = append(want, sourceBindingAcquisition(owner, input.path, input.state))
		case sourceBindingStale:
			path := filepath.Join(leafDir, input.path)
			write(t, path, pinBinding("source_binding_changed_call"))
			logical := "leaf/" + input.path
			actual := sourceBindingHash(readSourceBindingBytes(t, path))
			if actual == files[logical] {
				t.Fatalf("stale binding %s still matches its pin", logical)
			}
			want = append(want, sourceBindingMismatch(fmt.Sprintf("the binding file %q", logical), actual, files[logical]))
			files[logical] = actual
		}
	}
	// J19/J20: only the control with all tree members can compare the tree.
	if cell.sys == sourceBindingStale && cell.source == sourceBindingPresent &&
		cell.other == sourceBindingPresent && cell.plan == sourceBindingPresent {
		want = append(want, sourceBindingMismatch(owner, sourceBindingTreeHash(files), treePin))
	}

	if cell.source != sourceBindingPresent && cell.plan == sourceBindingPresent {
		fresh := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
		freshAgain := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
		if !reflect.DeepEqual(fresh.Diagnostics, freshAgain.Diagnostics) || fresh.Outcome != freshAgain.Outcome {
			t.Errorf("fresh graph findings changed on repeat: %#v, %#v", fresh.Diagnostics, freshAgain.Diagnostics)
		}
		graphFinding := sourceBindingFailure(sourceBindingCode(cell.source),
			`Cannot resolve source root "code/src" for dependency "leaf" (J45).`)
		compareSourceBindingFindings(t, "fresh graph", fresh.Diagnostics, []diag.Occurrence{graphFinding})
		t.Logf("fresh graph findings: %#v", fresh.Diagnostics)
		packages, gaps := fresh.PinPackages()
		if fresh.Outcome != "missing_prerequisite" || packages != nil || len(gaps) != 0 ||
			fresh.Identity("leaf") == nil || !os.SameFile(leafInfo, fresh.Identity("leaf")) ||
			fresh.Declaration("leaf") == nil {
			t.Errorf("fresh J45 gate: outcome=%q packages=%v gaps=%v", fresh.Outcome, packages, gaps)
		}
		checkSourceBindingGraphLock(t, graphLock, fresh)
		// T247r exercises the fresh diagnostic path. Only the independently
		// acquired, complete lexical fixture below enters full verification.
	}

	inputs, findings := f.verify(lock)
	for range 2 {
		againInputs, againFindings := f.verify(lock)
		if !reflect.DeepEqual(findings, againFindings) || !reflect.DeepEqual(inputs, againInputs) {
			t.Errorf("raw verification changed on repeat: findings=%#v then %#v, inputs=%+v then %+v",
				findings, againFindings, inputs, againInputs)
		}
	}
	t.Logf("full findings: %#v", findings)
	if cell.directory != sourceBindingPresent {
		// The legacy lazy open attaches the proved directory failure to its
		// first requested read. Its suffix is not another established input.
		findings = slices.Clone(findings)
		legacy := sourceBindingAcquisition(owner, sourceBindingPlan, cell.directory)
		for i, finding := range findings {
			if reflect.DeepEqual(finding, legacy) {
				findings[i] = want[0]
			}
		}
	}
	compareSourceBindingFindings(t, "full", findings, want)
	if len(want) != 0 {
		if !reflect.DeepEqual(inputs, TargetInputs{}) {
			t.Errorf("pin failure returned target inputs: %+v", inputs)
		}
	} else {
		symbols := []string{"app_call", "lib_call", "leaf_call", "other_call", "platform_call"}
		if inputs.Descriptor.ID != pinTarget || inputs.BindingError != nil || len(inputs.Signatures) != len(symbols) {
			t.Errorf("clean verification did not decode complete target inputs: %+v", inputs)
		}
		for _, symbol := range symbols {
			if inputs.Signatures[symbol].Symbol != symbol {
				t.Errorf("clean verification lacks signature %q: %+v", symbol, inputs)
			}
		}
	}
	if data := readSourceBindingBytes(t, lockFile); !bytes.Equal(data, original) {
		t.Error("verification changed the original lock")
	}
}

func checkSourceBindingGraphLock(t *testing.T, lock *plan.Lock, g plan.GraphEvidence) {
	t.Helper()
	if ds := plan.CheckLockInventory(lock, g); len(ds) != 0 {
		t.Errorf("graph lock inventory: %v", ds)
	}
	if outcome, ds := plan.CheckDependencyLockPaths(lock, g); outcome != "" || len(ds) != 0 {
		t.Errorf("graph lock row paths: outcome=%q findings=%v", outcome, ds)
	}
}

func setSourceBindingFault(t *testing.T, dir, path string, state sourceBindingState, directory bool) {
	t.Helper()
	entry := filepath.Join(dir, path)
	parent, err := os.Lstat(filepath.Dir(entry))
	if err != nil || !parent.IsDir() {
		t.Fatalf("fault needs an established parent for %s: %v", path, err)
	}
	before, err := os.Lstat(entry)
	if err != nil || before.IsDir() != directory || !directory && !before.Mode().IsRegular() {
		t.Fatalf("expected original entry %s: %v", path, err)
	}
	if err := os.RemoveAll(entry); err != nil {
		t.Fatal(err)
	}
	if state == sourceBindingWrong {
		if directory {
			write(t, entry, "regular file where a directory is required")
		} else if err := os.Mkdir(entry, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func readSourceBindingBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func sourceBindingHash(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func sourceBindingTreeHash(files map[string]string) string {
	lines := make([]string, 0, len(files))
	for logical, digest := range files {
		lines = append(lines, fmt.Sprintf("file %s %s\n", digest, logical))
	}
	sort.Strings(lines)
	return sourceBindingHash([]byte(strings.Join(lines, "")))
}

func sourceBindingCode(state sourceBindingState) string {
	if state == sourceBindingWrong {
		return "PLAN.0008"
	}
	return "PLAN.0020"
}

func sourceBindingError(state sourceBindingState) string {
	if state == sourceBindingWrong {
		return "breaks the constraints on a path"
	}
	return "file does not exist"
}

func sourceBindingAcquisition(owner, path string, state sourceBindingState) diag.Occurrence {
	logical := "leaf/" + path
	cause := fmt.Sprintf("open %s: %s", path, sourceBindingError(state))
	var message string
	switch path {
	case sourceBindingRoot:
		if state == sourceBindingWrong {
			cause = sourceBindingError(state)
		}
		message = fmt.Sprintf("source tree %q: %s", logical, cause)
	case sourceBindingPlan:
		message = logical + ": " + cause
	default:
		message = fmt.Sprintf("binding %q: %s", logical, cause)
	}
	return sourceBindingFailure(sourceBindingCode(state), owner+" cannot be digested: "+message+" (J38, J45)")
}

func sourceBindingMismatch(what, actual, pinned string) diag.Occurrence {
	return sourceBindingFailure("PLAN.0021", what+" has digest "+actual+", the lock pins "+pinned+" (J17)")
}

func sourceBindingFailure(code, message string) diag.Occurrence {
	return diag.Occurrence{
		Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: "missing_prerequisite"}, Msg: message,
	}
}

func compareSourceBindingFindings(t *testing.T, phase string, got, want []diag.Occurrence) {
	t.Helper()
	remaining := slices.Clone(got)
	var missing []diag.Occurrence
	for _, expected := range want {
		i := slices.IndexFunc(remaining, func(actual diag.Occurrence) bool {
			return reflect.DeepEqual(actual, expected)
		})
		if i < 0 {
			missing = append(missing, expected)
			continue
		}
		remaining = slices.Delete(remaining, i, i+1)
	}
	if len(missing) != 0 || len(remaining) != 0 {
		t.Errorf("%s occurrence delta: missing=%#v extra=%#v", phase, missing, remaining)
	}
}
