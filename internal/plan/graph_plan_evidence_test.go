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

func TestGraphPlanReadEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, code, ordinaryCode string
		cause                    error
		laterSupplier            bool
	}{
		{name: "absent", code: "PLAN.0020", ordinaryCode: "PLAN.0022", cause: fs.ErrNotExist},
		{name: "wrong-kind", code: "PLAN.0008", ordinaryCode: "PLAN.0008", cause: inputfs.ErrPath},
		{name: "later-supplier", code: "PLAN.0020", ordinaryCode: "PLAN.0022", cause: fs.ErrNotExist, laterSupplier: true},
		{name: "healthy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(base, "app")
			const leafRoute = "vendor/leaf"
			relayPath := "../../app/vendor/leaf"
			deps := `"leaf":{"path":"vendor/leaf"},"relay":{"path":"relay"}`
			var outcome string
			var want []graphPlanReadFailure
			var frontier []GraphEdge
			var pinCodes, ordinaryCodes []string
			if tc.cause == nil {
				graphPackage(t, filepath.Join(root, leafRoute), graphPlan("leaf", linuxGraphTarget))
			} else {
				relayPath = "../../app/mirror/leaf"
				deps = `"ahead":{"path":"ahead"},"alpha":{"path":"alpha"},` + deps
				graphPackage(t, filepath.Join(root, "alpha"), graphPlan("alpha", linuxGraphTarget+`,"source_root":"gone"`))
				for _, route := range []string{leafRoute, "mirror/leaf"} {
					dir := filepath.Join(root, route)
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					if tc.cause == fs.ErrNotExist {
						err = os.WriteFile(filepath.Join(dir, "Build.plan.json"), []byte(graphPlan("leaf", linuxGraphTarget)), 0o644)
					} else {
						err = os.Mkdir(filepath.Join(dir, "build.plan.json"), 0o755)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if tc.cause == inputfs.ErrPath {
					for _, name := range []string{"ahead", "alpha/gone"} {
						if err := os.WriteFile(filepath.Join(root, name), nil, 0o644); err != nil {
							t.Fatal(err)
						}
					}
				}
				outcome = "missing_prerequisite"
				pinCodes = []string{tc.code, tc.code, tc.code, tc.code}
				ordinaryCodes = []string{tc.ordinaryCode, tc.ordinaryCode, tc.ordinaryCode, tc.ordinaryCode}
				// Slots 0 and 1 belong to the directory and source-root findings.
				want = []graphPlanReadFailure{
					{index: 2, edge: GraphEdge{"app", "leaf", leafRoute}, route: graphPath{root, leafRoute},
						request: "vendor/leaf/build.plan.json", err: tc.cause},
					{index: 3, edge: GraphEdge{"relay", "leaf", relayPath}, route: graphPath{base, "app/mirror/leaf"},
						request: "app/mirror/leaf/build.plan.json", err: tc.cause},
				}
				frontier = []GraphEdge{{"app", "ahead", "ahead"}}
				if tc.laterSupplier {
					deps += `,"zlast":{"path":"zlast"}`
					graphPackage(t, filepath.Join(root, "zlast"), graphPlan("zlast", linuxGraphTarget+
						`,"dependencies":{"leaf":{"path":"../later/leaf"}}`))
					graphPackage(t, filepath.Join(root, "later/leaf"), graphPlan("leaf", linuxGraphTarget))
				} else {
					frontier = append(frontier, want[0].edge, want[1].edge)
				}
			}
			graphPackage(t, filepath.Join(root, "relay"), graphPlan("relay", linuxGraphTarget+
				`,"dependencies":{"leaf":{"path":"`+relayPath+`"}}`))
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{`+deps+`}`)

			check := func(g GraphEvidence, codes []string, reads []graphPlanReadFailure) {
				t.Helper()
				if g.Outcome != outcome || !reflect.DeepEqual(g.Unresolved, frontier) ||
					!matchesGraphPlanReads(g, codes, reads) {
					t.Fatalf("graph outcome/frontier = %q %v, findings = %+v, reads = %+v, want %q %v %v %+v",
						g.Outcome, g.Unresolved, g.Diagnostics, g.planReadFailures, outcome, frontier, codes, reads)
				}
				checkGraphPlanReadAccessor(t, g, reads)
				for _, packages := range []func() ([]ResolvedPackage, []string){g.PinPackages, g.WriterPackages} {
					got, gaps := packages()
					if gaps != nil || (outcome != "" && got != nil) ||
						(outcome == "" && (len(got) != 3 || got[1].Plan.Package != "leaf" || got[2].Plan.Package != "relay")) {
						t.Fatalf("complete package gate = %v, %v", got, gaps)
					}
				}
				hasLeaf := tc.cause == nil || tc.laterSupplier
				if (g.Declaration("leaf") != nil) != hasLeaf || (g.Identity("leaf") != nil) != hasLeaf {
					t.Fatalf("leaf declaration = %v, identity = %v", g.Declaration("leaf"), g.Identity("leaf"))
				}
			}
			first := ResolveGraphEvidence(p, root, GraphPins)
			check(first, pinCodes, want)
			if tc.cause != nil {
				edge, _, _, request, err := first.SourceRootFailure(1)
				if len(first.sourceRootFailures) != 1 || edge != (GraphEdge{"app", "alpha", "alpha"}) ||
					request != "alpha/gone" || !errors.Is(err, tc.cause) {
					t.Fatalf("source-root evidence = %v, %q, %v", edge, request, err)
				}
			}

			rows := lockDep("relay", "relay")
			wantPaths := []string{"relay"}
			switch {
			case tc.laterSupplier:
				rows = lockDep("alpha", "alpha") + "," + lockDep("leaf", "later/leaf") + "," + rows + "," + lockDep("zlast", "zlast")
				wantPaths = []string{"alpha", "later/leaf", "relay", "zlast"}
			case tc.cause != nil:
				rows = lockDep("alpha", "alpha") + "," + rows
				wantPaths = []string{"alpha", "relay"}
			default:
				rows = lockDep("leaf", leafRoute) + "," + rows
				wantPaths = []string{"../app/vendor/leaf", "relay"}
				pkgs, _ := first.WriterPackages()
				if pkgs[1].RelativePath != leafRoute {
					t.Fatalf("writer leaf path = %q", pkgs[1].RelativePath)
				}
			}
			rowOutcome, ds, inputs, gaps := CheckDependencyPinInputs(evidenceLock(t, rows, ""), first)
			if rowOutcome != "" || ds != nil || gaps != nil || len(inputs) != len(wantPaths) {
				t.Fatalf("pin gate = %q %v %v %v", rowOutcome, ds, inputs, gaps)
			}
			for i, input := range inputs {
				if input.Path != wantPaths[i] || input.Identity == nil || !input.TreeRowVerified ||
					input.SourceRootAvailable != (input.Plan.Package != "alpha") {
					t.Fatalf("pin supplier = %+v, want path %q", input, wantPaths[i])
				}
			}
			if tc.name == "absent" {
				checkGraphPlanReadControls(t, first, pinCodes, want)
			}

			firstDiagnostics, firstReads := snapshotGraphPlanReads(first)
			repeat := ResolveGraphEvidence(p, root, GraphPins)
			check(repeat, pinCodes, want)
			repeatDiagnostics, repeatReads := snapshotGraphPlanReads(repeat)
			if !reflect.DeepEqual(firstDiagnostics, repeatDiagnostics) || !reflect.DeepEqual(firstReads, repeatReads) {
				t.Fatalf("raw graph repeat changed: first %v %+v, repeat %v %+v",
					firstDiagnostics, firstReads, repeatDiagnostics, repeatReads)
			}
			ordinary := ResolveGraphEvidence(p, root, GraphOrdinary)
			check(ordinary, ordinaryCodes, nil)
			legacy := resolveGraph(p, root, GraphPins, true)
			if legacy.Outcome != outcome || !matchesGraphPlanReads(legacy.GraphEvidence, pinCodes, nil) {
				t.Fatalf("legacy outcome = %q, findings = %v, reads = %+v", legacy.Outcome, legacy.Diagnostics, legacy.planReadFailures)
			}
			checkGraphPlanReadAccessor(t, legacy.GraphEvidence, nil)
		})
	}

	t.Run("parsing", func(t *testing.T) {
		root := t.TempDir()
		graphPackage(t, filepath.Join(root, "leaf"), "{")
		p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"leaf":{"path":"leaf"}}`)
		g := ResolveGraphEvidence(p, root, GraphPins)
		if g.Outcome != "invalid_invocation" || len(g.Diagnostics) == 0 || len(g.planReadFailures) != 0 ||
			len(g.sourceRootFailures) != 0 || len(g.Unresolved) != 0 || g.Declaration("leaf") != nil {
			t.Fatalf("parse failure = %q, findings = %v, reads = %+v, unresolved = %v",
				g.Outcome, g.Diagnostics, g.planReadFailures, g.Unresolved)
		}
		checkGraphPlanReadAccessor(t, g, nil)
	})
}

