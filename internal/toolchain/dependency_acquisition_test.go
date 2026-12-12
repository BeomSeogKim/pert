package toolchain

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
)

type acquisitionCause struct {
	op, path string
	kind     error
}

func (want acquisitionCause) matches(err error) bool {
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		return want.op == "" && want.path == "" && errors.Is(err, want.kind)
	}
	if pathErr.Op != want.op || pathErr.Path != want.path {
		return false
	}
	// The recorded causes use a single chain to a sentinel or OS error.
	for cause := pathErr.Err; cause != nil; {
		switch cause.(type) {
		case *fs.PathError, interface{ Unwrap() []error }:
			return false
		}
		next := errors.Unwrap(cause)
		if next == nil {
			return errors.Is(cause, want.kind)
		}
		cause = next
	}
	return false
}

type acquisitionFact struct {
	occurrence     int
	owner, route   string
	role           dependencyInputRole
	request, entry string
	cause          acquisitionCause
}

func checkAcquisitionResult(result dependencyPinResult, codes string, want []acquisitionFact) error {
	if pinCodes(result.occurrences) != codes {
		return fmt.Errorf("codes = %q, want %q", pinCodes(result.occurrences), codes)
	}
	for _, original := range result.occurrences {
		got := original
		got.Msg = ""
		if !reflect.DeepEqual(got, (diag.Occurrence{Code: got.Code, Sev: diag.Error, Span: diag.Unavailable{Reason: "missing_prerequisite"}})) {
			return fmt.Errorf("occurrence fields = %+v", got)
		}
	}
	if len(result.acquisitions) != len(want) {
		return fmt.Errorf("acquisitions = %+v, want %+v", result.acquisitions, want)
	}
	for i, got := range result.acquisitions {
		w := want[i]
		if got.occurrence != w.occurrence || got.owner != w.owner || got.route != w.route ||
			got.role != w.role || got.request != w.request || got.entry != w.entry || !w.cause.matches(got.err) {
			return fmt.Errorf("acquisition %d = %+v (%v), want %+v", i, got, got.err, w)
		}
	}
	return nil
}

