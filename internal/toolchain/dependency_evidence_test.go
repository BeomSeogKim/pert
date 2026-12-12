package toolchain

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/source"
)

func TestDependencyPinEvidence(t *testing.T) {
	f, leafDir := newIndependentBindingFixture(t)
	original, legacyLock := f.lock(t)
	lock := parseEvidenceLock(t, original)
	removeEvidenceInput(t, filepath.Join(leafDir, "code/src"))
	binding := pinBinding("changed_call")
	write(t, filepath.Join(leafDir, "os/sys.bindings"), binding)

	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	if g.Outcome != "missing_prerequisite" || pinCodes(g.Diagnostics) != "PLAN.0020" {
		t.Fatalf("fresh graph = %q, %v", g.Outcome, g.Diagnostics)
	}
	if pkgs, _ := g.PinPackages(); pkgs != nil {
		t.Fatalf("failed graph exposes complete packages: %v", pkgs)
	}
	if ds := plan.CheckLockInventory(lock, g); len(ds) != 0 {
		t.Fatalf("inventory: %v", ds)
	}
	if _, control := f.verify(legacyLock); pinCodes(control) != "PLAN.0020 PLAN.0021" {
		t.Fatalf("pre-acquired control: %v", control)
	}

	got := independentPins(t, lock, g)
	want := []diag.Occurrence{
		occ("PLAN.0020", `Cannot resolve source root "code/src" for dependency "leaf" (J45).`),
		expectedPinMismatch(`the binding file "leaf/os/sys.bindings"`, plan.FileDigest([]byte(binding)), lock.Bindings["leaf/os/sys.bindings"]),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fresh graph and independent pins = %v, want %v", got, want)
	}
}

func TestDependencyPinEvidenceControls(t *testing.T) {
	f, leafDir := newIndependentBindingFixture(t)
	original, _ := f.lock(t)
	lock := parseEvidenceLock(t, original)
	check := func(outcome string, want ...diag.Occurrence) {
		t.Helper()
		g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
		if g.Outcome != outcome || len(plan.CheckLockInventory(lock, g)) != 0 {
			t.Fatalf("graph = %q, %v; inventory = %v", g.Outcome, g.Diagnostics, plan.CheckLockInventory(lock, g))
		}
		if outcome != "" {
			if p, _ := g.PinPackages(); p != nil {
				t.Fatalf("failed graph exposes complete pin view: %v", p)
			}
			if p, _ := g.WriterPackages(); p != nil {
				t.Fatalf("failed graph exposes complete writer view: %v", p)
			}
		}
		assertEvidenceFindings(t, lock, g, want)
	}

	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	_, _, inputs, _ := plan.CheckDependencyPinInputs(lock, g)
	if len(inputs) != 2 || inputs[0].Plan.Package != "leaf" || inputs[0].Path != "../app/vendor/leaf" ||
		lock.Dependencies["leaf"].Path != "vendor/leaf" || !os.SameFile(inputs[0].Identity, g.Identity("leaf")) {
		t.Fatalf("alternate lock spelling did not verify the proved leaf route: %v, %v", inputs, lock.Dependencies)
	}
	check("")

	sourceRoot := filepath.Join(leafDir, "code/src")
	removeEvidenceInput(t, sourceRoot)
	unavailable := occ("PLAN.0020", `Cannot resolve source root "code/src" for dependency "leaf" (J45).`)
	check("missing_prerequisite", unavailable)

	write(t, sourceRoot, "wrong kind")
	changedOther, changedSys := pinBinding("changed_other"), pinBinding("changed_sys")
	write(t, filepath.Join(leafDir, "os/other.bindings"), changedOther)
	write(t, filepath.Join(leafDir, "os/sys.bindings"), changedSys)
	check("missing_prerequisite",
		occ("PLAN.0008", unavailable.Msg),
		evidenceBindingMismatch(lock, "leaf/os/other.bindings", changedOther),
		evidenceBindingMismatch(lock, "leaf/os/sys.bindings", changedSys),
	)

	removeEvidenceInput(t, sourceRoot)
	write(t, filepath.Join(sourceRoot, "nested/a.pert"), "source leaf")
	write(t, filepath.Join(leafDir, "os/other.bindings"), pinBinding("other_call"))
	write(t, filepath.Join(leafDir, "os/sys.bindings"), pinBinding("leaf_call"))
	check("")
}

