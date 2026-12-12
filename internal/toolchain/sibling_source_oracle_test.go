package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/source"
	"pert/internal/targetfile"
)

const (
	siblingOwner   = "leaf"
	siblingRoute   = "vendor/leaf"
	siblingRoot    = "code/src"
	siblingParent  = siblingRoot + "/nested"
	siblingFirst   = siblingParent + "/a.pert"
	siblingLast    = siblingParent + "/z.pert"
	siblingDir     = siblingParent + "/a-private"
	siblingChild   = siblingDir + "/child.pert"
	siblingBinding = siblingOwner + "/os/other.bindings"
	siblingPlan    = "build.plan.json"
	siblingLock    = "build.lock.json"
)

type siblingRequest struct {
	kind, path string
}

func (r siblingRequest) access(dir fs.FS) error {
	if r.kind == "list" {
		_, err := fs.ReadDir(dir, r.path)
		return err
	}
	_, err := fs.ReadFile(dir, r.path)
	return err
}

// Keep the operation, path and terminal cause on one chain. A joined cause
// or a second PathError cannot supply evidence for the first request.
func siblingPathCause(err error) (acquisitionCause, bool) {
	var fact acquisitionCause
	havePath := false
	for current := err; current != nil; current = errors.Unwrap(current) {
		switch current := current.(type) {
		case interface{ Unwrap() []error }:
			return acquisitionCause{}, false
		case *fs.PathError:
			if havePath || current == nil {
				return acquisitionCause{}, false
			}
			fact.op, fact.path = current.Op, current.Path
			havePath = true
		default:
			if havePath && errors.Unwrap(current) == nil {
				fact.kind = current
				return fact, true
			}
		}
	}
	return acquisitionCause{}, false
}

func siblingCauseMatches(err error, want acquisitionCause) bool {
	got, ok := siblingPathCause(err)
	return ok && got.op == want.op && got.path == want.path && errors.Is(got.kind, want.kind)
}

type siblingFixture struct {
	dir, app, leaf string
	root           *plan.Plan
	toolchain      *Toolchain
	deps           map[string]ResolvedDependency
	lock           *plan.Lock
	original       []byte
	pinned         map[string][]byte
}

func putSiblingFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func newSiblingFixture(t *testing.T, listing bool) siblingFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(dir, "app")
	leaf := filepath.Join(app, siblingRoute)
	tcRoot := filepath.Join(dir, "toolchain")
	target := filepath.Join(tcRoot, "targets", pinTarget)
	descriptor, err := json.Marshal(targetfile.Default(pinTarget))
	if err != nil {
		t.Fatal(err)
	}
	putSiblingFile(t, filepath.Join(tcRoot, "components.json"), []byte(`{"compiler":"bin"}`))
	putSiblingFile(t, filepath.Join(tcRoot, "bin/pertc"), []byte("t268 compiler fixture\n"))
	putSiblingFile(t, filepath.Join(target, "descriptor.json"), descriptor)
	putSiblingFile(t, filepath.Join(target, "bindings.json"), []byte(pinBinding("t268_platform")))
	tc, ds := Open(tcRoot)
	if len(ds) != 0 {
		t.Fatal(ds)
	}

	rootText := []byte(`{"schema":"1.0","package":"app","targets":[{"id":"` + pinTarget + `"}],"toolchain":"milestone","dependencies":{"leaf":{"path":"vendor/leaf"}}}`)
	putSiblingFile(t, filepath.Join(app, siblingPlan), rootText)
	putSiblingFile(t, filepath.Join(app, "src/app.pert"), []byte("// t268 root\n"))
	root, ds := plan.Parse(&source.File{Path: "app/" + siblingPlan, Bytes: rootText})
	if len(ds) != 0 || root == nil {
		t.Fatalf("root plan: %v", ds)
	}

	files := map[string][]byte{
		siblingOwner + "/" + siblingPlan: []byte(`{"schema":"1.0","package":"leaf","source_root":"code/src","targets":[{"id":"` + pinTarget + `"}],"toolchain":"milestone","bindings":["os/other.bindings"]}`),
		siblingOwner + "/" + siblingLast: []byte("// separately pinned z\n"),
		siblingBinding:                   []byte(pinBinding("t268_leaf")),
	}
	if listing {
		files[siblingOwner+"/"+siblingChild] = []byte("// child of the listing test directory\n")
	} else {
		files[siblingOwner+"/"+siblingFirst] = []byte("// separately pinned a\n")
	}
	for logical, data := range files {
		putSiblingFile(t, filepath.Join(leaf, strings.TrimPrefix(logical, siblingOwner+"/")), data)
	}
	leafPlan, ds := plan.Parse(&source.File{Path: siblingOwner + "/" + siblingPlan, Bytes: files[siblingOwner+"/"+siblingPlan]})
	if len(ds) != 0 || leafPlan == nil {
		t.Fatalf("leaf plan: %v", ds)
	}
	deps := map[string]ResolvedDependency{siblingOwner: {Plan: leafPlan, Path: siblingRoute}}
	original, err := WriteLockWithDependencies(root, tc, app, deps)
	if err != nil {
		t.Fatal(err)
	}
	lock, ds := plan.ParseLock(&source.File{Path: "app/" + siblingLock, Bytes: original})
	if len(ds) != 0 || lock == nil {
		t.Fatalf("full root lock: %v", ds)
	}
	if ds := CheckLockWithDependencies(root, lock, deps); len(ds) != 0 {
		t.Fatalf("complete lock shape: %v", ds)
	}
	if len(lock.Dependencies) != 1 || lock.Dependencies[siblingOwner].Path != siblingRoute ||
		lock.Dependencies[siblingOwner].Digest != oracleTreeDigest(files) ||
		lock.Bindings[siblingBinding] != oracleDigest(files[siblingBinding]) {
		t.Fatalf("independent J19/J20 baseline: %+v", lock)
	}
	putSiblingFile(t, filepath.Join(app, siblingLock), original)
	return siblingFixture{dir, app, leaf, root, tc, deps, lock, original, files}
}

func (f siblingFixture) fresh(t *testing.T) (*plan.Lock, string, plan.DependencyPinInput) {
	t.Helper()
	lock, ds := plan.ParseLockForOperation(&source.File{
		Path: "app/" + siblingLock, Bytes: readSourceBindingBytes(t, filepath.Join(f.app, siblingLock)),
	})
	if len(ds) != 0 || lock == nil {
		t.Fatalf("operational lock: %v", ds)
	}
	graph := plan.ResolveGraphEvidence(f.root, f.app, plan.GraphPins)
	if graph.Outcome != "" || len(graph.Diagnostics)+len(graph.Unresolved)+len(graph.Conflicts) != 0 {
		t.Fatalf("fresh graph: %+v", graph)
	}
	if ds := plan.CheckLockInventory(lock, graph); len(ds) != 0 {
		t.Fatalf("fresh inventory: %v", ds)
	}
	outcome, ds, inputs, gaps := plan.CheckDependencyPinInputs(lock, graph)
	if outcome != "" || len(ds)+len(gaps) != 0 || len(inputs) != 1 {
		t.Fatalf("fresh rows: %q %v %v %v", outcome, ds, inputs, gaps)
	}
	input := inputs[0]
	info, err := os.Stat(f.leaf)
	if err != nil || input.Plan == nil || input.Identity == nil || input.Plan.Package != siblingOwner ||
		input.Plan.SourceRoot != siblingRoot || input.Path != siblingRoute || !os.SameFile(info, input.Identity) ||
		!input.TreeRowVerified || !input.SourceRootAvailable || input.PlanDigest != oracleDigest(f.pinned[siblingOwner+"/"+siblingPlan]) {
		t.Fatalf("fresh route and identity: %+v %v", input, err)
	}
	return lock, graph.RootDir, input
}

func (f siblingFixture) restrict(t *testing.T, request siblingRequest) func() {
	t.Helper()
	path := filepath.Join(f.leaf, request.path)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	mode := fs.FileMode(0)
	if request.kind == "list" {
		mode = 0o100 // Keep search permission so the denial is specifically listing.
	}
	original := info.Mode().Perm()
	restored := false
	restore := func() {
		if restored {
			return
		}
		if err := os.Chmod(path, original); err != nil {
			t.Error(err)
			return
		}
		restored = true
	}
	t.Cleanup(restore)
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != mode {
		t.Skipf("filesystem does not support chmod %o for %s", mode, request.path)
	}
	return restore
}