func checkGraphPlanReadAccessor(t *testing.T, g GraphEvidence, want []graphPlanReadFailure) {
	t.Helper()
	for index := -1; index <= len(g.Diagnostics); index++ {
		var expected graphPlanReadFailure
		for _, read := range want {
			if read.index != index {
				continue
			}
			expected = read
			original := slices.IndexFunc(g.planReadFailures, func(read graphPlanReadFailure) bool {
				return read.index == index
			})
			if original < 0 {
				t.Fatalf("missing private plan read at index %d", index)
			}
			// The private matcher already verified this typed error and its cause.
			expected.err = g.planReadFailures[original].err
			break
		}
		edge, base, route, request, err := g.PlanReadFailure(index)
		if edge != expected.edge || base != expected.route.base || route != expected.route.name ||
			request != expected.request || err != expected.err {
			t.Fatalf("accessor at %d = %v %q %q %q %v, want %+v", index, edge, base, route, request, err, expected)
		}
	}
}

func matchesGraphPlanReads(g GraphEvidence, codes []string, want []graphPlanReadFailure) bool {
	if len(g.Diagnostics) != len(codes) || len(g.planReadFailures) != len(want) {
		return false
	}
	for i, code := range codes {
		got := g.Diagnostics[i]
		got.Msg = ""
		if !reflect.DeepEqual(got, diag.Occurrence{
			Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: "missing_prerequisite"},
		}) {
			return false
		}
	}
	seen := make(map[int]bool, len(want))
	for _, read := range g.planReadFailures {
		i := slices.IndexFunc(want, func(w graphPlanReadFailure) bool { return w.edge == read.edge })
		if i < 0 || seen[i] {
			return false
		}
		seen[i] = true
		w := want[i]
		if read.index != w.index || read.index < 0 || read.index >= len(g.Diagnostics) ||
			read.route != w.route || read.request != w.request {
			return false
		}
		err, ok := read.err.(*fs.PathError)
		if !ok || err.Op != "open" || err.Path != w.request || err.Err != w.err {
			return false
		}
	}
	return true
}

