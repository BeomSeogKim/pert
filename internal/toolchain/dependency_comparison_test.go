package toolchain

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
)

const (
	comparisonOwner      = "leaf"
	comparisonBindingKey = "leaf/os/sys.bindings"
	comparisonOtherKey   = "leaf/os/other.bindings"
	comparisonFreshRoute = "../app/vendor/leaf"
	comparisonFullRoute  = "vendor/leaf"
)

type comparisonCase struct {
	name                                             string
	staleTree, staleBinding, missingOther, staleRoot bool
	freshCodes, fullCodes                            string
	treeIndex, bindingIndex                          int
}

var comparisonCases = []comparisonCase{
	{name: "matching", treeIndex: -1, bindingIndex: -1},
	{name: "tree-only", staleTree: true, freshCodes: "PLAN.0021", fullCodes: "PLAN.0021", treeIndex: 0, bindingIndex: -1},
	{name: "binding-only", staleBinding: true, freshCodes: "PLAN.0021", fullCodes: "PLAN.0021", treeIndex: -1, bindingIndex: 0},
	{name: "dual-stale", staleTree: true, staleBinding: true, freshCodes: "PLAN.0021 PLAN.0021", fullCodes: "PLAN.0021 PLAN.0021", treeIndex: 0, bindingIndex: 1},
	{name: "incomplete-tree", staleBinding: true, missingOther: true, freshCodes: "PLAN.0020 PLAN.0021", fullCodes: "PLAN.0020 PLAN.0021", treeIndex: -1, bindingIndex: 1},
	{name: "dual-after-root", staleTree: true, staleBinding: true, staleRoot: true, freshCodes: "PLAN.0021 PLAN.0021", fullCodes: "PLAN.0021 PLAN.0021 PLAN.0021", treeIndex: 0, bindingIndex: 1},
}

type comparisonFact struct {
	index                                   int
	owner, route, binding, computed, pinned string
}

type comparisonFixture struct {
	dependencyFixture
	lock                                                     *plan.Lock
	graph                                                    plan.GraphEvidence
	fresh                                                    []plan.DependencyPinInput
	leafDir                                                  string
	treeComputed, treePinned, bindingComputed, bindingPinned string
}