func TestDependencyPinAcquisitions(t *testing.T) {
	const (
		pkg        = "leaf"
		dir        = "vendor/leaf"
		freshRoute = "../app/vendor/leaf"
		planFile   = "build.plan.json"
		root       = "code/src"
		nested     = "code/src/nested/a.pert"
		sys        = "os/sys.bindings"
		other      = "os/other.bindings"
		third      = "third.bindings"
	)
	missing := fs.ErrNotExist
	kind := inputfs.ErrPath
	pathCause := func(path string, cause error) acquisitionCause { return acquisitionCause{"open", path, cause} }
	fact := func(role dependencyInputRole, request, entry string, cause acquisitionCause) acquisitionFact {
		return acquisitionFact{owner: pkg, route: dir, role: role, request: request, entry: entry, cause: cause}
	}
	planMissing := fact(dependencyPlan, "leaf/"+planFile, "", pathCause(planFile, missing))
	rootMissing := fact(dependencySource, "leaf/"+root, "", pathCause(root, missing))
	rootKind := fact(dependencySource, "leaf/"+root, "leaf/"+root, acquisitionCause{kind: kind})
	nestedDenied := fact(dependencySource, "leaf/"+root, "leaf/"+nested, pathCause(nested, fs.ErrPermission))
	bindingMissing := fact(dependencyBinding, "leaf/"+sys, "", pathCause(sys, missing))
	otherMissing := fact(dependencyBinding, "leaf/"+other, "", pathCause(other, missing))
	bindingKind := fact(dependencyBinding, "leaf/"+sys, "", pathCause(sys, kind))
	otherKind := fact(dependencyBinding, "leaf/"+other, "", pathCause(other, kind))
	dirMissing := fact(dependencyDirectory, dir, "", pathCause(".", missing))
	dirKind := fact(dependencyDirectory, dir, dir, acquisitionCause{kind: kind})
	type fault struct {
		path string
		kind error
	}
	for _, tc := range []struct {
		name                           string
		faults                         []fault
		staleRoot, staleBinding        bool
		fullCode, freshCode, graphCode string
		full, fresh                    []acquisitionFact
		writer                         acquisitionCause
	}{
		{name: "matching"},
		{name: "directory-absent", faults: []fault{{".", missing}}, fullCode: "PLAN.0020", freshCode: "PLAN.0020", graphCode: "PLAN.0020",
			full: []acquisitionFact{dirMissing}, fresh: []acquisitionFact{dirMissing}, writer: pathCause(planFile, missing)},
		{name: "directory-file", faults: []fault{{".", kind}}, fullCode: "PLAN.0008", freshCode: "PLAN.0008", graphCode: "PLAN.0008",
			full: []acquisitionFact{dirKind}, fresh: []acquisitionFact{dirKind}, writer: pathCause(planFile, kind)},
		{name: "plan-absent", faults: []fault{{planFile, missing}}, fullCode: "PLAN.0020", graphCode: "PLAN.0020",
			full: []acquisitionFact{planMissing}, writer: pathCause(planFile, missing)},
		{name: "source-root-absent", faults: []fault{{root, missing}}, fullCode: "PLAN.0020", freshCode: "PLAN.0020", graphCode: "PLAN.0020",
			full: []acquisitionFact{rootMissing}, fresh: []acquisitionFact{rootMissing}, writer: pathCause(root, missing)},
		{name: "source-root-file", faults: []fault{{root, kind}}, fullCode: "PLAN.0008", freshCode: "PLAN.0008", graphCode: "PLAN.0008",
			full: []acquisitionFact{rootKind}, fresh: []acquisitionFact{rootKind}, writer: acquisitionCause{kind: kind}},
		{name: "nested-denial", faults: []fault{{nested, fs.ErrPermission}}, fullCode: "PLAN.0020", freshCode: "PLAN.0020",
			full: []acquisitionFact{nestedDenied}, fresh: []acquisitionFact{nestedDenied}, writer: pathCause(nested, fs.ErrPermission)},
		{name: "binding-absent", faults: []fault{{sys, missing}}, fullCode: "PLAN.0020", freshCode: "PLAN.0020",
			full: []acquisitionFact{bindingMissing}, fresh: []acquisitionFact{bindingMissing}, writer: pathCause(sys, missing)},
		{name: "binding-directory", faults: []fault{{sys, kind}}, fullCode: "PLAN.0008", freshCode: "PLAN.0008",
			full: []acquisitionFact{bindingKind}, fresh: []acquisitionFact{bindingKind}, writer: pathCause(sys, kind)},
		{name: "disjoint", faults: []fault{{sys, missing}, {other, missing}}, fullCode: "PLAN.0020 PLAN.0020", freshCode: "PLAN.0020 PLAN.0020",
			full: []acquisitionFact{bindingMissing, otherMissing}, fresh: []acquisitionFact{bindingMissing, otherMissing}, writer: pathCause(sys, missing)},
		{name: "plan-before-binding", faults: []fault{{planFile, missing}, {sys, missing}}, fullCode: "PLAN.0020 PLAN.0020", freshCode: "PLAN.0020", graphCode: "PLAN.0020",
			full: []acquisitionFact{planMissing, bindingMissing}, fresh: []acquisitionFact{bindingMissing}, writer: pathCause(planFile, missing)},
		{name: "binding-before-source-root", faults: []fault{{root, missing}, {other, missing}}, fullCode: "PLAN.0020 PLAN.0020", freshCode: "PLAN.0020 PLAN.0020", graphCode: "PLAN.0020",
			full: []acquisitionFact{otherMissing, rootMissing}, fresh: []acquisitionFact{otherMissing, rootMissing}, writer: pathCause(other, missing)},
		{name: "mixed", faults: []fault{{other, missing}}, staleRoot: true, staleBinding: true, fullCode: "PLAN.0021 PLAN.0020 PLAN.0021", freshCode: "PLAN.0020 PLAN.0021",
			full: []acquisitionFact{otherMissing}, fresh: []acquisitionFact{otherMissing}, writer: pathCause(other, missing)},
		{name: "shared-absent", faults: []fault{{"os", missing}}, staleBinding: true, fullCode: "PLAN.0020 PLAN.0020 PLAN.0021", freshCode: "PLAN.0020 PLAN.0020 PLAN.0021",
			full: []acquisitionFact{bindingMissing, otherMissing}, fresh: []acquisitionFact{bindingMissing, otherMissing}, writer: pathCause(sys, missing)},
		{name: "shared-file", faults: []fault{{"os", kind}}, staleBinding: true, fullCode: "PLAN.0008 PLAN.0008 PLAN.0021", freshCode: "PLAN.0008 PLAN.0008 PLAN.0021",
			full: []acquisitionFact{bindingKind, otherKind}, fresh: []acquisitionFact{bindingKind, otherKind}, writer: pathCause(sys, kind)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, leaf := newIndependentBindingFixture(t)
			text := strings.Replace(string(oracleRead(t, leaf, planFile)), `"os/other.bindings"]`, `"os/other.bindings","third.bindings"]`, 1)
			p := writeEvidencePlan(t, leaf, text)
			if !slices.Equal(p.Bindings, []string{sys, other, third}) {
				t.Fatalf("binding declarations: %v", p.Bindings)
			}
			f.deps[pkg] = ResolvedDependency{Plan: p, Path: dir}
			write(t, filepath.Join(leaf, third), pinBinding("third_call"))
			raw, lock := f.lock(t)
			graphLock := parseEvidenceLock(t, raw)
			write(t, filepath.Join(f.dir, "build.lock.json"), string(raw))
			graph := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
			checkSourceBindingGraphLock(t, graphLock, graph)
			outcome, findings, savedInputs, gaps := plan.CheckDependencyPinInputs(graphLock, graph)
			if graph.Outcome != "" || len(graph.Diagnostics) != 0 || outcome != "" || len(findings)+len(gaps) != 0 || len(savedInputs) != 2 {
				t.Fatalf("initial fresh gates: %s %v %s %v %v, %d inputs", graph.Outcome, graph.Diagnostics, outcome, findings, gaps, len(savedInputs))
			}
			saved := savedInputs[0]
			info, err := os.Stat(leaf)
			if err != nil || saved.Plan.Package != pkg || saved.Path != freshRoute || !os.SameFile(info, saved.Identity) ||
				!saved.TreeRowVerified || !saved.SourceRootAvailable || saved.PlanDigest != oracleDigest([]byte(text)) {
				t.Fatalf("initial fresh leaf: %+v, stat: %v", saved, err)
			}
			for _, fault := range tc.faults {
				switch fault.kind {
				case fs.ErrPermission:
					member := filepath.Join(leaf, fault.path)
					info, err := os.Lstat(member)
					if err != nil || !info.Mode().IsRegular() {
						t.Fatalf("source member: %v %v", info, err)
					}
					if err := os.Chmod(member, 0); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() {
						if err := os.Chmod(member, info.Mode().Perm()); err != nil {
							t.Error(err)
						}
					})
					if _, err := os.ReadFile(member); err == nil {
						t.Skip("chmod 000 did not deny the source read")
					} else if !errors.Is(err, fs.ErrPermission) {
						t.Fatal(err)
					}
					for _, parent := range []string{".", "code", root, "code/src/nested"} {
						if _, err := os.ReadDir(filepath.Join(leaf, parent)); err != nil {
							t.Fatalf("source ancestor %s: %v", parent, err)
						}
					}
				default:
					state := oracleGone
					if fault.kind == kind {
						state = oracleKind
					}
					oracleSetEntry(t, leaf, fault.path, state, []byte("wrong kind"), fault.path == sys)
				}
			}
			if len(tc.faults) == 1 && tc.faults[0].path == "os" {
				state := oracleGone
				if tc.faults[0].kind == kind {
					state = oracleKind
				}
				oracleProveSharedParent(t, leaf, state)
			}
			const changed = "changed_call"
			if tc.staleRoot {
				write(t, filepath.Join(f.dir, sys), pinBinding("root_"+changed))
			}
			if tc.staleBinding {
				write(t, filepath.Join(leaf, third), pinBinding(changed))
			}
			if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
				t.Fatalf("complete lexical lock gate: %v", ds)
			}
			target, full := verifyTargetWithDependencies(f.root, lock, f.tc, f.dir, f.deps)
			publicTarget, publicFull := f.verify(lock)
			if !reflect.DeepEqual(target, publicTarget) || !reflect.DeepEqual(full.occurrences, publicFull) {
				t.Fatal("full public helper disagrees with the private verifier")
			}
			if tc.fullCode == "" {
				if target.Descriptor.ID != pinTarget || target.BindingError != nil || target.Signatures["third_call"].Symbol != "third_call" {
					t.Fatalf("complete target gate: %+v", target)
				}
			} else if !reflect.DeepEqual(target, TargetInputs{}) {
				t.Fatalf("failed full pins supplied target inputs: %+v", target)
			}
			fresh, gaps := verifyDependencyPinInputs(graphLock, graph.RootDir, savedInputs)
			publicFresh, publicGaps := VerifyDependencyPinInputs(graphLock, graph.RootDir, savedInputs)
			if len(gaps) != 0 || !reflect.DeepEqual(fresh.occurrences, publicFresh) || !reflect.DeepEqual(gaps, publicGaps) {
				t.Fatalf("fresh public helper disagrees or returned route gaps: %v", gaps)
			}
			latestGraph := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
			codes := pinCodes(latestGraph.Diagnostics)
			if codes != tc.graphCode {
				t.Errorf("reacquired graph codes = %q, want %q", codes, tc.graphCode)
			}
			if tc.graphCode != "" {
				packages, _ := latestGraph.PinPackages()
				if latestGraph.Outcome != "missing_prerequisite" || packages != nil {
					t.Errorf("reacquired graph gate: %s %+v", latestGraph.Outcome, packages)
				}
				_, _, latestInputs, _ := plan.CheckDependencyPinInputs(graphLock, latestGraph)
				for _, input := range latestInputs {
					if input.Plan.Package == pkg && (tc.faults[0].path != root || input.SourceRootAvailable) {
						t.Errorf("reacquired graph retained blocked input: %+v", input)
					}
				}
				after, afterGaps := verifyDependencyPinInputs(graphLock, latestGraph.RootDir, latestInputs)
				var want []acquisitionFact
				var wantCodes string
				if tc.name == "binding-before-source-root" {
					want = []acquisitionFact{otherMissing}
					want[0].route = freshRoute
					wantCodes = "PLAN.0020"
				}
				if len(afterGaps) != 0 {
					t.Errorf("reacquired route gaps: %v", afterGaps)
				}
				if err := checkAcquisitionResult(after, wantCodes, want); err != nil {
					t.Errorf("reacquired graph verification: %v", err)
				}
				t.Logf("graph-gated pins=%#v gaps=%v", after.occurrences, afterGaps)
			}
			candidate, writerErr := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps)
			if tc.writer.kind == nil {
				if writerErr != nil || !bytes.Equal(candidate, raw) {
					t.Errorf("clean writer: digest=%s, error=%v", oracleDigest(candidate), writerErr)
				}
			} else if candidate != nil || !tc.writer.matches(writerErr) {
				t.Errorf("first writer failure: bytes=%q, err=%v, want %+v", candidate, writerErr, tc.writer)
			}
			disk := oracleRead(t, f.dir, "build.lock.json")
			if !bytes.Equal(disk, raw) {
				t.Error("lock bytes changed")
			}
			t.Logf("public: full=%#v target=%s signatures=%d fresh=%#v graph=%#v writer=%v candidate=%s lock=%s",
				publicFull, publicTarget.Descriptor.ID, len(publicTarget.Signatures), publicFresh, latestGraph.Diagnostics,
				writerErr, oracleDigest(candidate), oracleDigest(disk))

			offset := 0
			if tc.staleRoot {
				offset = 1
			}
			for _, phase := range []struct {
				name, route, codes string
				got                dependencyPinResult
				want               []acquisitionFact
				offset             int
			}{
				{"fresh", freshRoute, tc.freshCode, fresh, tc.fresh, 0},
				{"full", dir, tc.fullCode, full, tc.full, offset},
			} {
				want := slices.Clone(phase.want)
				for i := range want {
					want[i].occurrence = i + phase.offset
					want[i].route = phase.route
					if want[i].role == dependencyDirectory {
						want[i].request = phase.route
						if want[i].entry != "" {
							want[i].entry = phase.route
						}
					}
				}
				if err := checkAcquisitionResult(phase.got, phase.codes, want); err != nil {
					t.Errorf("%s: %v", phase.name, err)
				}
				if tc.staleBinding {
					i := len(phase.got.occurrences) - 1
					m := dependencyPinMismatch{comparison: dependencyPinComparison{
						owner: pkg, route: phase.route, binding: "leaf/" + third,
						computed: oracleDigest([]byte(pinBinding(changed))), pinned: lock.Bindings["leaf/"+third],
					}, occurrence: i}
					if !slices.Equal(phase.got.mismatches, []dependencyPinMismatch{m}) {
						t.Errorf("%s: independent mismatch = %+v, want %+v", phase.name, phase.got.mismatches, m)
					}
				}
				if tc.name == "disjoint" {
					t.Run(phase.name+"-controls", func(t *testing.T) {
						testAcquisitionSubstitutions(t, phase.got, phase.codes, want)
					})
				}
			}
		})
	}
}

