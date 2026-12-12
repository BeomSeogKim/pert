package toolchain

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
)

const (
	oracleOther = "os/other.bindings"
	oracleSys   = "os/sys.bindings"
	oracleThird = "third.bindings"
	oracleRoute = "../app/vendor/leaf"
	oracleLock  = "app/build.lock.json"
	oracleSrc   = "code/src"
)

type oracleBinding string

const (
	oracleFresh oracleBinding = "fresh"
	oracleStale oracleBinding = "stale"
	oracleGone  oracleBinding = "absent"
	oracleKind  oracleBinding = "wrong-kind"
)

type pinOracleCell struct {
	name                string
	bindings            map[string]oracleBinding
	useThird            bool
	reverseDeclarations bool
	source              oracleBinding
	shared              oracleBinding
	row                 string
	omit                string
	peerStale           bool
	graphCase           string
	v4                  string
}

// J4, J16–J20, J38, J41, J45–J47 and D6–D8. The named cells set up a model
// of exact entries and lock eligibility before either verification path runs.
func TestDependencyPinOracle(t *testing.T) {
	states := []oracleBinding{oracleFresh, oracleStale, oracleGone, oracleKind}
	for _, order := range []struct{ name, a, b string }{
		{"other-first", oracleOther, oracleSys},
		{"sys-first", oracleSys, oracleOther},
	} {
		for _, a := range states {
			for _, b := range states {
				for _, third := range states[:2] {
					v4 := "missing_prerequisite"
					if a == oracleFresh && b == oracleFresh && third == oracleFresh {
						v4 = ""
					}
					cell := pinOracleCell{
						name:     fmt.Sprintf("%s/A-%s/B-%s/third-%s", order.name, a, b, third),
						bindings: map[string]oracleBinding{order.a: a, order.b: b, oracleThird: third},
						useThird: third != oracleFresh,
						v4:       v4,
					}
					t.Run(cell.name, func(t *testing.T) {
						runPinOracleCell(t, cell)
					})
					if (a == oracleGone || a == oracleKind) && (b == oracleGone || b == oracleKind) {
						cell.name = "reversed-declarations/" + cell.name
						cell.reverseDeclarations = true
						t.Run(cell.name, func(t *testing.T) {
							runPinOracleCell(t, cell)
						})
					}
				}
			}
		}
	}

	for _, cell := range []pinOracleCell{
		{name: "R30-1/source-root-absent", source: oracleGone, v4: "missing_prerequisite"},
		{name: "source-root-wrong-kind", source: oracleKind, v4: "missing_prerequisite"},
		{name: "source-root-and-independent-binding-absent", source: oracleGone, bindings: map[string]oracleBinding{oracleOther: oracleGone, oracleSys: oracleStale}, v4: "missing_prerequisite"},
		{name: "shared-parent-absent", shared: oracleGone, useThird: true, bindings: map[string]oracleBinding{oracleThird: oracleStale}, v4: "missing_prerequisite"},
		{name: "shared-parent-wrong-kind", shared: oracleKind, useThird: true, bindings: map[string]oracleBinding{oracleThird: oracleStale}, v4: "missing_prerequisite"},
		{name: "T246r/row-missing-with-source-root-absent", source: oracleGone, omit: "dependencies", peerStale: true, v4: "invalid_invocation"},
		{name: "T246r/row-different-identity-with-source-root-absent", source: oracleGone, row: "../lib", peerStale: true, v4: "invalid_invocation"},
		{name: "T246r/row-missing-with-complete-source", omit: "dependencies", peerStale: true, v4: "invalid_invocation"},
		{name: "T246r/row-different-identity-with-complete-source", row: "../lib", peerStale: true, v4: "invalid_invocation"},
		{name: "row-path-absent", row: "vendor/absent", peerStale: true, v4: "missing_prerequisite"},
		{name: "row-path-wrong-kind", row: "vendor/file", v4: "missing_prerequisite"},
		{name: "binding-key-absent-with-source-root-absent", source: oracleGone, omit: "bindings", peerStale: true, v4: "invalid_invocation"},
		{name: "binding-key-absent-with-complete-source", omit: "bindings", v4: "invalid_invocation"},
		{name: "missing-leaf-plan-with-established-peer", graphCase: "unread", peerStale: true, v4: "missing_prerequisite"},
		{name: "disputed-leaf-with-established-peer", graphCase: "disputed", peerStale: true, v4: "invalid_invocation"},
		{name: "alternate-written-row", bindings: map[string]oracleBinding{}, row: oracleRoute},
		{name: "restore-original-bytes", graphCase: "restore", bindings: map[string]oracleBinding{}},
	} {
		t.Run(cell.name, func(t *testing.T) {
			runPinOracleCell(t, cell)
		})
	}
}