func newComparisonFixture(t *testing.T, tc comparisonCase) comparisonFixture {
	t.Helper()
	f, dir := newIndependentBindingFixture(t)
	original, baseline := f.lock(t)
	const planKey = "leaf/build.plan.json"
	files := map[string][]byte{
		planKey:                       oracleRead(t, dir, "build.plan.json"),
		"leaf/code/src/nested/a.pert": oracleRead(t, dir, "code/src/nested/a.pert"),
		comparisonOtherKey:            oracleRead(t, dir, "os/other.bindings"),
		comparisonBindingKey:          oracleRead(t, dir, "os/sys.bindings"),
	}
	tree := oracleTreeDigest(files)
	binding := oracleDigest(files[comparisonBindingKey])
	rootBinding := oracleDigest(oracleRead(t, f.dir, "os/sys.bindings"))
	if baseline.Dependencies[comparisonOwner].Digest != tree ||
		baseline.Bindings[comparisonBindingKey] != binding ||
		baseline.Bindings[comparisonOtherKey] != oracleDigest(files[comparisonOtherKey]) ||
		baseline.Bindings["app/os/sys.bindings"] != rootBinding {
		t.Fatal("independent file and tree digests disagree with the writer's lock")
	}

	lockBytes := bytes.Clone(original)
	repin := func(current, replacement string) {
		t.Helper()
		if bytes.Count(lockBytes, []byte(current)) != 1 || bytes.Contains(lockBytes, []byte(replacement)) {
			t.Fatalf("pin replacement is ambiguous: %s -> %s", current, replacement)
		}
		lockBytes = bytes.Replace(lockBytes, []byte(current), []byte(replacement), 1)
	}
	if tc.staleTree {
		repin(tree, oracleDigest([]byte("stale tree pin")))
	}
	if tc.staleBinding {
		repin(binding, oracleDigest([]byte("stale binding pin")))
	}
	if tc.staleRoot {
		repin(rootBinding, oracleDigest([]byte("stale root binding pin")))
	}
	write(t, filepath.Join(f.dir, "build.lock.json"), string(lockBytes))
	lock := parseEvidenceLock(t, oracleRead(t, f.dir, "build.lock.json"))

	if tc.missingOther {
		path := filepath.Join(dir, "os/other.bindings")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("missing tree member: %v", err)
		}
	}
	if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
		t.Fatalf("full lock shape: %v", ds)
	}
	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	if g.Outcome != "" || len(g.Diagnostics) != 0 {
		t.Fatalf("graph: %q, %v", g.Outcome, g.Diagnostics)
	}
	if ds := plan.CheckLockInventory(lock, g); len(ds) != 0 {
		t.Fatalf("inventory: %v", ds)
	}
	outcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
	if outcome != "" || len(rows) != 0 || len(inputs) != 2 || len(gaps) != 0 {
		t.Fatalf("rows: %q, %v, inputs %d, gaps %v", outcome, rows, len(inputs), gaps)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	leaf := inputs[0]
	if leaf.Plan.Package != comparisonOwner || leaf.Path != comparisonFreshRoute ||
		!os.SameFile(info, leaf.Identity) || !leaf.TreeRowVerified || !leaf.SourceRootAvailable ||
		leaf.PlanDigest != oracleDigest(files[planKey]) {
		t.Fatalf("fresh leaf premise: %+v", leaf)
	}
	fullRoute := f.deps[comparisonOwner].Path
	fullInfo, err := os.Stat(filepath.Join(f.dir, fullRoute))
	if err != nil || fullRoute != comparisonFullRoute || !os.SameFile(info, fullInfo) ||
		lock.Dependencies[comparisonOwner].Path != fullRoute {
		t.Fatalf("full route: %q (%v)", fullRoute, err)
	}
	pinnedTree, pinnedBinding := lock.Dependencies[comparisonOwner].Digest, lock.Bindings[comparisonBindingKey]
	if (tree != pinnedTree) != tc.staleTree || (binding != pinnedBinding) != tc.staleBinding {
		t.Fatal("the selected lock pins do not establish the intended comparison")
	}
	if tc.missingOther {
		tree = "" // The incomplete input has no comparable tree digest.
	}
	return comparisonFixture{f, lock, g, inputs, dir, tree, pinnedTree, binding, pinnedBinding}
}

func (f comparisonFixture) facts(tc comparisonCase, route string, offset int) []comparisonFact {
	var want []comparisonFact
	if tc.treeIndex >= 0 {
		want = append(want, comparisonFact{
			index: tc.treeIndex + offset, owner: comparisonOwner, route: route,
			computed: f.treeComputed, pinned: f.treePinned,
		})
	}
	if tc.bindingIndex >= 0 {
		want = append(want, comparisonFact{
			index: tc.bindingIndex + offset, owner: comparisonOwner, route: route,
			binding: comparisonBindingKey, computed: f.bindingComputed, pinned: f.bindingPinned,
		})
	}
	return want
}

func TestDependencyPinComparisons(t *testing.T) {
	for _, tc := range comparisonCases {
		t.Run(tc.name, func(t *testing.T) {
			f := newComparisonFixture(t, tc)
			fresh, gaps := verifyDependencyPinInputs(f.lock, f.graph.RootDir, f.fresh)
			if gaps != nil {
				t.Fatalf("fresh gaps: %v", gaps)
			}
			if err := checkComparisonResult(fresh, tc.freshCodes, f.facts(tc, comparisonFreshRoute, 0)); err != nil {
				t.Errorf("fresh: %v", err)
			}

			inputs, full := verifyTargetWithDependencies(f.root, f.lock, f.tc, f.dir, f.deps)
			offset := 0
			if tc.staleRoot {
				offset = 1 // The earlier root mismatch has the same code.
			}
			if err := checkComparisonResult(full, tc.fullCodes, f.facts(tc, comparisonFullRoute, offset)); err != nil {
				t.Errorf("full: %v", err)
			}
			if tc.fullCodes == "" {
				if inputs.Signatures["leaf_call"].Symbol != "leaf_call" || inputs.BindingError != nil {
					t.Errorf("matching target inputs: %+v", inputs)
				}
			} else if !reflect.DeepEqual(inputs, TargetInputs{}) {
				t.Errorf("failed verification returned target inputs: %+v", inputs)
			}
		})
	}
}