func (f siblingFixture) prove(t *testing.T, requests, denied []siblingRequest, files map[string][]byte) map[string]acquisitionCause {
	t.Helper()
	direct := os.DirFS(f.leaf)
	pkg, identity, err := openDependencyFS(f.app, siblingRoute)
	actual, statErr := os.Stat(f.leaf)
	if err != nil || statErr != nil || identity == nil || !os.SameFile(identity, actual) {
		t.Fatalf("complete route identity: %v %v", err, statErr)
	}
	for _, path := range []string{".", "code", siblingRoot, siblingParent} {
		info, err := os.Lstat(filepath.Join(f.leaf, path))
		if err != nil || !info.IsDir() {
			t.Fatalf("real ancestor %s: %v %v", path, info, err)
		}
		if _, err := fs.ReadDir(direct, path); err != nil {
			t.Fatalf("readable ancestor %s: %v", path, err)
		}
	}

	causes := make(map[string]acquisitionCause)
	for _, request := range requests {
		parent, entry := filepath.Split(request.path)
		entries, err := fs.ReadDir(direct, strings.TrimSuffix(parent, "/"))
		if err != nil || !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
			return e.Name() == entry && (request.kind == "list" && e.IsDir() ||
				request.kind == "read" && e.Type().IsRegular())
		}) {
			t.Fatalf("exact reachable entry for %s %s: %v", request.kind, request.path, err)
		}
		if !slices.Contains(denied, request) {
			if err := request.access(pkg); err != nil {
				t.Fatalf("independent reach of %s %s: %v", request.kind, request.path, err)
			}
			continue
		}

		relativeErr := request.access(direct)
		if relativeErr == nil {
			t.Skipf("uid %d or filesystem bypasses chmod for %s %s", os.Geteuid(), request.kind, request.path)
		}
		want, ok := siblingPathCause(relativeErr)
		if !ok || want.path != request.path || !errors.Is(want.kind, fs.ErrPermission) {
			t.Fatalf("OS permission evidence for %s %s: %v", request.kind, request.path, relativeErr)
		}
		if err := request.access(pkg); !siblingCauseMatches(err, want) {
			t.Fatalf("package-relative denial for %s %s: %v, independent cause %v", request.kind, request.path, err, want)
		}
		causes[siblingOwner+"/"+request.path] = want
		t.Logf("SIBLING_PROOF %s %s %s %v", request.kind, want.path, want.op, want.kind)
	}
	for logical, want := range files {
		path := strings.TrimPrefix(logical, siblingOwner+"/")
		if _, denied := causes[logical]; denied || strings.HasPrefix(path, siblingDir+"/") && causes[siblingOwner+"/"+siblingDir].kind != nil {
			continue
		}
		if data, err := fs.ReadFile(direct, path); err != nil || !bytes.Equal(data, want) {
			t.Fatalf("independent readable bytes for %s: %v", path, err)
		}
	}
	return causes
}

// Compare the entire reachable fixture before and after each call. A denied
// entry contributes metadata only until the final, unrestricted snapshot.
type siblingDiskEntry struct {
	mode   fs.FileMode
	size   int64
	digest string
}

