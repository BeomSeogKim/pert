package toolchain

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/inputfs"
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
	bindingPin := files["leaf/"+sourceBindingSys]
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

	if cell.directory != sourceBindingPresent {
		setSourceBindingFault(t, f.dir, sourceBindingLeaf, cell.directory, true)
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
		case sourceBindingStale:
			path := filepath.Join(leafDir, input.path)
			write(t, path, pinBinding("source_binding_changed_call"))
			logical := "leaf/" + input.path
			actual := sourceBindingHash(readSourceBindingBytes(t, path))
			if actual == files[logical] {
				t.Fatalf("stale binding %s still matches its pin", logical)
			}
			files[logical] = actual
		}
	}
	if cell.source != sourceBindingPresent && cell.plan == sourceBindingPresent {
		rootDir, err := filepath.EvalSymlinks(f.dir)
		if err != nil {
			t.Fatal(err)
		}
		// J45: the lib edge reads from the parent of app. Its logical
		// reader route and request precede the later pin route selection.
		want := []sourceBindingGraphFailure{{
			edge: plan.GraphEdge{From: "lib", Name: "leaf", Path: "../app/vendor/leaf"},
			base: filepath.Dir(rootDir), route: "app/vendor/leaf", request: "app/vendor/leaf/code/src",
			state: cell.source,
		}}
		observe := func() (graphFindings, pinFindings []diag.Occurrence) {
			fresh := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
			if err := checkSourceBindingGraphFailures(fresh, want); err != nil {
				t.Fatal(err)
			}
			graphFindings = slices.Clone(fresh.Diagnostics)
			packages, gaps := fresh.PinPackages()
			if fresh.Outcome != "missing_prerequisite" || packages != nil || len(gaps) != 0 ||
				fresh.Identity("leaf") == nil || !os.SameFile(leafInfo, fresh.Identity("leaf")) ||
				fresh.Declaration("leaf") == nil {
				t.Fatalf("fresh J45 gate: outcome=%q packages=%v gaps=%v", fresh.Outcome, packages, gaps)
			}
			checkSourceBindingGraphLock(t, graphLock, fresh)
			outcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(graphLock, fresh)
			if outcome != "" || len(rows) != 0 || len(gaps) != 0 || len(inputs) != 2 {
				t.Fatalf("fresh row gate: outcome=%q findings=%v inputs=%v gaps=%v", outcome, rows, inputs, gaps)
			}
			leaf, lib := inputs[0], inputs[1]
			if lib.Plan.Package != "lib" || leaf.Plan.Package != "leaf" ||
				leaf.Path != comparisonFreshRoute || leaf.SourceRootAvailable || !leaf.TreeRowVerified ||
				leaf.PlanDigest != files["leaf/"+sourceBindingPlan] ||
				leaf.Identity == nil || !os.SameFile(leafInfo, leaf.Identity) {
				t.Fatalf("unexpected fresh pin inputs: lib=%+v leaf=%+v", lib, leaf)
			}
			pins, gaps := verifyDependencyPinInputs(graphLock, fresh.RootDir, inputs)
			if len(gaps) != 0 {
				t.Fatalf("later pin gaps: %v", gaps)
			}
			pinFindings = observeSourceBindingPins(t, "later", comparisonFreshRoute, cell, pins, files, treePin, bindingPin)
			return graphFindings, pinFindings
		}
		firstGraph, firstPins := observe()
		againGraph, againPins := observe()
		if !reflect.DeepEqual(firstGraph, againGraph) {
			t.Errorf("fresh graph findings changed on repeat: %#v, %#v", firstGraph, againGraph)
		}
		if !reflect.DeepEqual(firstPins, againPins) {
			t.Errorf("later pin findings changed on repeat: %#v, %#v", firstPins, againPins)
		}
		t.Logf("fresh graph findings: %#v", firstGraph)
		t.Logf("later pin findings: %#v", firstPins)
	}

	observe := func() (TargetInputs, []diag.Occurrence) {
		inputs, result := verifyTargetWithDependencies(f.root, lock, f.tc, f.dir, f.deps)
		findings := observeSourceBindingPins(t, "full", sourceBindingLeaf, cell, result, files, treePin, bindingPin)
		checkSourceBindingTarget(t, inputs, len(findings) != 0)
		// The descriptor is a value and the fixture has no binding error.
		inputs.Signatures = maps.Clone(inputs.Signatures)
		for key, signature := range inputs.Signatures {
			signature.Params = slices.Clone(signature.Params)
			inputs.Signatures[key] = signature
		}
		return inputs, findings
	}
	inputs, findings := observe()
	for range 2 {
		againInputs, againFindings := observe()
		if !reflect.DeepEqual(findings, againFindings) || !reflect.DeepEqual(inputs, againInputs) {
			t.Errorf("raw verification changed on repeat: findings=%#v then %#v, inputs=%+v then %+v",
				findings, againFindings, inputs, againInputs)
		}
	}
	t.Logf("full findings: %#v", findings)
	if cell.directory != sourceBindingPresent {
		// J45: the writer's first read through the failed directory
		// establishes its request without establishing the suffix's state.
		candidate, err := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps)
		want := acquisitionCause{op: "open", path: sourceBindingPlan, kind: sourceBindingCause(cell.directory)}
		if candidate != nil || !matchesSourceBindingCause(err, want) {
			t.Errorf("writer candidate=%q first error=%v, want nil candidate and %+v", candidate, err, want)
		}
	}
	if data := readSourceBindingBytes(t, lockFile); !bytes.Equal(data, original) {
		t.Error("verification changed the original lock")
	}
}

