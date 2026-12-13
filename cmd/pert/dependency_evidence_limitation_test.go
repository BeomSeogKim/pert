package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

type dependencyEvidenceFixtures struct {
	Blobs []string
	Trees []struct {
		Dirs  []string
		Files []struct {
			Path string
			Blob int
			Mode *os.FileMode
		}
	}
}

type dependencyEvidenceDiagnostic struct {
	Code, Severity, Target string
	Span                   json.RawMessage
	Role                   string
	Operands               json.RawMessage
}

type dependencyEvidenceCase struct {
	Card, Case, Operation string
	Argv                  []string
	Fixture               int
	Lock, Written         *int
	Expected              []int
	Outcome               string
	Exit                  int
	Target, Stage, Reason string
	Complete              bool
	Rows                  int
	Claims                *int
	MissingBinding        string `json:"missing_binding"`
}

func (c dependencyEvidenceCase) name() string {
	return c.Card + "/" + c.Case + "/" + c.Operation
}

type dependencyEvidenceDifference struct {
	Case                int
	Projection          string
	Missing, Unexpected []int
}

type dependencyEvidenceWire struct {
	code, severity, target, span string
}

type dependencyEvidenceStage struct {
	Outcome, Reason string
	Artifact        struct{ Unavailable string }
}

// J4, J16–J20, J36–J38, J41, J45–J46, D6–D8, V4: preserve exact
// dependency evidence exceptions at the CLI and prove operands from the inputs.
func TestCLIDependencyEvidenceLimitations(t *testing.T) {
	var fixtures dependencyEvidenceFixtures
	var oracle struct {
		Diagnostics []dependencyEvidenceDiagnostic
		Cases       []dependencyEvidenceCase
		Differences []dependencyEvidenceDifference
		Claims      [][]dependencyEvidenceClaim
	}
	readDependencyEvidence(t, "fixtures.json", &fixtures)
	readDependencyEvidence(t, "projections.json", &oracle)

	known := make(map[int]map[string]dependencyEvidenceDifference)
	projectionCounts := make(map[string]int)
	affected := make(map[int]bool)
	for _, difference := range oracle.Differences {
		if difference.Case < 0 || difference.Case >= len(oracle.Cases) {
			t.Fatalf("known difference references invalid case %d", difference.Case)
		}
		c := oracle.Cases[difference.Case]
		name := c.name()
		switch difference.Projection {
		case "B-22", "J17/J37/D6":
			affected[difference.Case] = true
		case "J38/D6":
			if c.Card != "R32" || !strings.HasPrefix(c.Operation, "creation-") || c.MissingBinding == "" ||
				len(difference.Missing) != 1 || len(difference.Unexpected) != 0 {
				t.Fatalf("%s: J38/D6 exception must identify one missing creation acquisition", name)
			}
			row := oracle.Diagnostics[difference.Missing[0]]
			if row.Code != "PLAN.0020" || row.Role != "acquire "+c.MissingBinding {
				t.Fatalf("%s: J38/D6 exception does not match the proved missing binding %s", name, c.MissingBinding)
			}
		default:
			t.Fatalf("%s: unknown projection %q", name, difference.Projection)
		}
		if known[difference.Case] == nil {
			known[difference.Case] = make(map[string]dependencyEvidenceDifference)
		}
		if _, duplicate := known[difference.Case][difference.Projection]; duplicate {
			t.Fatalf("%s: duplicate known difference for %s", name, difference.Projection)
		}
		if len(difference.Missing)+len(difference.Unexpected) == 0 {
			t.Fatalf("%s: empty known difference for %s", name, difference.Projection)
		}
		known[difference.Case][difference.Projection] = difference
		projectionCounts[difference.Projection]++
	}

	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}
	names := make(map[string]bool)
	executed := 0
	for index, c := range oracle.Cases {
		name := c.name()
		if names[name] {
			t.Fatalf("duplicate case %s", name)
		}
		names[name] = true
		t.Run(name, func(t *testing.T) {
			executed++
			var claims []dependencyEvidenceClaim
			if c.Claims != nil {
				claims = oracle.Claims[*c.Claims]
			}
			dependencyEvidenceRun(t, bin, c, fixtures, oracle.Diagnostics, known[index], claims)
			if !t.Failed() {
				delete(known, index)
			}
		})
	}
	for _, index := range slices.Sorted(maps.Keys(known)) {
		t.Errorf("%s: unconsumed known projections %v", oracle.Cases[index].name(), slices.Sorted(maps.Keys(known[index])))
	}
	if want := (map[string]int{"B-22": 224, "J17/J37/D6": 205, "J38/D6": 16}); !maps.Equal(projectionCounts, want) || len(affected) != 296 {
		t.Errorf("projection coverage = %v on %d affected cases, want %v and 296 approved cases", projectionCounts, len(affected), want)
	}
	if executed != 337 || len(names) != 337 {
		t.Errorf("command coverage = %d executed of %d, want 337", executed, len(names))
	}
}

