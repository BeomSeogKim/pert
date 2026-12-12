package toolchain

import (
	"bytes"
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

	"pert/internal/plan"
)

const (
	nestedOracleDir  = sourceBindingRoot + "/nested"
	nestedOracleFile = nestedOracleDir + "/a.pert"
)

// D6–D8, J17, J19–J20, J38, J45–J47, V4. A failed tree comparison
// premise leaves independently reachable source and binding reads in scope.
func TestNestedSourceOracle(t *testing.T) {
	for _, scenario := range []string{"source-only", "binding-only", "both", "restored", "source-disappeared", "directory-denied"} {
		t.Run(scenario, func(t *testing.T) {
			for _, pin := range []string{"fresh-pin", "stale-pin"} {
				t.Run(pin, func(t *testing.T) { runNestedSourceOracle(t, scenario, pin == "stale-pin") })
			}
		})
	}
}

func runNestedSourceOracle(t *testing.T, scenario string, stale bool) {
	t.Helper()
	f, leafDir := newIndependentBindingFixture(t)
	original, lock := f.lock(t)
	lockPath := filepath.Join(f.dir, "build.lock.json")
	write(t, lockPath, string(original))
	if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
		t.Fatalf("pre-acquired lock gate: %v", ds)
	}
	graphLock := parseEvidenceLock(t, original)

	files := make(map[string]string)
	for _, path := range []string{sourceBindingPlan, nestedOracleFile, sourceBindingOther, sourceBindingSys} {
		files["leaf/"+path] = sourceBindingHash(readSourceBindingBytes(t, filepath.Join(leafDir, path)))
	}
	treePin := sourceBindingTreeHash(files)
	sysKey, otherKey := "leaf/"+sourceBindingSys, "leaf/"+sourceBindingOther
	sysPin := files[sysKey]
	if lock.Dependencies["leaf"].Digest != treePin || lock.Bindings[sysKey] != sysPin || lock.Bindings[otherKey] != files[otherKey] {
		t.Fatal("the real lock must pin all four leaf tree members and both bindings")
	}
	t.Logf("original lock=%s leaf tree=%s source=%s sys=%s other=%s",
		sourceBindingHash(original), treePin, files["leaf/"+nestedOracleFile], sysPin, files[otherKey])

	file := filepath.Join(leafDir, nestedOracleFile)
	member, err := os.Lstat(file)
	if err != nil || !member.Mode().IsRegular() {
		t.Fatalf("original pinned member must be a regular file: %v", err)
	}
	sourceDenied := scenario == "source-only" || scenario == "both"
	bindingAbsent := scenario == "binding-only" || scenario == "both"
	directoryDenied := scenario == "directory-denied"
	restored := scenario == "restored"
	var restoreSource func()
	if sourceDenied || restored {
		restoreSource = denyNestedOracleRead(t, file, func(path string) error {
			_, err := os.ReadFile(path)
			return err
		})
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || !os.SameFile(member, info) {
			t.Fatalf("denied read must still refer to the original regular file: %v", err)
		}
	}
	for _, path := range []string{".", "code", sourceBindingRoot, nestedOracleDir, "os"} {
		if _, err := os.ReadDir(filepath.Join(leafDir, path)); err != nil {
			t.Fatalf("establish readable directory %s: %v", path, err)
		}
	}
	if directoryDenied {
		denyNestedOracleRead(t, filepath.Join(leafDir, nestedOracleDir), func(path string) error {
			_, err := os.ReadDir(path)
			return err
		})
	}
	otherFile := filepath.Join(leafDir, sourceBindingOther)
	if bindingAbsent || restored {
		data := readSourceBindingBytes(t, otherFile)
		removeNestedOracleMember(t, otherFile)
		if restored {
			restoreSource()
			if got := sourceBindingHash(readSourceBindingBytes(t, file)); got != files["leaf/"+nestedOracleFile] {
				t.Fatalf("restored source hash = %s", got)
			}
			write(t, otherFile, string(data))
		}
	}
	if scenario == "source-disappeared" {
		removeNestedOracleMember(t, file)
		delete(files, "leaf/"+nestedOracleFile)
	}

	if stale {
		write(t, filepath.Join(leafDir, sourceBindingSys), pinBinding("nested_oracle_changed_call"))
		files[sysKey] = sourceBindingHash(readSourceBindingBytes(t, filepath.Join(leafDir, sourceBindingSys)))
		if files[sysKey] == sysPin {
			t.Fatal("changed binding still matches its pin")
		}
	}

	var unavailable []nestedOracleFailure
	var writerPath string
	var writerErr error
	if sourceDenied || directoryDenied {
		path := nestedOracleFile
		if directoryDenied {
			path = nestedOracleDir
		}
		unavailable = append(unavailable, nestedOracleFailure{
			role: dependencySource, request: "leaf/" + sourceBindingRoot, entry: "leaf/" + path,
			cause: acquisitionCause{op: "open", path: path, kind: fs.ErrPermission},
		})
		writerPath, writerErr = path, fs.ErrPermission
	}
	if bindingAbsent {
		// An absent binding has an exact requested path but no proved entry.
		unavailable = append(unavailable, nestedOracleFailure{
			role: dependencyBinding, request: otherKey,
			cause: acquisitionCause{op: "open", path: sourceBindingOther, kind: fs.ErrNotExist},
		})
		writerPath, writerErr = sourceBindingOther, fs.ErrNotExist
	}
	tree := ""
	if len(unavailable) == 0 {
		tree = sourceBindingTreeHash(files)
	}
	expected := func(route string) []dependencyPinComparison {
		var comparisons []dependencyPinComparison
		if stale {
			comparisons = append(comparisons, dependencyPinComparison{
				owner: "leaf", route: route, binding: sysKey, computed: files[sysKey], pinned: sysPin,
			})
		}
		if tree != "" && tree != treePin {
			comparisons = append(comparisons, dependencyPinComparison{
				owner: "leaf", route: route, computed: tree, pinned: treePin,
			})
		}
		return comparisons
	}

	target, complete := verifyTargetWithDependencies(f.root, lock, f.tc, f.dir, f.deps)
	completeRoute := f.deps["leaf"].Path
	completeExpected := expected(completeRoute)
	checkNestedOracleFindings(t, "complete", completeRoute, complete, unavailable, completeExpected)
	t.Logf("complete target=%t", target.Descriptor.ID != "")
	if len(unavailable)+len(completeExpected) != 0 {
		if !reflect.DeepEqual(target, TargetInputs{}) {
			t.Errorf("failed verification returned target inputs: %+v", target)
		}
	} else {
		symbols := []string{"app_call", "leaf_call", "lib_call", "other_call", "platform_call"}
		if target.Descriptor.ID != pinTarget || target.BindingError != nil || !slices.Equal(slices.Sorted(maps.Keys(target.Signatures)), symbols) {
			t.Errorf("restored pins did not give the complete target inputs: %+v", target)
		}
	}

	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	if g.Outcome != "" || len(g.Diagnostics)+len(g.Unresolved)+len(g.Conflicts) != 0 {
		t.Fatalf("nested mutations leave graph prerequisites intact: outcome=%q findings=%v", g.Outcome, g.Diagnostics)
	}
	if ds := plan.CheckLockInventory(graphLock, g); len(ds) != 0 {
		t.Fatalf("fresh inventory gate: %v", ds)
	}
	outcome, rowFindings, inputs, gaps := plan.CheckDependencyPinInputs(graphLock, g)
	i := slices.IndexFunc(inputs, func(input plan.DependencyPinInput) bool { return input.Plan.Package == "leaf" })
	if outcome != "" || len(rowFindings)+len(gaps) != 0 || len(inputs) != 2 || i < 0 {
		t.Fatalf("fresh row gates: outcome=%q findings=%v inputs=%v gaps=%v", outcome, rowFindings, inputs, gaps)
	}
	leaf := inputs[i]
	info, err := os.Stat(leafDir)
	if err != nil || leaf.Identity == nil || !os.SameFile(info, leaf.Identity) ||
		!leaf.TreeRowVerified || !leaf.SourceRootAvailable || leaf.PlanDigest != files["leaf/"+sourceBindingPlan] {
		t.Fatalf("fresh leaf needs the proved directory, plan, source root and lock row: %+v (%v)", leaf, err)
	}
	// This helper supplies diagnostics only. Do not follow it with a second
	// target walk. The complete path above exercises the actual target gate.
	fresh, gaps := verifyDependencyPinInputs(graphLock, g.RootDir, inputs)
	if len(gaps) != 0 {
		t.Errorf("fresh reopened routes lost identities: %v", gaps)
	}
	checkNestedOracleFindings(t, "fresh", leaf.Path, fresh, unavailable, expected(leaf.Path))

	candidate, err := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps)
	t.Logf("writer candidate=%t digest=%s err=%v", candidate != nil, sourceBindingHash(candidate), err)
	switch {
	case writerErr != nil:
		if candidate != nil || !matchesNestedOracleWriterError(err, writerErr, writerPath) {
			t.Errorf("writer = %q, %v, want no candidate and first error for %s (%v)", candidate, err, writerPath, writerErr)
		}
	case err != nil || candidate == nil:
		t.Errorf("writer could not produce a complete candidate: %v", err)
	case tree == treePin:
		if !bytes.Equal(candidate, original) {
			t.Error("restored writer candidate changed the original bytes")
		}
	default:
		written := parseEvidenceLock(t, candidate)
		wantRows, wantPins := maps.Clone(lock.Dependencies), maps.Clone(lock.Bindings)
		wantRows["leaf"] = plan.LockDependency{Path: sourceBindingLeaf, Digest: tree}
		wantPins[sysKey] = files[sysKey]
		if !maps.Equal(written.Dependencies, wantRows) || !maps.Equal(written.Bindings, wantPins) ||
			!maps.Equal(written.Targets, lock.Targets) || !reflect.DeepEqual(written.Toolchains, lock.Toolchains) {
			t.Errorf("writer did not produce the independently recomputed complete lock: %s", candidate)
		}
	}
	if data := readSourceBindingBytes(t, lockPath); !bytes.Equal(data, original) {
		t.Error("verification or candidate creation changed the existing root lock")
	}
}