func (f siblingFixture) disk(t *testing.T, denied []siblingRequest) map[string]siblingDiskEntry {
	t.Helper()
	unreadable := make(map[string]bool)
	for _, r := range denied {
		unreadable[filepath.Join(f.leaf, r.path)] = true
	}
	entries := make(map[string]siblingDiskEntry)
	err := filepath.WalkDir(f.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		key := strings.TrimPrefix(path, f.dir)
		record := siblingDiskEntry{mode: info.Mode()}
		if info.Mode().IsRegular() {
			record.size = info.Size()
			if !unreadable[path] {
				record.digest = oracleDigest(readSourceBindingBytes(t, path))
			}
		}
		entries[key] = record
		if unreadable[path] && entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// D6, J17, J19, J20: match independent acquisitions and comparisons to
// occurrences in the actual call. Q-A permits diagnostic wording to vary.
func checkSiblingResult(result dependencyPinResult, wantAcquisitions map[string]acquisitionCause, wantPins map[string]dependencyPinComparison) error {
	remainingAcquisitions, remainingPins := maps.Clone(wantAcquisitions), maps.Clone(wantPins)
	claimed := make([]bool, len(result.occurrences))
	claim := func(index int, code string) bool {
		if index < 0 || index >= len(claimed) || claimed[index] {
			return false
		}
		got := result.occurrences[index]
		got.Msg = ""
		if !reflect.DeepEqual(got, oracleFailure(code, "")) {
			return false
		}
		claimed[index] = true
		return true
	}
	for _, got := range result.acquisitions {
		want, expected := remainingAcquisitions[got.entry]
		if !expected || got.owner != siblingOwner || got.route != siblingRoute || got.role != "source" ||
			got.request != siblingOwner+"/"+siblingRoot || !siblingCauseMatches(got.err, want) ||
			!claim(got.occurrence, "PLAN.0020") {
			return fmt.Errorf("unexpected acquisition at occurrence %d: %s %s %s %s %s (%v)",
				got.occurrence, got.owner, got.route, got.role, got.request, got.entry, got.err)
		}
		delete(remainingAcquisitions, got.entry)
	}
	for _, got := range result.mismatches {
		want, expected := remainingPins[got.comparison.binding]
		if !expected || got.comparison != want || !claim(got.occurrence, "PLAN.0021") {
			return fmt.Errorf("unexpected pin comparison at occurrence %d: %+v", got.occurrence, got.comparison)
		}
		delete(remainingPins, got.comparison.binding)
	}
	if len(remainingAcquisitions)+len(remainingPins) != 0 || slices.Contains(claimed, false) {
		return fmt.Errorf("missing acquisitions %q, missing pin keys %q, occurrence codes %q, claimed %v",
			slices.Sorted(maps.Keys(remainingAcquisitions)), slices.Sorted(maps.Keys(remainingPins)), pinCodes(result.occurrences), claimed)
	}
	return nil
}

func siblingRaw(t *testing.T, label string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("SIBLING_RAW %s %s", label, data)
}

func siblingLogRoute(t *testing.T, result dependencyPinResult, target bool, gaps []string, lockHash string) {
	t.Helper()
	var acquisitions, comparisons [][]any
	for _, got := range result.acquisitions {
		cause, _ := siblingPathCause(got.err)
		acquisitions = append(acquisitions, []any{got.occurrence, got.owner, got.route, got.role, got.request, got.entry,
			cause.op, cause.path, fmt.Sprintf("%T", cause.kind), fmt.Sprint(cause.kind), fmt.Sprint(got.err)})
	}
	for _, got := range result.mismatches {
		c := got.comparison
		comparisons = append(comparisons, []any{got.occurrence, c.owner, c.route, c.binding, c.computed, c.pinned})
	}
	siblingRaw(t, "route", map[string]any{
		"occ": result.occurrences, "acquisitions": acquisitions, "comparisons": comparisons,
		"target_returned": target, "gaps": gaps, "lock_sha256": lockHash,
	})
}

// This secondary call exposes raw digests and the traversal boundary. The
// occurrence associations above come from the verifier's own result.
type siblingTrace struct {
	fs.FS
	events [][]string
}

func (tr *siblingTrace) ReadDir(path string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(tr.FS, path)
	tr.events = append(tr.events, []string{"list", path, fmt.Sprint(err)})
	return entries, err
}

func (tr *siblingTrace) ReadFile(path string) ([]byte, error) {
	data, err := fs.ReadFile(tr.FS, path)
	tr.events = append(tr.events, []string{"read", path, fmt.Sprint(err)})
	return data, err
}

func (f siblingFixture) secondary(t *testing.T, input plan.DependencyPinInput, fresh bool, binding, tree string) {
	t.Helper()
	dir, _, err := openDependencyFS(f.app, siblingRoute)
	if err != nil {
		t.Fatal(err)
	}
	trace := &siblingTrace{FS: dir}
	mode, planDigest := verifyDependencySources, ""
	if fresh {
		mode, planDigest = readDependencySources, input.PlanDigest
	}
	digest, bindings, failures := acquireDependencyInputs(trace, input.Plan, planDigest, mode, nil)
	if digest != tree || !maps.Equal(bindings, map[string]string{siblingBinding: binding}) {
		t.Errorf("secondary digest %q and bindings %v, want tree %q and binding %q", digest, bindings, tree, binding)
	}
	var raw []string
	for _, failure := range failures {
		raw = append(raw, fmt.Sprint(failure.err))
	}
	siblingRaw(t, "secondary", map[string]any{"tree": digest, "bindings": bindings, "errors": raw, "events": trace.events})
}

func (f siblingFixture) writer(t *testing.T, denied []siblingRequest, causes map[string]acquisitionCause, binding, tree string) {
	t.Helper()
	candidate, err := WriteLockWithDependencies(f.root, f.toolchain, f.app, f.deps)
	switch {
	case len(denied) != 0:
		if candidate != nil || !siblingCauseMatches(err, causes[siblingOwner+"/"+denied[0].path]) {
			t.Errorf("writer first error for %s %s or nil candidate: %v, candidate present=%t", denied[0].kind, denied[0].path, err, candidate != nil)
		}
	case err != nil || candidate == nil:
		t.Errorf("writer candidate unavailable: %v", err)
	default:
		lock, ds := plan.ParseLock(&source.File{Path: "app/" + siblingLock, Bytes: candidate})
		if len(ds) != 0 || lock == nil {
			t.Fatalf("writer lock: %v", ds)
		}
		if lock.Dependencies[siblingOwner].Digest != tree || lock.Bindings[siblingBinding] != binding ||
			bytes.Equal(candidate, f.original) != (binding == oracleDigest(f.pinned[siblingBinding])) {
			t.Errorf("writer candidate had wrong tree, binding, or original bytes: %+v", lock)
		}
	}
	var candidateHash string
	if candidate != nil {
		candidateHash = oracleDigest(candidate)
	}
	cause, _ := siblingPathCause(err)
	siblingRaw(t, "writer", map[string]any{
		"candidate_present": candidate != nil, "candidate_sha256": candidateHash, "error": fmt.Sprint(err),
		"first":       []string{cause.op, cause.path, fmt.Sprintf("%T", cause.kind), fmt.Sprint(cause.kind)},
		"lock_sha256": oracleDigest(readSourceBindingBytes(t, filepath.Join(f.app, siblingLock))),
	})
}

func TestSiblingSourceOracle(t *testing.T) {
	for _, layout := range []struct {
		name  string
		first siblingRequest
	}{
		{"member-member", siblingRequest{"read", siblingFirst}},
		{"listing-member", siblingRequest{"list", siblingDir}},
	} {
		for _, binding := range []string{"unchanged-binding", "stale-binding"} {
			for _, state := range []struct {
				name   string
				faults []int
			}{
				{"clean", nil},
				{"first-alone", []int{0}},
				{"second-alone", []int{1}},
				{"both", []int{0, 1}},
				{"restored", []int{0, 1}},
			} {
				t.Run(layout.name+"/"+binding+"/"+state.name, func(t *testing.T) {
					runSiblingCell(t, layout.first, binding == "stale-binding", state.name == "restored", state.faults)
				})
			}
		}
	}
}

func runSiblingCell(t *testing.T, first siblingRequest, stale, restored bool, faults []int) {
	t.Helper()
	f := newSiblingFixture(t, first.kind == "list")
	files := maps.Clone(f.pinned)
	if stale {
		files[siblingBinding] = []byte(pinBinding("t268_stale_leaf"))
		putSiblingFile(t, filepath.Join(f.leaf, "os/other.bindings"), files[siblingBinding])
	}
	initial := f.disk(t, nil)
	requests := []siblingRequest{first, {"read", siblingLast}}
	var denied []siblingRequest
	var restore []func()
	for _, fault := range faults {
		denied = append(denied, requests[fault])
		restore = append(restore, f.restrict(t, requests[fault]))
	}
	causes := f.prove(t, requests, denied, files)
	if restored {
		for _, undo := range restore {
			undo()
		}
		denied = nil
		causes = f.prove(t, requests, nil, files)
		if !maps.Equal(f.disk(t, nil), initial) {
			t.Fatal("restored inputs differ before verification")
		}
	}
	before := f.disk(t, denied)
	assertDisk := func(t *testing.T) {
		t.Helper()
		if !maps.Equal(f.disk(t, denied), before) {
			t.Error("call changed the fixture on disk")
		}
	}
	tree, binding := "", oracleDigest(files[siblingBinding])
	if len(denied) == 0 {
		tree = oracleTreeDigest(files)
	}
	pins := make(map[string]dependencyPinComparison)
	if stale {
		pins[siblingBinding] = dependencyPinComparison{siblingOwner, siblingRoute, siblingBinding, binding, oracleDigest(f.pinned[siblingBinding])}
		if tree != "" {
			pins[""] = dependencyPinComparison{siblingOwner, siblingRoute, "", tree, oracleTreeDigest(f.pinned)}
		}
	}
	operational, rootDir, input := f.fresh(t)
	for _, phase := range []string{"complete", "fresh"} {
		t.Run(phase, func(t *testing.T) {
			var result dependencyPinResult
			var target TargetInputs
			var gaps []string
			if phase == "complete" {
				target, result = verifyTargetWithDependencies(f.root, f.lock, f.toolchain, f.app, f.deps)
			} else {
				result, gaps = verifyDependencyPinInputs(operational, rootDir, []plan.DependencyPinInput{input})
			}
			assertDisk(t)
			if err := checkSiblingResult(result, causes, pins); err != nil {
				t.Error(err)
			}
			if len(gaps) != 0 {
				t.Errorf("fresh identity gaps: %v", gaps)
			}
			targetReturned := !reflect.DeepEqual(target, TargetInputs{})
			if phase == "complete" && len(denied) == 0 && !stale {
				_, platform := target.Signatures["t268_platform"]
				_, leaf := target.Signatures["t268_leaf"]
				if !platform || !leaf || len(target.Signatures) != 2 || target.BindingError != nil ||
					!reflect.DeepEqual(target.Descriptor, targetfile.Default(pinTarget)) {
					t.Errorf("healthy target inputs: %+v", target)
				}
			} else if targetReturned {
				t.Error("unexpected target inputs")
			}
			siblingLogRoute(t, result, targetReturned, gaps, oracleDigest(readSourceBindingBytes(t, filepath.Join(f.app, siblingLock))))
			f.secondary(t, input, phase == "fresh", binding, tree)
		})
	}
	t.Run("writer", func(t *testing.T) {
		f.writer(t, denied, causes, binding, tree)
		assertDisk(t)
	})
	for _, undo := range restore {
		undo()
	}
	f.prove(t, requests, nil, files)
	if !maps.Equal(f.disk(t, nil), initial) {
		t.Error("complete fixture differs after restoring access")
	}
	t.Log("SIBLING_RESTORED")
}

func TestSiblingSourceOracleEqualCount(t *testing.T) {
	for _, first := range []string{siblingFirst, siblingDir} {
		t.Run(filepath.Base(first), func(t *testing.T) {
			const last = siblingOwner + "/" + siblingLast
			public := []diag.Occurrence{
				oracleFailure("PLAN.0020", "second member first"),
				oracleFailure("PLAN.0021", "reworded binding"),
				oracleFailure("PLAN.0020", "first member last"),
			}
			causes := make(map[string]acquisitionCause)
			var acquisitions []dependencyAcquisitionFinding
			for index, path := range []string{siblingLast, first} {
				entry := siblingOwner + "/" + path
				causes[entry] = acquisitionCause{"open", path, fs.ErrPermission}
				pathErr := &fs.PathError{Op: "open", Path: path, Err: fmt.Errorf("inner: %w", fs.ErrPermission)}
				acquisitions = append(acquisitions, dependencyAcquisitionFinding{
					dependencyAcquisitionFailure: dependencyAcquisitionFailure{"source", siblingOwner + "/" + siblingRoot, entry, fmt.Errorf("outer: %w", pathErr)},
					owner:                        siblingOwner, route: siblingRoute, occurrence: index * 2,
				})
			}
			pin := dependencyPinComparison{siblingOwner, siblingRoute, siblingBinding, "new", "original"}
			pins := map[string]dependencyPinComparison{siblingBinding: pin}
			good := dependencyPinResult{occurrences: public, acquisitions: acquisitions, mismatches: []dependencyPinMismatch{{pin, 1}}}
			if err := checkSiblingResult(good, causes, pins); err != nil {
				t.Fatalf("valid reordering, wording and wrapped cause: %v", err)
			}
			for _, control := range []struct {
				name   string
				change func(*dependencyPinResult)
			}{
				{"duplicate-member", func(r *dependencyPinResult) { r.acquisitions[1] = r.acquisitions[0]; r.acquisitions[1].occurrence = 2 }},
				{"duplicate-slot", func(r *dependencyPinResult) { r.acquisitions[0].occurrence = 2 }},
				{"pin-slot", func(r *dependencyPinResult) { r.acquisitions[0].occurrence = 1 }},
				{"out-of-range-slot", func(r *dependencyPinResult) { r.acquisitions[0].occurrence = 3 }},
				{"wrong-owner", func(r *dependencyPinResult) { r.acquisitions[0].owner = "other" }},
				{"wrong-route", func(r *dependencyPinResult) { r.acquisitions[0].route = "another/leaf" }},
				{"wrong-role", func(r *dependencyPinResult) { r.acquisitions[0].role = "binding" }},
				{"wrong-request", func(r *dependencyPinResult) { r.acquisitions[0].request = last }},
				{"wrong-entry", func(r *dependencyPinResult) { r.acquisitions[0].entry = siblingOwner + "/" + siblingChild }},
				{"wrong-path", func(r *dependencyPinResult) { r.acquisitions[0].err = r.acquisitions[1].err }},
				{"wrong-operation", func(r *dependencyPinResult) {
					r.acquisitions[0].err = &fs.PathError{Op: "stat", Path: siblingLast, Err: fs.ErrPermission}
				}},
				{"wrong-cause", func(r *dependencyPinResult) {
					r.acquisitions[0].err = &fs.PathError{Op: "open", Path: siblingLast, Err: fs.ErrNotExist}
				}},
				{"outer-join", func(r *dependencyPinResult) {
					r.acquisitions[0].err = errors.Join(r.acquisitions[0].err, r.acquisitions[1].err)
				}},
				{"nested-join", func(r *dependencyPinResult) {
					r.acquisitions[0].err = &fs.PathError{Op: "open", Path: siblingLast, Err: errors.Join(fs.ErrNotExist, r.acquisitions[1].err)}
				}},
				{"nested-path", func(r *dependencyPinResult) {
					r.acquisitions[0].err = &fs.PathError{Op: "open", Path: siblingLast, Err: r.acquisitions[1].err}
				}},
				{"empty-outer-path", func(r *dependencyPinResult) {
					r.acquisitions[0].err = &fs.PathError{Op: "open", Err: r.acquisitions[0].err}
				}},
				{"incomplete-tree-instead-of-binding", func(r *dependencyPinResult) { r.mismatches[0].comparison.binding = "" }},
				{"exchanged-operands", func(r *dependencyPinResult) {
					r.mismatches[0].comparison.computed, r.mismatches[0].comparison.pinned = pin.pinned, pin.computed
				}},
				{"comparison-in-acquisition-slot", func(r *dependencyPinResult) { r.mismatches[0].occurrence = 2 }},
			} {
				t.Run(control.name, func(t *testing.T) {
					mutated := good
					mutated.acquisitions = slices.Clone(good.acquisitions)
					mutated.mismatches = slices.Clone(good.mismatches)
					control.change(&mutated)
					if err := checkSiblingResult(mutated, causes, pins); err == nil {
						t.Fatal("equal-count substitution accepted")
					}
				})
			}
		})
	}
}