func readDependencyEvidence(t *testing.T, name string, dst any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "dependency-evidence", name))
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func dependencyEvidenceRun(t *testing.T, bin string, c dependencyEvidenceCase, fixtures dependencyEvidenceFixtures,
	catalog []dependencyEvidenceDiagnostic, projections map[string]dependencyEvidenceDifference,
	claims []dependencyEvidenceClaim,
) {
	t.Helper()
	root := t.TempDir()
	tree := fixtures.Trees[c.Fixture]
	for _, dir := range tree.Dirs {
		if err := os.MkdirAll(dependencyEvidencePath(t, root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range tree.Files {
		path := dependencyEvidencePath(t, root, file.Path)
		cliWrite(t, path, fixtures.Blobs[file.Blob])
		if file.Mode != nil {
			if err := os.Chmod(path, *file.Mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	app := filepath.Join(root, "app")
	lock := filepath.Join(app, "build.lock.json")
	var prior string
	if c.Lock != nil {
		prior = fixtures.Blobs[*c.Lock]
		cliWrite(t, lock, prior)
	}

	proof := newDependencyEvidenceProof(t, root)
	proof.checkClaims(t, claims)
	if c.MissingBinding != "" {
		proof.checkMissingBinding(t, c.MissingBinding)
	}
	nominal := make(map[int]int)
	var conflictNames []string
	for _, index := range c.Expected {
		row := catalog[index]
		proof.checkOperand(t, row.Code, row.Role, row.Operands, false)
		if row.Code == "PLAN.0009" {
			if name, ok := strings.CutPrefix(row.Role, "conflict "); ok {
				conflictNames = append(conflictNames, name)
			}
		}
		nominal[index]++
	}
	var claimNames []string
	for _, claim := range claims {
		claimNames = append(claimNames, claim.Package)
	}
	slices.Sort(conflictNames)
	slices.Sort(claimNames)
	if !slices.Equal(conflictNames, claimNames) {
		t.Fatalf("normative conflicts %v do not match paired claim evidence %v", conflictNames, claimNames)
	}
	frozen := maps.Clone(nominal)
	for _, projection := range slices.Sorted(maps.Keys(projections)) {
		difference := projections[projection]
		for _, index := range difference.Missing {
			if nominal[index] == 0 || frozen[index] == 0 {
				t.Fatalf("%s: cannot consume missing %s", projection, catalog[index].Role)
			}
			frozen[index]--
			if frozen[index] == 0 {
				delete(frozen, index)
			}
		}
		for _, index := range difference.Unexpected {
			row := catalog[index]
			if nominal[index] != 0 {
				t.Fatalf("%s: unexpected %s is part of the normative oracle", projection, row.Role)
			}
			proof.checkOperand(t, row.Code, row.Role, row.Operands, true)
			frozen[index]++
		}
	}

	// Q-A: fold by structured occurrence after checking role arithmetic on the
	// fixture. Four substitutions of a solo binding pin have identical wire shape.
	nominalWire := dependencyEvidenceProject(t, nominal, catalog)
	frozenWire := dependencyEvidenceProject(t, frozen, catalog)
	if len(projections) != 0 && maps.Equal(nominalWire, frozenWire) {
		t.Fatal("known differences have no observable structured delta")
	}
	if c.Card == "T266s" && strings.Contains(c.Case, "/direct/present/solo/api.bind") &&
		(c.Operation == "verification" || c.Operation == "query") {
		dependencyEvidenceSoloSubstitution(t, projections, catalog, nominalWire, frozenWire)
	}

	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(root, "tc"))
	t.Chdir(app)
	if len(c.Argv) < 2 || c.Argv[len(c.Argv)-1] != "--json" {
		t.Fatalf("expected exact JSON CLI arguments, got %v", c.Argv)
	}
	output := cliProcess(t, bin, c.Argv, c.Exit)
	envelope := cliJSON(t, output, c.Argv[:len(c.Argv)-1], c.Outcome)
	dependencyEvidenceLifecycle(t, c, envelope)
	got := dependencyEvidenceObserve(t, envelope["diagnostics"], prior)
	if !maps.Equal(frozenWire, got) {
		if len(projections) != 0 && maps.Equal(nominalWire, got) {
			t.Error("unexpected success: all known structured differences disappeared")
		}
		missing, unexpected := dependencyEvidenceDelta(frozenWire, got)
		t.Errorf("structured diagnostic delta differs: missing %v; unexpected %v", missing, unexpected)
	}

	wantLock := c.Lock
	if c.Written != nil {
		wantLock = c.Written
	}
	saved, err := os.ReadFile(lock)
	if wantLock == nil {
		if !os.IsNotExist(err) {
			t.Errorf("lock should be absent, read %d bytes, err %v", len(saved), err)
		}
	} else if err != nil || string(saved) != fixtures.Blobs[*wantLock] {
		t.Errorf("lock differs from expected saved bytes: %v", err)
	}
}

func dependencyEvidencePath(t *testing.T, root, path string) string {
	t.Helper()
	if !filepath.IsLocal(path) {
		t.Fatalf("fixture path is not local: %q", path)
	}
	return filepath.Join(root, path)
}

func dependencyEvidenceCompact(t *testing.T, value json.RawMessage) string {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, value); err != nil {
		t.Fatalf("invalid diagnostic span: %v", err)
	}
	return compact.String()
}

func dependencyEvidenceProject(t *testing.T, rows map[int]int, catalog []dependencyEvidenceDiagnostic) map[dependencyEvidenceWire]int {
	t.Helper()
	wire := make(map[dependencyEvidenceWire]int)
	for index, count := range rows {
		row := catalog[index]
		key := dependencyEvidenceWire{row.Code, row.Severity, row.Target, dependencyEvidenceCompact(t, row.Span)}
		wire[key] += count
	}
	return wire
}

func dependencyEvidenceObserve(t *testing.T, raw json.RawMessage, prior string) map[dependencyEvidenceWire]int {
	t.Helper()
	var diagnostics []map[string]json.RawMessage
	cliDecode(t, raw, &diagnostics)
	wire := make(map[dependencyEvidenceWire]int)
	for _, fields := range diagnostics {
		var code, severity, target string
		cliDecode(t, fields["code"], &code)
		cliDecode(t, fields["sev"], &severity)
		cliDecode(t, fields["target"], &target)
		span := dependencyEvidenceCompact(t, fields["span"])
		for name := range fields {
			switch name {
			case "id", "msg", "code", "sev", "target", "span", "at":
			default:
				t.Errorf("new structured diagnostic field %q for %s: %s", name, code, fields[name])
			}
		}
		if len(fields["id"]) == 0 || len(fields["msg"]) == 0 {
			t.Errorf("%s lacks occurrence ID or message", code)
		}
		dependencyEvidenceDisplayLocation(t, fields["at"], span, prior)
		wire[dependencyEvidenceWire{code, severity, target, span}]++
	}
	return wire
}

// D3, D13: the selected fixtures with locations point into the saved lock.
func dependencyEvidenceDisplayLocation(t *testing.T, at json.RawMessage, span, prior string) {
	t.Helper()
	if !strings.HasPrefix(span, "[") {
		if len(at) != 0 {
			t.Errorf("unavailable span %s has display location %s", span, at)
		}
		return
	}
	var parts []json.RawMessage
	cliDecode(t, json.RawMessage(span), &parts)
	if len(parts) != 3 {
		t.Fatalf("malformed diagnostic span %s", span)
	}
	var path string
	var start, end int
	cliDecode(t, parts[0], &path)
	cliDecode(t, parts[1], &start)
	cliDecode(t, parts[2], &end)
	if !strings.HasSuffix(path, "/build.lock.json") || start < 0 || end < start || end > len(prior) {
		t.Fatalf("span %s lies outside the saved lock (%d bytes)", span, len(prior))
	}
	prefix := prior[:start]
	line := strings.Count(prefix, "\n") + 1
	column := utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:]) + 1
	cliEqual(t, "diagnostic display location", at, fmt.Sprintf("%s:%d:%d", path, line, column))
}

func dependencyEvidenceDelta(want, got map[dependencyEvidenceWire]int) (missing, unexpected []string) {
	for row, count := range want {
		if delta := count - got[row]; delta > 0 {
			missing = append(missing, fmt.Sprintf("%d × %s %s %s %s", delta, row.code, row.severity, row.target, row.span))
		}
	}
	for row, count := range got {
		if delta := count - want[row]; delta > 0 {
			unexpected = append(unexpected, fmt.Sprintf("%d × %s %s %s %s", delta, row.code, row.severity, row.target, row.span))
		}
	}
	slices.Sort(missing)
	slices.Sort(unexpected)
	return missing, unexpected
}

func dependencyEvidenceSoloSubstitution(t *testing.T, projections map[string]dependencyEvidenceDifference,
	catalog []dependencyEvidenceDiagnostic, nominal, frozen map[dependencyEvidenceWire]int,
) {
	t.Helper()
	b22, independent := projections["B-22"], projections["J17/J37/D6"]
	if len(b22.Missing) != 2 || len(b22.Unexpected) != 2 || len(independent.Missing) != 5 || len(independent.Unexpected) != 0 {
		t.Fatal("solo substitution needs seven missing and two unexpected role observations")
	}
	found := false
	for _, index := range b22.Unexpected {
		row := catalog[index]
		if row.Code == "PLAN.0021" && row.Role == "binding solo/api.bind" {
			found = true
		}
	}
	if !found {
		t.Fatal("solo substitution needs the ineligible binding comparison")
	}
	count := func(a, b map[dependencyEvidenceWire]int) int {
		total := 0
		for row, n := range a {
			total += max(0, n-b[row])
		}
		return total
	}
	if missing, unexpected := count(nominal, frozen), count(frozen, nominal); missing != 6 || unexpected != 1 {
		t.Fatalf("solo structured delta = %d missing, %d unexpected, want 6 and 1", missing, unexpected)
	}
}

func dependencyEvidenceLifecycle(t *testing.T, c dependencyEvidenceCase, envelope map[string]json.RawMessage) {
	t.Helper()
	if c.Argv[0] == "plan" {
		cliEqual(t, "configuration", envelope["configuration"], map[string]string{"unavailable": "not_requested"})
	} else {
		cliEqual(t, "configuration", envelope["configuration"], "debug")
	}
	var targets []struct {
		Target string
		Stages map[string]dependencyEvidenceStage
	}
	cliDecode(t, envelope["targets"], &targets)
	if len(targets) != 1 || targets[0].Target != c.Target {
		t.Fatalf("targets = %v, want only %s", targets, c.Target)
	}
	stages := targets[0].Stages
	if len(stages) != 4 {
		t.Errorf("expected four stages, got %v", stages)
	}
	wantStage := func(outcome, reason, artifact string) dependencyEvidenceStage {
		return dependencyEvidenceStage{Outcome: outcome, Reason: reason, Artifact: struct{ Unavailable string }{artifact}}
	}
	artifact := c.Reason
	switch c.Stage {
	case "ok":
		artifact = "not_observable"
	case "not_requested":
		artifact = "not_requested"
	}
	if want := wantStage(c.Stage, c.Reason, artifact); stages["check"] != want {
		t.Errorf("check stage = %+v, want %+v", stages["check"], want)
	}
	later := wantStage("not_requested", "", "not_requested")
	if c.Stage == "unavailable" {
		later = wantStage("unavailable", "stage_not_reached", "stage_not_reached")
	}
	for _, name := range []string{"emit", "link", "exec"} {
		if stages[name] != later {
			t.Errorf("%s stage = %+v, want %+v", name, stages[name], later)
		}
	}
	var diagnostics []struct {
		Severity string `json:"sev"`
	}
	var end struct {
		Complete                 bool
		Errors, Reports, Omitted int
	}
	cliDecode(t, envelope["diagnostics"], &diagnostics)
	cliDecode(t, envelope["end"], &end)
	errors := 0
	for _, row := range diagnostics {
		if row.Severity == "error" {
			errors++
		}
	}
	if end.Complete != c.Complete || end.Errors != errors || end.Reports != len(diagnostics)-errors || end.Omitted != 0 {
		t.Errorf("end = %+v, want complete=%t and all %d errors and %d reports shown",
			end, c.Complete, errors, len(diagnostics)-errors)
	}
	if c.Argv[0] == "query" {
		var evidence struct {
			Rows []struct {
				Kind, ID string
				Span     json.RawMessage
			}
		}
		cliDecode(t, envelope["evidence"], &evidence)
		if len(evidence.Rows) != c.Rows {
			t.Fatalf("query rows = %d, want %d", len(evidence.Rows), c.Rows)
		}
		if len(evidence.Rows) == 1 {
			row := evidence.Rows[0]
			if row.Kind != "definition" || row.ID != c.Argv[2] {
				t.Errorf("definition control row = %+v, want %s", row, c.Argv[2])
			}
			cliEqual(t, "definition control span", row.Span, []any{"leaf/src/lib.pert", 0, 34})
		}
	}
}