func runPinOracleCell(t *testing.T, cell pinOracleCell) {
	t.Helper()
	f, leaf := newIndependentBindingFixture(t)
	leafBindings := []string{oracleOther, oracleSys}
	declarations := []string{oracleSys, oracleOther}
	if cell.reverseDeclarations {
		slices.Reverse(declarations)
	}
	if cell.useThird {
		leafBindings = append(leafBindings, oracleThird)
		declarations = append(declarations, oracleThird)
	}
	if cell.useThird || cell.reverseDeclarations {
		text := string(oracleRead(t, leaf, "build.plan.json"))
		const originalBindings = `["os/sys.bindings","os/other.bindings"]`
		if strings.Count(text, originalBindings) != 1 {
			t.Fatal("fixture lacks the original binding declarations")
		}
		written, err := json.Marshal(declarations)
		if err != nil {
			t.Fatal(err)
		}
		text = strings.Replace(text, originalBindings, string(written), 1)
		f.deps["leaf"] = ResolvedDependency{Plan: writeEvidencePlan(t, leaf, text), Path: "vendor/leaf"}
	}
	if cell.useThird {
		write(t, filepath.Join(leaf, oracleThird), pinBinding("third_call"))
	}
	if !slices.Equal(f.deps["leaf"].Plan.Bindings, declarations) {
		t.Fatalf("parsed fixture declarations = %q, want %q", f.deps["leaf"].Plan.Bindings, declarations)
	}
	original, _ := f.lock(t)
	originalLock := parseEvidenceLock(t, original)
	lib := filepath.Join(f.dir, "../lib")
	leafBaseline := oracleTreeFiles(t, leaf, "leaf", leafBindings)
	libBaseline := oracleTreeFiles(t, lib, "lib", []string{oracleSys})
	for _, pkg := range []struct {
		name     string
		files    map[string][]byte
		bindings []string
	}{
		{"leaf", leafBaseline, leafBindings},
		{"lib", libBaseline, []string{oracleSys}},
	} {
		if want := oracleTreeDigest(pkg.files); originalLock.Dependencies[pkg.name].Digest != want {
			t.Fatalf("fixture tree pin for %s = %s, want %s", pkg.name, originalLock.Dependencies[pkg.name].Digest, want)
		}
		for _, path := range pkg.bindings {
			logical := pkg.name + "/" + path
			if want := oracleDigest(pkg.files[logical]); originalLock.Bindings[logical] != want {
				t.Fatalf("fixture binding pin for %s = %s, want %s", logical, originalLock.Bindings[logical], want)
			}
		}
	}

	data := original
	if cell.row != "" {
		data = []byte(strings.Replace(string(data), `"vendor/leaf"`, fmt.Sprintf("%q", cell.row), 1))
	}
	if cell.omit != "" {
		key := "leaf"
		if cell.omit == "bindings" {
			key = "leaf/" + oracleSys
		}
		data = evidenceLockWithoutKey(t, data, cell.omit, key)
	}
	lock := parseEvidenceLock(t, data)
	write(t, filepath.Join(f.dir, "build.lock.json"), string(data))

	var wantGraph, wantInventory, wantRows, wantPins []diag.Occurrence
	wantGraphOutcome, wantRowOutcome := "", ""
	leafTree := cell.source == "" && cell.shared == "" && cell.graphCase != "unread" && cell.graphCase != "disputed" &&
		cell.omit != "dependencies" && (cell.row == "" || cell.row == oracleRoute)
	if cell.source != "" {
		oracleSetEntry(t, leaf, oracleSrc, cell.source, nil, false)
		wantGraph = []diag.Occurrence{oracleFailure(oracleEntryCode(cell.source),
			`Cannot resolve source root "code/src" for dependency "leaf" (J45).`)}
		wantGraphOutcome = "missing_prerequisite"
	}
	if cell.graphCase == "unread" {
		oracleSetEntry(t, leaf, "build.plan.json", oracleGone, nil, true)
		wantGraph = []diag.Occurrence{oracleFailure("PLAN.0020", `Cannot resolve build.plan.json for dependency "leaf" (J45).`)}
		wantGraphOutcome = "missing_prerequisite"
	}
	if cell.graphCase == "disputed" {
		// The transitive route still exists. The root introduces a second exact
		// directory with its own validated plan for the same name.
		duplicate := filepath.Join(f.dir, "vendor/duplicate")
		writeEvidencePlan(t, duplicate, string(leafBaseline["leaf/build.plan.json"]))
		write(t, filepath.Join(duplicate, oracleSrc, "a.pert"), "source duplicate")
		text := string(oracleRead(t, f.dir, "build.plan.json"))
		text = strings.Replace(text, `"lib":{"path":"../lib"}`, `"leaf":{"path":"vendor/duplicate"},"lib":{"path":"../lib"}`, 1)
		f.root = writeEvidencePlan(t, f.dir, text)
		wantGraphOutcome = "invalid_invocation"
		wantGraph = []diag.Occurrence{{Code: "PLAN.0009", Sev: diag.Error,
			Span: diag.Unavailable{Reason: wantGraphOutcome}, Msg: `Package "leaf" names more than one directory (J4).`}}
	}
	switch cell.row {
	case "../lib":
		wantRowOutcome = "invalid_invocation"
		wantRows = []diag.Occurrence{oracleRowFinding(t, data, cell.row, "PLAN.0018",
			`the lock path of dependency "leaf" identifies a different directory (J16)`)}
	case "vendor/absent", "vendor/file":
		code := "PLAN.0020"
		if cell.row == "vendor/file" {
			code = "PLAN.0008"
			write(t, filepath.Join(f.dir, cell.row), "not a directory")
		}
		wantRowOutcome = "missing_prerequisite"
		wantRows = []diag.Occurrence{oracleRowFinding(t, data, cell.row, code,
			`Cannot resolve the lock path of dependency "leaf" (J45).`)}
	}
	switch cell.omit {
	case "bindings":
		wantInventory = []diag.Occurrence{oracleInventoryFinding(t, data, "bindings", `the lock has no binding entry "leaf/os/sys.bindings" (J16)`)}
	case "dependencies":
		wantInventory = []diag.Occurrence{oracleInventoryFinding(t, data, "dependencies", `the lock has no dependency entry "leaf" (J16)`)}
	}

	bindings := cell.bindings
	if bindings == nil {
		bindings = map[string]oracleBinding{oracleSys: oracleStale}
	}
	leafAfter := make(map[string][]byte, len(leafBaseline))
	for logical, data := range leafBaseline {
		leafAfter[logical] = data
	}
	if cell.graphCase == "restore" {
		path := filepath.Join(leaf, oracleSys)
		write(t, path, pinBinding("transient_call"))
		write(t, path, string(leafBaseline["leaf/"+oracleSys]))
	}
	if cell.shared != "" {
		oracleSetEntry(t, leaf, "os", cell.shared, nil, false)
		oracleProveSharedParent(t, leaf, cell.shared)
	}
	var leafPins []diag.Occurrence
	for i, path := range leafBindings {
		state := bindings[path]
		if state == "" || state == oracleFresh {
			continue
		}
		logical := "leaf/" + path
		changed := []byte(pinBinding(fmt.Sprintf("changed_leaf_%d", i)))
		if cell.name == "R30-1/source-root-absent" || (!cell.useThird && path == oracleSys) {
			changed = []byte(pinBinding("changed_call"))
		}
		oracleSetEntry(t, leaf, path, state, changed, true)
		if state == oracleStale {
			leafAfter[logical] = changed
			if cell.graphCase != "unread" && cell.graphCase != "disputed" && !(cell.omit == "bindings" && path == oracleSys) {
				leafPins = append(leafPins, oracleMismatch("the binding file "+fmt.Sprintf("%q", logical), oracleDigest(changed), oracleDigest(leafBaseline[logical])))
			}
		} else {
			wantPins = append(wantPins, oracleAcquisition(path, state))
			leafTree = false
		}
	}
	if leafTree {
		if before, after := oracleTreeDigest(leafBaseline), oracleTreeDigest(leafAfter); before != after {
			wantPins = append(wantPins, oracleMismatch(`the dependency "leaf" at "../app/vendor/leaf"`, after, before))
		}
	}
	wantPins = append(wantPins, leafPins...)
	if cell.peerStale {
		logical := "lib/" + oracleSys
		old := oracleDigest(libBaseline[logical])
		oldTree := oracleTreeDigest(libBaseline)
		libBaseline[logical] = []byte(pinBinding("changed_lib"))
		write(t, filepath.Join(lib, oracleSys), string(libBaseline[logical]))
		wantPins = append(wantPins,
			oracleMismatch(`the dependency "lib" at "../lib"`, oracleTreeDigest(libBaseline), oldTree),
			oracleMismatch(`the binding file "lib/os/sys.bindings"`, oracleDigest(libBaseline[logical]), old))
	}

	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	oracleCompare(t, "graph", g.Diagnostics, wantGraph)
	oracleCompare(t, "graph outcome", g.Outcome, wantGraphOutcome)
	inventory := plan.CheckLockInventory(lock, g)
	oracleCompare(t, "inventory", inventory, wantInventory)
	rowOutcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
	oracleCompare(t, "rows", rows, wantRows)
	oracleCompare(t, "row outcome", rowOutcome, wantRowOutcome)
	oracleCompare(t, "graph route gaps", gaps, []string(nil))
	publicOutcome, publicRows := plan.CheckDependencyLockPaths(lock, g)
	oracleCompare(t, "public rows", publicRows, wantRows)
	oracleCompare(t, "public row outcome", publicOutcome, wantRowOutcome)
	var suppliers []string
	for _, input := range inputs {
		suppliers = append(suppliers, input.Plan.Package)
		if input.Plan.Package == "leaf" {
			oracleCompare(t, "leaf exact route", input.Path, oracleRoute)
			oracleCompare(t, "leaf plan digest", input.PlanDigest, oracleDigest(leafBaseline["leaf/build.plan.json"]))
			oracleCompare(t, "diagnostic declaration order", input.Plan.Bindings, declarations)
			if cell.reverseDeclarations {
				t.Logf("reversed declarations diagnostic=%q plan_digest=%s tree_pin=%s",
					input.Plan.Bindings, input.PlanDigest, originalLock.Dependencies["leaf"].Digest)
			}
			oracleCompare(t, "leaf source premise", input.SourceRootAvailable, cell.source == "")
			oracleCompare(t, "leaf row premise", input.TreeRowVerified, cell.omit != "dependencies" && wantRowOutcome == "")
			info, err := os.Stat(leaf)
			if err != nil {
				t.Fatal(err)
			}
			oracleCompare(t, "leaf J4 identity", os.SameFile(info, input.Identity), true)
		}
	}
	wantSuppliers := []string{"leaf", "lib"}
	if cell.graphCase == "unread" || cell.graphCase == "disputed" {
		wantSuppliers = []string{"lib"}
	}
	oracleCompare(t, "established pin suppliers", suppliers, wantSuppliers)
	pins, readGaps := VerifyDependencyPinInputs(lock, g.RootDir, inputs)
	oracleCompare(t, "read route gaps", readGaps, []string(nil))
	for range 2 {
		repeat, repeatGaps := VerifyDependencyPinInputs(lock, g.RootDir, inputs)
		oracleCompare(t, "fresh repeat order", repeat, pins)
		oracleCompare(t, "fresh repeat gaps", repeatGaps, readGaps)
	}
	oracleComparePins(t, "fresh pins", pins, wantPins, cell.shared)
	oracleCompare(t, "V4", oracleV4(g.Outcome, inventory, rowOutcome, pins), cell.v4)

	// T242 full-root gate. Do not manufacture a complete map using fixture
	// data or pass independent evidence into the single-target verifier.
	packages, pinGaps := g.PinPackages()
	full := g.Outcome == "" && len(g.Diagnostics) == 0 && len(inventory) == 0 &&
		publicOutcome == "" && len(publicRows) == 0 && len(packages) == 3 && len(pinGaps) == 0
	wantFull := wantGraphOutcome == "" && len(wantInventory) == 0 && wantRowOutcome == ""
	oracleCompare(t, "full gate", full, wantFull)
	t.Logf("oracle phases graph=%d inventory=%d rows=%d fresh_pins=%d v4=%q full_gate=%t",
		len(g.Diagnostics), len(inventory), len(rows), len(pins), oracleV4(g.Outcome, inventory, rowOutcome, pins), full)
	if !full {
		return
	}
	deps := make(map[string]ResolvedDependency, len(packages)-1)
	for _, pkg := range packages[1:] {
		deps[pkg.Plan.Package] = ResolvedDependency{Plan: pkg.Plan, Path: pkg.RelativePath}
	}
	oracleCompare(t, "graph pin spelling", deps["leaf"].Path, oracleRoute)
	oracleCompare(t, "full declaration order", deps["leaf"].Plan.Bindings, declarations)
	if cell.reverseDeclarations {
		t.Logf("reversed declarations full=%q", deps["leaf"].Plan.Bindings)
	}
	selected := *f.root
	selected.Targets = f.root.Targets[:1]
	in, fullPins := VerifyTargetWithDependencies(&selected, lock, f.tc, g.RootDir, deps)
	oracleComparePins(t, "full pins", fullPins, wantPins, cell.shared)
	t.Logf("oracle full pins=%d", len(fullPins))
	for range 2 {
		repeat, repeatPins := VerifyTargetWithDependencies(&selected, lock, f.tc, g.RootDir, deps)
		oracleCompare(t, "full repeat order", repeatPins, fullPins)
		oracleCompare(t, "full repeat inputs", repeat, in)
	}
	if len(wantPins) != 0 {
		oracleCompare(t, "blocked target inputs", in, TargetInputs{})
		if !leafTree {
			// The writer accepts a complete graph view and returns a single
			// error, with no candidate bytes, on failed tree acquisition.
			writers, writerGaps := g.WriterPackages()
			if len(writers) != 3 || len(writerGaps) != 0 {
				t.Fatalf("writer gate = %v, gaps %v", writers, writerGaps)
			}
			writerDeps := make(map[string]ResolvedDependency, len(writers)-1)
			for _, pkg := range writers[1:] {
				writerDeps[pkg.Plan.Package] = ResolvedDependency{Plan: pkg.Plan, Path: pkg.RelativePath}
			}
			candidate, err := WriteLockWithDependencies(f.root, f.tc, g.RootDir, writerDeps)
			oracleCompare(t, "writer returned error", err != nil, true)
			oracleCompare(t, "writer candidate", candidate, []byte(nil))
			oracleCompare(t, "existing lock bytes", oracleRead(t, f.dir, "build.lock.json"), data)
			t.Log("oracle writer checked")
		}
		return
	}
	signatures := []string{"app_call", "leaf_call", "lib_call", "other_call", "platform_call"}
	got := make([]string, 0, len(in.Signatures))
	for name, sig := range in.Signatures {
		oracleCompare(t, "signature", sig.Symbol, name)
		got = append(got, name)
	}
	sort.Strings(got)
	oracleCompare(t, "target", in.Descriptor.ID, pinTarget)
	oracleCompare(t, "target binding error", in.BindingError, nil)
	oracleCompare(t, "target signatures", got, signatures)
}