func checkSourceBindingTarget(t *testing.T, inputs TargetInputs, failed bool) {
	t.Helper()
	if failed {
		if !reflect.DeepEqual(inputs, TargetInputs{}) {
			t.Fatalf("pin failure returned target inputs: %+v", inputs)
		}
		return
	}
	symbols := []string{"app_call", "lib_call", "leaf_call", "other_call", "platform_call"}
	if inputs.Descriptor.ID != pinTarget || inputs.BindingError != nil || len(inputs.Signatures) != len(symbols) {
		t.Fatalf("clean verification did not decode complete target inputs: %+v", inputs)
	}
	for _, symbol := range symbols {
		if inputs.Signatures[symbol].Symbol != symbol {
			t.Errorf("clean verification lacks signature %q: %+v", symbol, inputs)
		}
	}
}

type sourceBindingGraphFailure struct {
	edge                 plan.GraphEdge
	base, route, request string
	state                sourceBindingState
}

// D2, J45: associate the reader's actual source-root failure with the
// diagnostic at its index. The normalized request proves no component.
func checkSourceBindingGraphFailures(graph plan.GraphEvidence, want []sourceBindingGraphFailure) error {
	if len(graph.Diagnostics) != len(want) {
		return fmt.Errorf("fresh graph findings = %v, want %d", graph.Diagnostics, len(want))
	}
	for i, expected := range want {
		finding := graph.Diagnostics[i]
		finding.Msg = ""
		if !reflect.DeepEqual(finding, sourceBindingFailure(sourceBindingCode(expected.state), "")) {
			return fmt.Errorf("fresh graph occurrence %d = %#v", i, finding)
		}
		edge, base, route, request, err := graph.SourceRootFailure(i)
		if edge != expected.edge || base != expected.base || route != expected.route || request != expected.request {
			return fmt.Errorf("fresh graph acquisition %d = %v %q %q %q (%v), want %+v",
				i, edge, base, route, request, err, expected)
		}
		wantCause := acquisitionCause{op: "open", path: expected.request, kind: sourceBindingCause(expected.state)}
		if _, ok := err.(*fs.PathError); !ok || !matchesSourceBindingCause(err, wantCause) {
			return fmt.Errorf("fresh graph acquisition %d cause = %v, want %+v", i, err, wantCause)
		}
	}
	return nil
}

