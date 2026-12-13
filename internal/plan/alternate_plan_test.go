package plan

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"pert/internal/diag"
	"pert/internal/inputfs"
)

func TestGraphAlternatePlanAdmission(t *testing.T) {
	const missing = "missing_prerequisite"
	const invalid = "invalid_invocation"
	for _, relay := range []string{"a_relay", "z_relay"} {
		for _, tc := range []struct {
			name, alternate, outcome, ordinary, pins string
			cause                                    error
		}{
			{name: "absent", outcome: missing, ordinary: "PLAN.0022", pins: "PLAN.0020", cause: fs.ErrNotExist},
			{name: "wrong-kind", outcome: missing, ordinary: "PLAN.0008", pins: "PLAN.0008", cause: inputfs.ErrPath},
			{name: "invalid-plan", alternate: graphPlan("leaf", linuxGraphTarget+`,"source_root":null`), outcome: invalid, ordinary: "PLAN.0005", pins: "PLAN.0005"},
			{name: "different-name", alternate: graphPlan("other", linuxGraphTarget), outcome: invalid, ordinary: "PLAN.0009", pins: "PLAN.0009"},
			{name: "competitor", alternate: graphPlan("leaf", linuxGraphTarget), outcome: invalid, ordinary: "PLAN.0009", pins: "PLAN.0009"},
			{name: "same-identity"},
		} {
			t.Run(relay+"/"+tc.name, func(t *testing.T) {
				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				leafPlan := graphPlan("leaf", linuxGraphTarget+`,"bindings":["api.bind"]`)
				graphPackage(t, filepath.Join(root, "direct"), leafPlan)
				written := "alternate"
				if tc.name == "same-identity" {
					written = "../direct"
				}
				edge := GraphEdge{From: relay, Name: "leaf", Path: written}
				graphPackage(t, filepath.Join(root, relay), graphPlan(relay, linuxGraphTarget+
					`,"dependencies":{"leaf":{"path":"`+written+`"}}`))
				alternateDir := filepath.Join(root, relay, "alternate")
				if tc.alternate != "" {
					graphPackage(t, alternateDir, tc.alternate)
				}
				if tc.cause != nil {
					dir := alternateDir
					if tc.cause == inputfs.ErrPath {
						dir = filepath.Join(dir, "build.plan.json")
					}
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"leaf":{"path":"direct"},"`+relay+`":{"path":"`+relay+`"}}`)
				direct, err := os.Stat(filepath.Join(root, "direct"))
				if err != nil {
					t.Fatal(err)
				}
				for _, mode := range []struct {
					name, code string
					mode       GraphMode
				}{{"ordinary", tc.ordinary, GraphOrdinary}, {"pins", tc.pins, GraphPins}} {
					t.Run(mode.name, func(t *testing.T) {
						g := ResolveGraphEvidence(p, root, mode.mode)
						if g.Outcome != tc.outcome || codes(g.Diagnostics) != mode.code {
							t.Fatalf("graph = %q %v, want %q %s", g.Outcome, g.Diagnostics, tc.outcome, mode.code)
						}
						var reads []graphPlanReadFailure
						if tc.cause != nil {
							if got := g.Diagnostics[0].Span; got != (diag.Unavailable{Reason: missing}) {
								t.Fatalf("acquisition span = %v", got)
							}
							if mode.mode == GraphPins {
								reads = []graphPlanReadFailure{{
									edge: edge, route: graphPath{root, relay + "/alternate"},
									request: relay + "/alternate/build.plan.json", err: tc.cause,
								}}
								if !matchesGraphPlanReads(g, []string{mode.code}, reads) {
									t.Fatalf("pin plan read = %+v, want %+v", g.planReadFailures, reads)
								}
							}
						}
						if len(g.planReadFailures) != len(reads) {
							t.Fatalf("plan read records = %+v, want %+v", g.planReadFailures, reads)
						}
						checkGraphPlanReadAccessor(t, g, reads)
						if tc.name == "competitor" {
							checkAlternatePlanConflict(t, g, edge, direct, alternateDir)
							return
						}
						if len(g.Conflicts) != 0 || !os.SameFile(direct, g.Identity("leaf")) || len(g.Unresolved) != 0 {
							t.Fatalf("leaf identity = %v, conflicts = %v, unresolved = %v", g.Identity("leaf"), g.Conflicts, g.Unresolved)
						}
						checkAlternatePlanLockEvidence(t, g, relay, leafPlan)
					})
				}
			})
		}
	}
}

func checkAlternatePlanConflict(t *testing.T, g GraphEvidence, edge GraphEdge, direct fs.FileInfo, alternateDir string) {
	t.Helper()
	alternate, err := os.Stat(alternateDir)
	if err != nil {
		t.Fatal(err)
	}
	if edge.From == "a_relay" {
		edge = GraphEdge{From: "app", Name: "leaf", Path: "direct"}
		direct, alternate = alternate, direct
	}
	if g.Identity("leaf") != nil || len(g.Conflicts) != 1 {
		t.Fatalf("competing claims: identity = %v, conflicts = %v", g.Identity("leaf"), g.Conflicts)
	}
	conflict := g.Conflicts[0]
	if conflict.Edge != edge || conflict.PriorName != "leaf" ||
		!os.SameFile(conflict.Prior, direct) || !os.SameFile(conflict.Found, alternate) {
		t.Fatalf("conflict = %+v, want edge %v and both directory identities", conflict, edge)
	}
}

func checkAlternatePlanLockEvidence(t *testing.T, g GraphEvidence, relay, leafPlan string) {
	t.Helper()
	relayRow := lockDep(relay, relay)
	complete := evidenceLock(t, relayRow+","+lockDep("leaf", "direct"), `"leaf/api.bind":"`+dA+`"`)
	if ds := CheckLockInventory(complete, g); len(ds) != 0 {
		t.Fatalf("complete inventory = %v", ds)
	}
	omitted := evidenceLock(t, relayRow, "")
	ds, missing := CheckLockInventoryWithEvidence(omitted, g)
	wantMissing := map[int]MissingLockEntry{
		0: {Section: "dependencies", Key: "leaf"},
		1: {Section: "bindings", Key: "leaf/api.bind"},
	}
	if codes(ds) != "PLAN.0018 PLAN.0018" || !reflect.DeepEqual(missing, wantMissing) {
		t.Fatalf("omitted inventory = %v, %v", ds, missing)
	}
	if g.mode == GraphPins {
		for _, l := range []*Lock{complete, omitted} {
			outcome, ds, pins, gaps := CheckDependencyPinInputs(l, g)
			if outcome != "" || len(ds) != 0 || len(gaps) != 0 || len(pins) != 2 {
				t.Fatalf("partial pin evidence = %q %v %v %v", outcome, ds, pins, gaps)
			}
			leaf := pins[0] // "leaf" precedes "z_relay" and follows "a_relay".
			if relay == "a_relay" {
				leaf = pins[1]
			}
			if leaf.Plan != g.Declaration("leaf") || !reflect.DeepEqual(leaf.Plan.Bindings, []string{"api.bind"}) ||
				leaf.Path != "direct" || !os.SameFile(leaf.Identity, g.Identity("leaf")) ||
				leaf.PlanDigest != FileDigest([]byte(leafPlan)) || !leaf.SourceRootAvailable || leaf.TreeRowVerified != (l == complete) {
				t.Fatalf("leaf pin input = %+v, complete = %v", leaf, l == complete)
			}
		}
	}
}