// A route proved during traversal no longer authorizes reads after a
// replacement. The gap has a name and no diagnostic or assigned V4 outcome.
func TestDependencyPinOracleRouteReplacement(t *testing.T) {
	f, leaf := newIndependentBindingFixture(t)
	raw, _ := f.lock(t)
	lock := parseEvidenceLock(t, raw)
	g := plan.ResolveGraphEvidence(f.root, f.dir, plan.GraphPins)
	oracleCompare(t, "graph", g.Diagnostics, []diag.Occurrence(nil))
	oracleCompare(t, "inventory", plan.CheckLockInventory(lock, g), []diag.Occurrence(nil))
	outcome, rows, inputs, gaps := plan.CheckDependencyPinInputs(lock, g)
	oracleCompare(t, "row outcome", outcome, "")
	oracleCompare(t, "rows", rows, []diag.Occurrence(nil))
	oracleCompare(t, "graph route gaps", gaps, []string(nil))
	if err := os.Rename(leaf, leaf+"-original"); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(leaf, oracleSys), pinBinding("replacement_call"))
	pins, gaps := VerifyDependencyPinInputs(lock, g.RootDir, inputs)
	oracleCompare(t, "replacement pins", pins, []diag.Occurrence(nil))
	oracleCompare(t, "replacement gaps", gaps, []string{"leaf"})
	t.Logf("oracle route replacement pins=%d gaps=%q", len(pins), gaps)
}