func testAcquisitionSubstitutions(t *testing.T, result dependencyPinResult, codes string, want []acquisitionFact) {
	t.Helper()
	if err := checkAcquisitionResult(result, codes, want); err != nil {
		t.Fatal(err)
	}
	for _, control := range []struct {
		name   string
		mutate func(*dependencyPinResult)
	}{
		{"duplicate", func(r *dependencyPinResult) { r.acquisitions[1] = r.acquisitions[0]; r.acquisitions[1].occurrence = 1 }},
		{"owner", func(r *dependencyPinResult) { r.acquisitions[0].owner = "lib" }},
		{"route", func(r *dependencyPinResult) { r.acquisitions[0].route = "../lib" }},
		{"role", func(r *dependencyPinResult) { r.acquisitions[0].role = dependencySource }},
		{"scope", func(r *dependencyPinResult) { r.acquisitions[0].request += ".extra" }},
		{"entry", func(r *dependencyPinResult) { r.acquisitions[0].entry = r.acquisitions[0].request }},
		{"occurrence", func(r *dependencyPinResult) { r.acquisitions[0].occurrence = r.acquisitions[1].occurrence }},
		{"joined cause", func(r *dependencyPinResult) {
			f := &r.acquisitions[0]
			f.err = errors.Join(
				&fs.PathError{Op: "open", Path: "os/sys.bindings", Err: fs.ErrPermission},
				&fs.PathError{Op: "open", Path: "other/pkg/os/sys.bindings", Err: fs.ErrNotExist},
			)
		}},
		{"nested joined cause", func(r *dependencyPinResult) {
			r.acquisitions[0].err = &fs.PathError{
				Op: "open", Path: "os/sys.bindings",
				Err: errors.Join(fs.ErrPermission, &fs.PathError{
					Op: "open", Path: "other/pkg/os/sys.bindings", Err: fs.ErrNotExist,
				}),
			}
		}},
		{"wrapped cause", func(r *dependencyPinResult) {
			r.acquisitions[0].err = &fs.PathError{
				Op: "open", Path: "os/sys.bindings", Err: fmt.Errorf("read: %w", fs.ErrNotExist),
			}
		}},
		{"operation", func(r *dependencyPinResult) {
			r.acquisitions[0].err = &fs.PathError{Op: "stat", Path: "os/sys.bindings", Err: fs.ErrNotExist}
		}},
		{"typed request", func(r *dependencyPinResult) {
			r.acquisitions[0].err = &fs.PathError{Op: "open", Path: "os/sys.bindings.extra", Err: fs.ErrNotExist}
		}},
		{"wording", func(r *dependencyPinResult) { r.occurrences[0].Msg = "Different wording." }},
	} {
		t.Run(control.name, func(t *testing.T) {
			changed := result
			changed.acquisitions = slices.Clone(result.acquisitions)
			changed.occurrences = slices.Clone(result.occurrences)
			control.mutate(&changed)
			wantMatch := control.name == "wording" || control.name == "wrapped cause"
			if err := checkAcquisitionResult(changed, codes, want); (err == nil) != wantMatch {
				t.Errorf("comparison result: %v", err)
			}
		})
	}
}