// D6, J17, J19–J20, J38, J45: compare fixture predictions with the
// indexed acquisitions and pin comparisons from this verification.
func observeSourceBindingPins(t *testing.T, phase, route string, cell sourceBindingCell, got dependencyPinResult, files map[string]string, treePin, bindingPin string) []diag.Occurrence {
	t.Helper()
	var codes []string
	var acquisitions []acquisitionFact
	var comparisons []comparisonFact
	addAcquisition := func(role dependencyInputRole, request, entry, path string, state sourceBindingState) {
		if state == sourceBindingPresent || state == sourceBindingStale {
			return
		}
		cause := acquisitionCause{path: path, kind: sourceBindingCause(state)}
		if path != "" {
			cause.op = "open"
		}
		acquisitions = append(acquisitions, acquisitionFact{
			occurrence: len(codes), owner: "leaf", route: route, role: role,
			request: request, entry: entry, cause: cause,
		})
		codes = append(codes, sourceBindingCode(state))
	}
	addComparison := func(binding, computed, pinned string) {
		comparisons = append(comparisons, comparisonFact{len(codes), "leaf", route, binding, computed, pinned})
		codes = append(codes, "PLAN.0021")
	}
	if cell.directory != sourceBindingPresent {
		entry, path := "", "."
		if cell.directory == sourceBindingWrong {
			entry, path = route, ""
		}
		addAcquisition(dependencyDirectory, route, entry, path, cell.directory)
	} else {
		if phase == "full" {
			addAcquisition(dependencyPlan, "leaf/"+sourceBindingPlan, "", sourceBindingPlan, cell.plan)
		}
		addAcquisition(dependencyBinding, "leaf/"+sourceBindingSys, "", sourceBindingSys, cell.sys)
		addAcquisition(dependencyBinding, "leaf/"+sourceBindingOther, "", sourceBindingOther, cell.other)
		if phase == "full" {
			entry, path := "", sourceBindingRoot
			if cell.source == sourceBindingWrong {
				entry, path = "leaf/"+sourceBindingRoot, ""
			}
			addAcquisition(dependencySource, "leaf/"+sourceBindingRoot, entry, path, cell.source)
			// J19: a tree comparison requires all members.
			if cell.sys == sourceBindingStale && len(codes) == 0 {
				addComparison("", sourceBindingTreeHash(files), treePin)
			}
		}
		if cell.sys == sourceBindingStale {
			binding := "leaf/" + sourceBindingSys
			addComparison(binding, files[binding], bindingPin)
		}
	}
	if err := checkSourceBindingPins(got, strings.Join(codes, " "), acquisitions, comparisons); err != nil {
		t.Fatalf("%s pins: %v", phase, err)
	}
	// The full-field check established value spans and nil nested fields.
	// Own the ordered raw occurrences, including wording, before another call.
	return slices.Clone(got.occurrences)
}

func checkSourceBindingPins(got dependencyPinResult, codes string, acquisitions []acquisitionFact, comparisons []comparisonFact) error {
	for i, record := range got.acquisitions {
		if i >= len(acquisitions) || !matchesSourceBindingCause(record.err, acquisitions[i].cause) {
			return fmt.Errorf("acquisition %d unexpected cause: %v", i, record.err)
		}
	}
	// The two expected record lists assign every finding exactly one
	// index. Each check retains multiplicity even for equal occurrences.
	if err := checkAcquisitionResult(got, codes, acquisitions); err != nil {
		return err
	}
	return checkComparisonResult(got, codes, comparisons)
}

func sourceBindingCause(state sourceBindingState) error {
	if state == sourceBindingWrong {
		return inputfs.ErrPath
	}
	return fs.ErrNotExist
}

// Check the whole chain, including wrappers outside a typed path error.
func matchesSourceBindingCause(err error, want acquisitionCause) bool {
	var op, path string
	var hasPath bool
	for cause := err; cause != nil; {
		switch typed := cause.(type) {
		case interface{ Unwrap() []error }:
			return false
		case *fs.PathError:
			if hasPath || typed == nil || typed.Err == nil {
				return false
			}
			hasPath, op, path = true, typed.Op, typed.Path
		}
		next := errors.Unwrap(cause)
		if next == nil {
			return hasPath == (want.op != "" || want.path != "") && op == want.op &&
				path == want.path && errors.Is(cause, want.kind)
		}
		cause = next
	}
	return false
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