func oracleSetEntry(t *testing.T, dir, path string, state oracleBinding, contents []byte, wantFile bool) {
	t.Helper()
	entry := filepath.Join(dir, path)
	removeEvidenceInput(t, entry)
	switch state {
	case oracleStale:
		write(t, entry, string(contents))
	case oracleKind:
		if wantFile {
			if err := os.Mkdir(entry, 0755); err != nil {
				t.Fatal(err)
			}
		} else {
			write(t, entry, "wrong kind")
		}
	}
}

func oracleRead(t *testing.T, dir, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The fixture has exactly one nested .pert per dependency and deliberately
// includes files outside J19. List its complete expected J19 file set here.
func oracleTreeFiles(t *testing.T, dir, pkg string, bindings []string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	for _, path := range append([]string{"build.plan.json", "code/src/nested/a.pert"}, bindings...) {
		files[pkg+"/"+path] = oracleRead(t, dir, path)
	}
	return files
}

func oracleDigest(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func oracleTreeDigest(files map[string][]byte) string {
	lines := make([]string, 0, len(files))
	for path, data := range files {
		lines = append(lines, fmt.Sprintf("file %s %s\n", oracleDigest(data), path))
	}
	sort.Strings(lines)
	return oracleDigest([]byte(strings.Join(lines, "")))
}

func oracleFailure(code, message string) diag.Occurrence {
	return diag.Occurrence{Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: "missing_prerequisite"}, Msg: message}
}

func oracleMismatch(what, digest, pinned string) diag.Occurrence {
	return oracleFailure("PLAN.0021", what+" has digest "+digest+", the lock pins "+pinned+" (J17)")
}

func oracleEntryCode(state oracleBinding) string {
	if state == oracleKind {
		return "PLAN.0008"
	}
	return "PLAN.0020"
}

func oracleAcquisition(path string, state oracleBinding) diag.Occurrence {
	reason := "file does not exist"
	if state == oracleKind {
		reason = "breaks the constraints on a path"
	}
	return oracleFailure(oracleEntryCode(state),
		fmt.Sprintf(`the dependency "leaf" at %q cannot be digested: binding %q: open %s: %s (J38, J45)`,
			oracleRoute, "leaf/"+path, path, reason))
}

// The directory listing proves the failed exact entry. The helper reports a
// requested binding path and does not expose the first failed component.
func oracleProveSharedParent(t *testing.T, leaf string, state oracleBinding) {
	t.Helper()
	entries, err := os.ReadDir(leaf)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "os" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if state != oracleKind || !info.Mode().IsRegular() {
			t.Fatalf("shared entry leaf/os: got %s, want %s", info.Mode(), state)
		}
		return
	}
	if state != oracleGone {
		t.Fatalf("shared entry leaf/os is absent, want %s", state)
	}
}