func TestDependencyPinEvidencePeers(t *testing.T) {
	for _, scenario := range []string{"unread peer", "conflicting supplier", "changed complete peer", "unread binding"} {
		t.Run(scenario, func(t *testing.T) {
			f, leafDir := newIndependentBindingFixture(t)
			peerDir := filepath.Join(f.dir, "vendor/peer")
			targets := `"targets":[{"id":"` + pinTarget + `"}]`
			rootText := `{"schema":"1.0","package":"app",` + targets +
				`,"toolchain":"milestone","bindings":["os/sys.bindings"],"dependencies":{"lib":{"path":"../lib"},"peer":{"path":"vendor/peer"}}}`
			peerText := `{"schema":"1.0","package":"peer",` + targets +
				`,"toolchain":"milestone","bindings":["api.bind"]}`
			f.root = writeEvidencePlan(t, f.dir, rootText)
			f.deps["peer"] = ResolvedDependency{Plan: writeEvidencePlan(t, peerDir, peerText), Path: "vendor/peer"}
			write(t, filepath.Join(peerDir, "src/a.pert"), "source peer")
			write(t, filepath.Join(peerDir, "api.bind"), pinBinding("peer_call"))
			original, _ := f.lock(t)
			lock := parseEvidenceLock(t, original)
			changedLeaf, changedPeer := pinBinding("changed_leaf"), pinBinding("changed_peer")
			write(t, filepath.Join(leafDir, "os/sys.bindings"), changedLeaf)

			leafBinding := evidenceBindingMismatch(lock, "leaf/os/sys.bindings", changedLeaf)
			sourceFailure := occ("PLAN.0020", `Cannot resolve source root "code/src" for dependency "leaf" (J45).`)
			outcome := "missing_prerequisite"
			var want []diag.Occurrence
			switch scenario {
			case "unread peer":
				removeEvidenceInput(t, filepath.Join(peerDir, "build.plan.json"))
				want = []diag.Occurrence{
					occ("PLAN.0020", `Cannot resolve build.plan.json for dependency "peer" (J45).`),
					expectedPinMismatch(`the dependency "leaf" at "../app/vendor/leaf"`,
						evidenceTreeDigest(t, "leaf", leafDir, "build.plan.json", "code/src/nested/a.pert", "os/other.bindings", "os/sys.bindings"),
						lock.Dependencies["leaf"].Digest),
					leafBinding,
				}
			case "conflicting supplier":
				otherDir := filepath.Join(f.dir, "vendor/other")
				writeEvidencePlan(t, otherDir, `{"schema":"1.0","package":"leaf",`+targets+`,"toolchain":"milestone"}`)
				writeEvidencePlan(t, peerDir, strings.TrimSuffix(peerText, "}")+`,"dependencies":{"leaf":{"path":"../other"}}}`)
				outcome = "invalid_invocation"
				want = []diag.Occurrence{
					{Code: "PLAN.0009", Sev: diag.Error, Span: diag.Unavailable{Reason: outcome},
						Msg: `Package "leaf" names more than one directory (J4).`},
					evidencePeerMismatch(t, lock, peerDir),
				}
			case "changed complete peer":
				removeEvidenceInput(t, filepath.Join(leafDir, "code/src"))
				write(t, filepath.Join(peerDir, "api.bind"), changedPeer)
				want = []diag.Occurrence{sourceFailure, leafBinding, evidencePeerMismatch(t, lock, peerDir),
					evidenceBindingMismatch(lock, "peer/api.bind", changedPeer)}
			case "unread binding":
				removeEvidenceInput(t, filepath.Join(leafDir, "code/src"))
				removeEvidenceInput(t, filepath.Join(leafDir, "os/other.bindings"))
				want = []diag.Occurrence{sourceFailure,
					occ("PLAN.0020", `the dependency "leaf" at "../app/vendor/leaf" cannot be digested: binding "leaf/os/other.bindings": open os/other.bindings: file does not exist (J38, J45)`),
					leafBinding}
			}
			g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
			if g.Outcome != outcome || len(plan.CheckLockInventory(lock, g)) != 0 {
				t.Fatalf("graph = %q, %v; inventory = %v", g.Outcome, g.Diagnostics, plan.CheckLockInventory(lock, g))
			}
			assertEvidenceFindings(t, lock, g, want)
		})
	}
}