func TestDependencyPinComparisonControls(t *testing.T) {
	tc := comparisonCases[5] // Dual mismatch after a same-code root mismatch.
	f := newComparisonFixture(t, tc)
	_, original := verifyTargetWithDependencies(f.root, f.lock, f.tc, f.dir, f.deps)
	want := f.facts(tc, comparisonFullRoute, 1)
	if err := checkComparisonResult(original, tc.fullCodes, want); err != nil {
		t.Fatal(err)
	}

	for _, control := range []struct {
		name   string
		accept bool
		change func(*dependencyPinResult)
	}{
		{"wording", true, func(r *dependencyPinResult) {
			for i := range r.occurrences {
				r.occurrences[i].Msg = "Different diagnostic text."
			}
		}},
		{"second-tree", false, func(r *dependencyPinResult) {
			r.mismatches[1].comparison = r.mismatches[0].comparison
			r.occurrences[2] = r.occurrences[1]
		}},
		{"switched-operands", false, func(r *dependencyPinResult) {
			c := &r.mismatches[1].comparison
			c.computed, c.pinned = c.pinned, c.computed
		}},
		{"wrong-key", false, func(r *dependencyPinResult) {
			r.mismatches[1].comparison.binding = comparisonOtherKey
		}},
		{"wrong-owner", false, func(r *dependencyPinResult) {
			r.mismatches[1].comparison.owner = "lib"
		}},
		{"wrong-route", false, func(r *dependencyPinResult) {
			r.mismatches[0].comparison.route = comparisonFreshRoute
		}},
		{"wrong-occurrence", false, func(r *dependencyPinResult) {
			r.mismatches[0].occurrence = 0
		}},
		{"missing", false, func(r *dependencyPinResult) {
			r.mismatches = r.mismatches[:1]
		}},
		{"extra", false, func(r *dependencyPinResult) {
			r.mismatches = append(r.mismatches, r.mismatches[1])
		}},
		{"reordered", false, func(r *dependencyPinResult) {
			r.mismatches[0], r.mismatches[1] = r.mismatches[1], r.mismatches[0]
		}},
	} {
		t.Run(control.name, func(t *testing.T) {
			modified := dependencyPinResult{
				occurrences: slices.Clone(original.occurrences),
				mismatches:  slices.Clone(original.mismatches),
			}
			control.change(&modified)
			if err := checkComparisonResult(modified, tc.fullCodes, want); (err == nil) != control.accept {
				t.Fatalf("accept = %t, want %t (%v)", err == nil, control.accept, err)
			}
		})
	}
}

func checkComparisonResult(result dependencyPinResult, codes string, want []comparisonFact) error {
	var occurrences []diag.Occurrence
	for _, code := range strings.Fields(codes) {
		occurrences = append(occurrences, oracleFailure(code, ""))
	}
	projected := slices.Clone(result.occurrences)
	for i := range projected {
		projected[i].Msg = ""
	}
	if !reflect.DeepEqual(projected, occurrences) {
		return fmt.Errorf("ordered findings %v, want %v", projected, occurrences)
	}
	if len(result.mismatches) != len(want) {
		return fmt.Errorf("mismatches %v, want %v", result.mismatches, want)
	}
	for i, mismatch := range result.mismatches {
		c := mismatch.comparison
		got := comparisonFact{mismatch.occurrence, c.owner, c.route, c.binding, c.computed, c.pinned}
		if got != want[i] {
			return fmt.Errorf("comparison %d: got %+v, want %+v", i, got, want[i])
		}
	}
	return nil
}