func oracleComparePins(t *testing.T, phase string, got, want []diag.Occurrence, shared oracleBinding) {
	t.Helper()
	if shared != "" {
		var requests []string
		var independent []diag.Occurrence
		other := oracleAcquisition(oracleOther, shared)
		sys := oracleAcquisition(oracleSys, shared)
		for _, finding := range got {
			switch {
			case reflect.DeepEqual(finding, other):
				requests = append(requests, "leaf/"+oracleOther)
			case reflect.DeepEqual(finding, sys):
				requests = append(requests, "leaf/"+oracleSys)
			default:
				independent = append(independent, finding)
			}
		}
		if len(requests) == 0 {
			t.Errorf("%s: no %s finding for the proved shared failure at leaf/os", phase, oracleEntryCode(shared))
		}
		t.Logf("shared observation phase=%q failed_component=%q code=%s count=%d requested=%q",
			phase, "leaf/os", oracleEntryCode(shared), len(requests), requests)
		got = independent
	}
	missing, extra := oracleOccurrenceDelta(got, want)
	if len(missing) != 0 || len(extra) != 0 {
		t.Errorf("%s mismatch\n got: %#v\nwant: %#v\nmissing: %#v\nextra: %#v", phase, got, want, missing, extra)
	}
}

// Match complete occurrences one at a time so duplicates consume separate
// expectations. Raw repeat comparisons stay ordered at the call sites.
func oracleOccurrenceDelta(got, want []diag.Occurrence) (missing, extra []diag.Occurrence) {
	missing = slices.Clone(want)
	for _, finding := range got {
		index := slices.IndexFunc(missing, func(expected diag.Occurrence) bool {
			return reflect.DeepEqual(finding, expected)
		})
		if index < 0 {
			extra = append(extra, finding)
			continue
		}
		missing = slices.Delete(missing, index, index+1)
	}
	return missing, extra
}