// Use real reads to establish the premise. Some platforms or credentials
// permit access despite chmod; such a run cannot attest a denial.
func denyNestedOracleRead(t *testing.T, path string, read func(string) error) func() {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		t.Helper()
		if err := os.Chmod(path, info.Mode().Perm()); err != nil {
			t.Errorf("restore permissions for %s: %v", path, err)
		}
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Skipf("cannot induce a portable denial on this filesystem: %v", err)
	}
	t.Cleanup(restore)
	if err := read(path); err == nil {
		t.Skip("chmod 000 did not deny the actual read")
	} else if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("wanted permission denial for %s: %v", filepath.Base(path), err)
	}
	t.Logf("proved permission denial for %s", filepath.Base(path))
	return restore
}

func removeNestedOracleMember(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("exact entry must be absent after removal: %v", err)
	}
}

func matchesNestedOracleWriterError(err, cause error, path string) bool {
	inner := errors.Unwrap(err)
	if inner == nil {
		return false
	}
	// The writer exposes the selected owner in its outer wrapper only.
	context, ok := strings.CutSuffix(err.Error(), inner.Error())
	return ok && strings.Count(context, `"`) == 2 && strings.Contains(context, quote("leaf")) &&
		(acquisitionCause{op: "open", path: path, kind: cause}).matches(inner)
}