func TestDependencyPinEvidenceRowFailures(t *testing.T) {
	f, leafDir := newIndependentBindingFixture(t)
	original, _ := f.lock(t)
	sourceRoot := filepath.Join(leafDir, "code/src")
	removeEvidenceInput(t, sourceRoot)
	changedLeaf := pinBinding("changed_sys")
	write(t, filepath.Join(leafDir, "os/sys.bindings"), changedLeaf)
	changedLib := pinBinding("changed_lib")
	libDir := filepath.Join(f.dir, "../lib")
	write(t, filepath.Join(libDir, "os/sys.bindings"), changedLib)
	sourceFailure := occ("PLAN.0020", `Cannot resolve source root "code/src" for dependency "leaf" (J45).`)

	cases := []struct {
		name, rowOutcome, rowCode, rowPath, rowMsg, missing string
		lockBytes                                           []byte
	}{
		{
			name: "different directory", rowOutcome: "invalid_invocation", rowCode: "PLAN.0018", rowPath: `"../lib"`,
			rowMsg:    `the lock path of dependency "leaf" identifies a different directory (J16)`,
			lockBytes: []byte(strings.Replace(string(original), `"vendor/leaf"`, `"../lib"`, 1)),
		},
		{
			name: "missing dependency row", missing: `the lock has no dependency entry "leaf" (J16)`,
			lockBytes: evidenceLockWithoutKey(t, original, "dependencies", "leaf"),
		},
		{
			name: "absent row entry", rowOutcome: "missing_prerequisite", rowCode: "PLAN.0020", rowPath: `"vendor/absent"`,
			rowMsg:    `Cannot resolve the lock path of dependency "leaf" (J45).`,
			lockBytes: []byte(strings.Replace(string(original), `"vendor/leaf"`, `"vendor/absent"`, 1)),
		},
		{
			name: "unpinned binding", missing: `the lock has no binding entry "leaf/os/sys.bindings" (J16)`,
			lockBytes: evidenceLockWithoutKey(t, original, "bindings", "leaf/os/sys.bindings"),
		},
	}
	check := func(t *testing.T, wantOutcome string, wantGraph []diag.Occurrence) {
		t.Helper()
		g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
		if g.Outcome != wantOutcome || !reflect.DeepEqual(g.Diagnostics, wantGraph) {
			t.Fatalf("graph = %q, %v, want %q, %v", g.Outcome, g.Diagnostics, wantOutcome, wantGraph)
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				lock := parseEvidenceLock(t, tc.lockBytes)
				inventory := plan.CheckLockInventory(lock, g)
				if tc.missing == "" {
					if len(inventory) != 0 {
						t.Fatalf("inventory = %v, want no finding", inventory)
					}
				} else if pinCodes(inventory) != "PLAN.0018" || inventory[0].Msg != tc.missing {
					t.Fatalf("inventory = %v, want %s", inventory, tc.missing)
				}
				outcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
				if outcome != tc.rowOutcome || pinCodes(rows) != tc.rowCode || len(gaps) != 0 {
					t.Fatalf("rows = %q, %v, gaps %v", outcome, rows, gaps)
				}
				publicOutcome, publicRows := plan.CheckDependencyLockPaths(lock, g)
				if outcome != publicOutcome || !reflect.DeepEqual(rows, publicRows) {
					t.Fatalf("row check changed: %q, %v; public check %q, %v", outcome, rows, publicOutcome, publicRows)
				}
				if len(rows) != 0 {
					span, ok := rows[0].Span.(diag.Span)
					if !ok || span.Path != "app/build.lock.json" || string(tc.lockBytes[span.Start:span.End]) != tc.rowPath ||
						rows[0].Msg != tc.rowMsg {
						t.Fatalf("row diagnostic = %v, want %q at %s", rows, tc.rowMsg, tc.rowPath)
					}
				}

				var want []diag.Occurrence
				if tc.name == "unpinned binding" && wantOutcome == "" {
					want = append(want, expectedPinMismatch(`the dependency "leaf" at "../app/vendor/leaf"`,
						evidenceTreeDigest(t, "leaf", leafDir, "build.plan.json", "code/src/nested/a.pert", "os/other.bindings", "os/sys.bindings"),
						lock.Dependencies["leaf"].Digest))
				}
				if tc.name != "unpinned binding" {
					want = append(want, evidenceBindingMismatch(lock, "leaf/os/sys.bindings", changedLeaf))
				}
				want = append(want,
					expectedPinMismatch(`the dependency "lib" at "../lib"`,
						evidenceTreeDigest(t, "lib", libDir, "build.plan.json", "code/src/nested/a.pert", "os/sys.bindings"),
						lock.Dependencies["lib"].Digest),
					evidenceBindingMismatch(lock, "lib/os/sys.bindings", changedLib),
				)
				got, gaps := VerifyDependencyPinInputs(lock, g.RootDir, inputs)
				if len(gaps) != 0 || !reflect.DeepEqual(got, want) {
					t.Fatalf("independent pins = %v, gaps %v; want %v", got, gaps, want)
				}
			})
		}
	}
	t.Run("missing source root", func(t *testing.T) {
		check(t, "missing_prerequisite", []diag.Occurrence{sourceFailure})
	})
	write(t, filepath.Join(sourceRoot, "nested/a.pert"), "source leaf")
	t.Run("complete source tree", func(t *testing.T) {
		check(t, "", nil)
	})
}