func oracleRowFinding(t *testing.T, lock []byte, row, code, msg string) diag.Occurrence {
	t.Helper()
	leaf := bytes.Index(lock, []byte(`"leaf":`))
	value := fmt.Sprintf("%q", row)
	if leaf < 0 {
		t.Fatal("fixture lacks leaf row")
	}
	at := bytes.Index(lock[leaf:], []byte(value))
	if at < 0 {
		t.Fatalf("fixture lacks leaf row path %s", value)
	}
	start := leaf + at
	return oracleLockFinding(lock, code, msg, start, len(value))
}

func oracleInventoryFinding(t *testing.T, lock []byte, section, msg string) diag.Occurrence {
	t.Helper()
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(lock, &doc); err != nil {
		t.Fatal(err)
	}
	value := doc[section]
	start := bytes.Index(lock, value)
	if len(value) == 0 || start < 0 {
		t.Fatalf("fixture lacks lock section %s", section)
	}
	return oracleLockFinding(lock, "PLAN.0018", msg, start, len(value))
}

func oracleLockFinding(lock []byte, code, msg string, start, length int) diag.Occurrence {
	line := 1 + bytes.Count(lock[:start], []byte("\n"))
	column := start - bytes.LastIndexByte(lock[:start], '\n')
	return diag.Occurrence{Code: code, Sev: diag.Error, Msg: msg,
		At:   fmt.Sprintf("%s:%d:%d", oracleLock, line, column),
		Span: diag.Span{Path: oracleLock, Start: start, End: start + length}}
}

// V4 composition for the observations exposed by these helper calls.
func oracleV4(graph string, inventory []diag.Occurrence, rows string, pins []diag.Occurrence) string {
	if graph == "invalid_invocation" || len(inventory) != 0 || rows == "invalid_invocation" {
		return "invalid_invocation"
	}
	if graph == "missing_prerequisite" || rows == "missing_prerequisite" || len(pins) != 0 {
		return "missing_prerequisite"
	}
	return ""
}

func oracleCompare(t *testing.T, phase string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s mismatch\n got: %#v\nwant: %#v", phase, got, want)
	}
}