type nestedOracleFailure struct {
	role           dependencyInputRole
	request, entry string
	cause          acquisitionCause
}

func checkNestedOracleFindings(t *testing.T, phase, route string, result dependencyPinResult, unavailable []nestedOracleFailure, comparisons []dependencyPinComparison) {
	t.Helper()
	t.Logf("%s findings: %v", phase, result.occurrences)
	t.Logf("%s acquisitions: %+v; comparisons: %+v", phase, result.acquisitions, result.mismatches)
	if err := matchNestedOracleFindings(result, route, unavailable, comparisons); err != nil {
		t.Errorf("%s: %v", phase, err)
	}
}

func matchNestedOracleFindings(result dependencyPinResult, route string, unavailable []nestedOracleFailure, comparisons []dependencyPinComparison) error {
	seen := make([]bool, len(result.occurrences))
	checkOccurrence := func(index int, code string) error {
		if index < 0 || index >= len(seen) || seen[index] {
			return fmt.Errorf("invalid or reused occurrence index %d for %s", index, code)
		}
		seen[index] = true
		got := result.occurrences[index]
		got.Msg = "" // Q-A: attribution comes from the linked internal record.
		if !reflect.DeepEqual(got, sourceBindingFailure(code, "")) {
			return fmt.Errorf("occurrence %d = %+v, want %s error with unavailable span", index, got, code)
		}
		return nil
	}

	unavailable = slices.Clone(unavailable)
	for _, got := range result.acquisitions {
		if err := checkOccurrence(got.occurrence, "PLAN.0020"); err != nil {
			return err
		}
		i := slices.IndexFunc(unavailable, func(want nestedOracleFailure) bool {
			return got.owner == "leaf" && got.route == route && got.role == want.role &&
				got.request == want.request && got.entry == want.entry && want.cause.matches(got.err)
		})
		if i < 0 {
			return fmt.Errorf("unexpected acquisition %+v (%v)", got, got.err)
		}
		unavailable = slices.Delete(unavailable, i, i+1)
	}
	comparisons = slices.Clone(comparisons)
	for _, got := range result.mismatches {
		if err := checkOccurrence(got.occurrence, "PLAN.0021"); err != nil {
			return err
		}
		i := slices.Index(comparisons, got.comparison)
		if i < 0 {
			return fmt.Errorf("unexpected pin comparison %+v", got)
		}
		comparisons = slices.Delete(comparisons, i, i+1)
	}
	if i := slices.Index(seen, false); i >= 0 {
		return fmt.Errorf("occurrence %d has no associated acquisition or comparison", i)
	}
	if len(unavailable)+len(comparisons) != 0 {
		return fmt.Errorf("missing acquisitions %+v or pin comparisons %+v", unavailable, comparisons)
	}
	return nil
}