// The validated occurrences have value spans and no nested mutable fields.
// The validated path errors have immutable sentinel causes.
func snapshotGraphPlanReads(g GraphEvidence) ([]diag.Occurrence, []graphPlanReadFailure) {
	reads := slices.Clone(g.planReadFailures)
	for i := range reads {
		err := *reads[i].err.(*fs.PathError)
		reads[i].err = &err
	}
	return slices.Clone(g.Diagnostics), reads
}

func checkGraphPlanReadControls(t *testing.T, g GraphEvidence, codes []string, want []graphPlanReadFailure) {
	t.Helper()
	for _, control := range []struct {
		name   string
		accept bool
		change func(*GraphEvidence)
	}{
		{"wording", true, func(g *GraphEvidence) { g.Diagnostics[2].Msg = "Reworded evidence." }},
		{"record-order", true, func(g *GraphEvidence) {
			g.planReadFailures[0], g.planReadFailures[1] = g.planReadFailures[1], g.planReadFailures[0]
		}},
		{"replace-pair", false, func(g *GraphEvidence) {
			g.Diagnostics[3] = g.Diagnostics[2]
			g.planReadFailures[1] = g.planReadFailures[0]
			g.planReadFailures[1].index = 3
		}},
		{"exchange-indexes", false, func(g *GraphEvidence) {
			g.planReadFailures[0].index, g.planReadFailures[1].index = g.planReadFailures[1].index, g.planReadFailures[0].index
		}},
		{"earlier-finding", false, func(g *GraphEvidence) { g.planReadFailures[0].index = 0 }},
		{"out-of-range", false, func(g *GraphEvidence) { g.planReadFailures[0].index = len(g.Diagnostics) }},
		{"wrong-role", false, func(g *GraphEvidence) {
			g.sourceRootFailures = append(slices.Clone(g.sourceRootFailures), graphSourceRootFailure(g.planReadFailures[0]))
			g.planReadFailures = g.planReadFailures[1:]
		}},
		{"owner", false, func(g *GraphEvidence) { g.planReadFailures[0].edge.From = "relay" }},
		{"declaring-spelling", false, func(g *GraphEvidence) { g.planReadFailures[0].edge.Path = "../app/vendor/leaf" }},
		{"base", false, func(g *GraphEvidence) { g.planReadFailures[0].route.base = g.planReadFailures[1].route.base }},
		{"route", false, func(g *GraphEvidence) { g.planReadFailures[0].route.name = "app/vendor/leaf" }},
		{"request", false, func(g *GraphEvidence) { g.planReadFailures[0].request = "vendor/leaf/src" }},
		{"error-request", false, func(g *GraphEvidence) { g.planReadFailures[0].err.(*fs.PathError).Path = "vendor/leaf/src" }},
		{"operation", false, func(g *GraphEvidence) { g.planReadFailures[0].err.(*fs.PathError).Op = "stat" }},
		{"cause", false, func(g *GraphEvidence) { g.planReadFailures[0].err.(*fs.PathError).Err = inputfs.ErrPath }},
		{"joined-cause", false, func(g *GraphEvidence) {
			g.planReadFailures[0].err.(*fs.PathError).Err = errors.Join(fs.ErrPermission,
				&fs.PathError{Op: "open", Path: "vendor/other/build.plan.json", Err: fs.ErrNotExist})
		}},
		{"extra-record", false, func(g *GraphEvidence) { g.planReadFailures = append(g.planReadFailures, g.planReadFailures[0]) }},
	} {
		t.Run(control.name, func(t *testing.T) {
			changed := g
			changed.Diagnostics, changed.planReadFailures = snapshotGraphPlanReads(g)
			control.change(&changed)
			if got := matchesGraphPlanReads(changed, codes, want); got != control.accept {
				t.Fatalf("accept = %v, want %v", got, control.accept)
			}
		})
	}

	// Model a second call reusing the first call's diagnostic and error storage.
	shared := g
	shared.Diagnostics, shared.planReadFailures = snapshotGraphPlanReads(g)
	ds, reads := snapshotGraphPlanReads(shared)
	shared.Diagnostics[2].Msg = "Different on repeat."
	shared.planReadFailures[0].err.(*fs.PathError).Err = fs.ErrPermission
	if !reflect.DeepEqual(ds, g.Diagnostics) || !reflect.DeepEqual(reads, g.planReadFailures) {
		t.Fatal("first observation changed after capture")
	}
}
