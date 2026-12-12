package plan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/inputfs"
)

const graphSourceField = `,"source_root":"code/src"`

func TestGraphSourceRootEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		cause      error
	}{
		{name: "absent", code: "PLAN.0020", cause: fs.ErrNotExist},
		{name: "wrong-kind", code: "PLAN.0008", cause: inputfs.ErrPath},
		{name: "healthy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "app")
			deps := `"dep":{"path":"vendor/dep"},"leaf":{"path":"../app/vendor/leaf"},"relay":{"path":"relay"}`
			if tc.cause != nil {
				deps = `"absent":{"path":"absent"},` + deps
			}
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{`+deps+`}`)
			for _, name := range []string{"dep", "leaf"} {
				dir := filepath.Join(root, "vendor", name)
				graphPackage(t, dir, graphPlan(name, linuxGraphTarget+graphSourceField))
				source := filepath.Join(dir, "code", "src")
				switch tc.name {
				case "absent":
					// A directory with a different spelling cannot satisfy the request.
					err = os.MkdirAll(filepath.Join(dir, "code", "SRC"), 0o755)
				case "wrong-kind":
					if name == "dep" {
						// The obstruction can be a prefix or the terminal.
						source = filepath.Dir(source)
					}
					if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
						t.Fatal(err)
					}
					err = os.WriteFile(source, nil, 0o644)
				case "healthy":
					err = os.MkdirAll(source, 0o755)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			graphPackage(t, filepath.Join(root, "relay"), graphPlan("relay", linuxGraphTarget+
				`,"dependencies":{"dep":{"path":"../../app/vendor/dep"}}`))

			var outcome string
			var wantCodes []string
			var want []graphSourceRootFailure
			if tc.cause != nil {
				outcome = "missing_prerequisite"
				wantCodes = []string{"PLAN.0020", tc.code, tc.code}
				want = []graphSourceRootFailure{
					{index: 1, edge: GraphEdge{"app", "dep", "vendor/dep"},
						route: graphPath{root, "vendor/dep"}, request: "vendor/dep/code/src", err: tc.cause},
					{index: 2, edge: GraphEdge{"app", "leaf", "../app/vendor/leaf"},
						route: graphPath{base, "app/vendor/leaf"}, request: "app/vendor/leaf/code/src", err: tc.cause},
				}
			}

			graph := ResolveGraphEvidence(p, root, GraphPins)
			firstDiagnostics, firstAcquisitions := observeGraphSourceRoots(t, "first", graph, outcome, wantCodes, want)

			lock := evidenceLock(t, lockDep("dep", "vendor/dep")+","+
				lockDep("leaf", "vendor/leaf")+","+lockDep("relay", "relay"), "")
			rowOutcome, rows, inputs, gaps := CheckDependencyPinInputs(lock, graph)
			if rowOutcome != "" || rows != nil || gaps != nil || len(inputs) != 3 {
				t.Fatalf("pin gate = %q %v %v %v", rowOutcome, rows, inputs, gaps)
			}
			for i, name := range []string{"dep", "leaf", "relay"} {
				input := inputs[i]
				if input.Plan.Package != name || input.Identity == nil || !input.TreeRowVerified ||
					input.SourceRootAvailable != (tc.cause == nil || name == "relay") {
					t.Fatalf("pin supplier %s = %+v", name, input)
				}
			}
			if inputs[0].Path != "../app/vendor/dep" {
				t.Fatalf("later preferred route = %q", inputs[0].Path)
			}
			for _, packages := range []func() ([]ResolvedPackage, []string){graph.PinPackages, graph.WriterPackages} {
				got, gaps := packages()
				if gaps != nil || (tc.cause != nil && got != nil) || (tc.cause == nil && len(got) != 4) {
					t.Fatalf("complete package gate = %v %v", got, gaps)
				}
			}
			if tc.name == "absent" {
				graphSourceRootControls(t, graph, wantCodes, want)
			}

			repeat := ResolveGraphEvidence(p, root, GraphPins)
			repeatDiagnostics, repeatAcquisitions := observeGraphSourceRoots(t, "repeat", repeat, outcome, wantCodes, want)
			if !reflect.DeepEqual(firstDiagnostics, repeatDiagnostics) {
				t.Fatalf("raw graph diagnostics changed on repeat: first = %v, repeat = %v",
					firstDiagnostics, repeatDiagnostics)
			}
			if !reflect.DeepEqual(firstAcquisitions, repeatAcquisitions) {
				t.Fatalf("graph source-root acquisitions changed on repeat: first = %+v, repeat = %+v",
					firstAcquisitions, repeatAcquisitions)
			}

			ordinary := ResolveGraphEvidence(p, root, GraphOrdinary)
			ordinaryCodes := slices.Clone(wantCodes)
			for i, code := range ordinaryCodes {
				if code == "PLAN.0020" {
					ordinaryCodes[i] = "PLAN.0022"
				}
			}
			if ordinary.Outcome != outcome ||
				!matchesGraphSourceRoots(ordinary.Diagnostics, ordinary.sourceRootFailures, ordinaryCodes, nil) {
				t.Fatalf("ordinary = %q %v %v", ordinary.Outcome, ordinary.Diagnostics, ordinary.sourceRootFailures)
			}
			_, legacyOutcome, legacy := ResolveGraph(p, root)
			if legacyOutcome != outcome || !reflect.DeepEqual(legacy, firstDiagnostics) {
				t.Fatalf("legacy = %q %v, graph = %q %v", legacyOutcome, legacy, outcome, firstDiagnostics)
			}
		})
	}
}

func observeGraphSourceRoots(t *testing.T, call string, g GraphEvidence, outcome string, codes []string,
	want []graphSourceRootFailure) ([]diag.Occurrence, []graphSourceRootFailure) {
	t.Helper()
	if g.Outcome != outcome || !matchesGraphSourceRoots(g.Diagnostics, g.sourceRootFailures, codes, want) {
		t.Fatalf("%s graph outcome = %q, findings = %+v, acquisitions = %+v, want %q %v %+v",
			call, g.Outcome, g.Diagnostics, g.sourceRootFailures, outcome, codes, want)
	}
	for i := -1; i <= len(g.Diagnostics); i++ {
		var expected graphSourceRootFailure
		for j, w := range want {
			if w.index == i {
				expected = g.sourceRootFailures[j]
				break
			}
		}
		edge, base, route, request, err := g.SourceRootFailure(i)
		if edge != expected.edge || base != expected.route.base || route != expected.route.name ||
			request != expected.request || err != expected.err {
			t.Fatalf("%s accessor at %d = %v %q %q %q %v, want %+v", call, i, edge, base, route, request, err, expected)
		}
	}

	// The matched occurrences have value spans and no nested fields to copy.
	diagnostics := slices.Clone(g.Diagnostics)
	acquisitions := slices.Clone(g.sourceRootFailures)
	for i := range acquisitions {
		pathErr := *acquisitions[i].err.(*fs.PathError)
		// Retain the cause verified above as its immutable fixture sentinel.
		pathErr.Err = want[i].err
		acquisitions[i].err = &pathErr
	}
	return diagnostics, acquisitions
}

// D2, D6, V14: compare the diagnostic at its original index, ignoring Msg
// in expected equality while retaining all independently acquired facts.
func matchesGraphSourceRoots(ds []diag.Occurrence, got []graphSourceRootFailure, codes []string, want []graphSourceRootFailure) bool {
	if len(ds) != len(codes) || len(got) != len(want) {
		return false
	}
	for i, d := range ds {
		d.Msg = ""
		if !reflect.DeepEqual(d, diag.Occurrence{
			Code: codes[i], Sev: diag.Error, Span: diag.Unavailable{Reason: "missing_prerequisite"},
		}) {
			return false
		}
	}
	for i, w := range want {
		g := got[i]
		if g.index < 0 || g.index >= len(ds) ||
			!matchesGraphSourceCause(g.err, g.request, w.err) {
			return false
		}
		g.err, w.err = nil, nil
		if g != w {
			return false
		}
	}
	return true
}

func matchesGraphSourceCause(err error, request string, want error) bool {
	pathErr, ok := err.(*fs.PathError)
	if !ok || pathErr.Op != "open" || pathErr.Path != request {
		return false
	}
	for cause := pathErr.Err; cause != nil; cause = errors.Unwrap(cause) {
		switch cause.(type) {
		case *fs.PathError, interface{ Unwrap() []error }:
			return false
		}
		if errors.Unwrap(cause) == nil {
			return errors.Is(cause, want)
		}
	}
	return false
}

func graphSourceRootControls(t *testing.T, g GraphEvidence, codes []string, want []graphSourceRootFailure) {
	t.Helper()
	for _, tc := range []struct {
		name   string
		accept bool
		change func([]diag.Occurrence, []graphSourceRootFailure)
	}{
		{"wording", true, func(ds []diag.Occurrence, _ []graphSourceRootFailure) { ds[2].Msg += " Reworded." }},
		{"duplicate-pair", false, func(ds []diag.Occurrence, facts []graphSourceRootFailure) {
			ds[2], facts[1] = ds[1], facts[0]
			facts[1].index = 2
		}},
		{"index-earlier-finding", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) { facts[0].index = 0 }},
		{"index-out-of-range", false, func(ds []diag.Occurrence, facts []graphSourceRootFailure) { facts[0].index = len(ds) }},
		{"wrong-owner", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) { facts[0].edge.Name = "leaf" }},
		{"wrong-edge", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) { facts[0].edge.From = "relay" }},
		{"preferred-route", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) {
			facts[0].route = graphPath{facts[1].route.base, "app/vendor/dep"}
		}},
		{"wrong-request", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) { facts[0].request += "/unseen" }},
		{"wrong-operation", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) {
			facts[0].err = &fs.PathError{Op: "stat", Path: facts[0].request, Err: fs.ErrNotExist}
		}},
		{"unrelated-cause", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) {
			facts[0].err = &fs.PathError{Op: "open", Path: facts[0].request, Err: fs.ErrPermission}
		}},
		{"borrowed-cause", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) {
			facts[0].err = &fs.PathError{Op: "open", Path: facts[0].request, Err: errors.Join(
				fs.ErrPermission, &fs.PathError{Op: "open", Path: "elsewhere", Err: fs.ErrNotExist},
			)}
		}},
		{"outer-sibling", false, func(_ []diag.Occurrence, facts []graphSourceRootFailure) {
			facts[0].err = errors.Join(fs.ErrPermission, facts[0].err)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds, acquisitions := slices.Clone(g.Diagnostics), slices.Clone(g.sourceRootFailures)
			tc.change(ds, acquisitions)
			if got := matchesGraphSourceRoots(ds, acquisitions, codes, want); got != tc.accept {
				t.Fatalf("matches = %t, want %t", got, tc.accept)
			}
		})
	}
}