func evidenceLockWithoutKey(t *testing.T, original []byte, section, key string) []byte {
	t.Helper()
	var doc, entries map[string]json.RawMessage
	if err := json.Unmarshal(original, &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(doc[section], &entries); err != nil {
		t.Fatal(err)
	}
	delete(entries, key)
	updated, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	doc[section] = updated
	updated, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return updated
}

func TestDependencyPinEvidenceReplacedRoute(t *testing.T) {
	f, leafDir := newIndependentBindingFixture(t)
	original, _ := f.lock(t)
	lock := parseEvidenceLock(t, original)
	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	outcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
	if outcome != "" || len(rows) != 0 || len(gaps) != 0 || len(inputs) != 2 {
		t.Fatalf("rows = %q, %v, input count %d, gaps %v", outcome, rows, len(inputs), gaps)
	}
	if err := os.Rename(leafDir, leafDir+"-old"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leafDir, "os/sys.bindings"), pinBinding("replacement"))
	got, gaps := VerifyDependencyPinInputs(lock, g.RootDir, inputs)
	if len(got) != 0 || !reflect.DeepEqual(gaps, []string{"leaf"}) {
		t.Fatalf("findings from replacement = %v, gaps %v", got, gaps)
	}
}

func assertEvidenceFindings(t *testing.T, lock *plan.Lock, g plan.GraphEvidence, want []diag.Occurrence) {
	t.Helper()
	for range 3 {
		if got := independentPins(t, lock, g); !reflect.DeepEqual(got, want) {
			t.Fatalf("graph and independent pins = %v, want %v", got, want)
		}
	}
}

func evidencePeerMismatch(t *testing.T, lock *plan.Lock, peerDir string) diag.Occurrence {
	t.Helper()
	return expectedPinMismatch(`the dependency "peer" at "vendor/peer"`,
		evidenceTreeDigest(t, "peer", peerDir, "build.plan.json", "src/a.pert", "api.bind"),
		lock.Dependencies["peer"].Digest)
}

func evidenceBindingMismatch(lock *plan.Lock, logical, data string) diag.Occurrence {
	return expectedPinMismatch("the binding file "+quote(logical), plan.FileDigest([]byte(data)), lock.Bindings[logical])
}

func evidenceTreeDigest(t *testing.T, pkg, dir string, files ...string) string {
	t.Helper()
	digests := make(map[string]string, len(files))
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		digests[pkg+"/"+name] = plan.FileDigest(data)
	}
	return plan.TreeDigest(digests)
}

func writeEvidencePlan(t *testing.T, dir, text string) *plan.Plan {
	t.Helper()
	write(t, filepath.Join(dir, "build.plan.json"), text)
	p, ds := plan.Parse(&source.File{Path: "build.plan.json", Bytes: []byte(text)})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	return p
}

func removeEvidenceInput(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}

func independentPins(t *testing.T, lock *plan.Lock, g plan.GraphEvidence) []diag.Occurrence {
	t.Helper()
	outcome, ds, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
	if outcome != "" || len(ds) != 0 || len(gaps) != 0 {
		t.Fatalf("row identity: outcome %q, diagnostics %v, gaps %v", outcome, ds, gaps)
	}
	ds, gaps = VerifyDependencyPinInputs(lock, g.RootDir, inputs)
	if len(gaps) != 0 {
		t.Fatalf("read route gaps: %v", gaps)
	}
	return append(append([]diag.Occurrence(nil), g.Diagnostics...), ds...)
}

func expectedPinMismatch(what, got, pin string) diag.Occurrence {
	return occ("PLAN.0021", what+" has digest "+got+", the lock pins "+pin+" (J17)")
}

func parseEvidenceLock(t *testing.T, bytes []byte) *plan.Lock {
	t.Helper()
	lock, ds := plan.ParseLockForOperation(&source.File{Path: "app/build.lock.json", Bytes: bytes})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	return lock
}
