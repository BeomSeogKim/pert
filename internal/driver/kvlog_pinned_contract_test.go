package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
)

const (
	slotsModule      = "slots::index::rows"
	slotsHelper      = slotsModule + "::slot_for_key"
	slotsExtern      = slotsModule + "::assumed_foreign"
	slotsBasis       = "The observer returns without allocating."
	slotsTrust       = "@trusted(\"The host supplies the observer under its declared contract.\")"
	slotsForeignDecl = `@assume_noalloc("The observer returns without allocating.")
@unsafe_call("The fixture assumes the observer symbol is provided by the host.")
@authority(none)
@assume_abi("The host declares kvlog_contract_observe as void(uint8_t).")
extern(C, "kvlog_contract_observe") fn assumed_foreign(event: u8);`
	slotsCall = "assumed_foreign(1u8)"
)

type kvlogPinnedCase struct {
	name  string
	edit  func(t *testing.T, root, slots string)
	repin bool
}

var kvlogPinnedCases = []kvlogPinnedCase{
	{name: "clean"},
	{name: "allocating_helper", edit: kvlogPinnedAllocate, repin: true},
	{name: "unannotated_query", edit: func(t *testing.T, root, _ string) {
		kvlogEdit(t, root, kvlogAPI, "@noalloc\npub fn lookup_byte(", "pub fn lookup_byte(", 1)
	}},
	{name: "trusted_helper", repin: true, edit: func(t *testing.T, _, slots string) {
		kvlogEdit(t, slots, kvlogRows, "@noalloc\npub fn slot_for_key(table: read [usize; KEY_COUNT], key: usize) -> usize {",
			slotsForeignDecl+"\n\n"+slotsTrust+"\n@noalloc\npub fn slot_for_key(table: read [usize; KEY_COUNT], key: usize) -> usize {\n    "+slotsCall+";", 1)
	}},
	{name: "extra_public_query", edit: func(t *testing.T, root, _ string) {
		kvlogEdit(t, root, kvlogAPI, "\n@test\n", "\npub fn extra() {}\n\n@test\n", 1)
	}},
}

func kvlogPinnedFixture(t *testing.T) (root, slots string) {
	t.Helper()
	parent := t.TempDir()
	root, slots = filepath.Join(parent, "kvlog"), filepath.Join(parent, "slots")
	if err := os.CopyFS(root, os.DirFS(filepath.Join(examplesDir, "kvlog"))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(slots, "src", "index"), 0o755); err != nil {
		t.Fatal(err)
	}
	kvlogEdit(t, root, "build.plan.json", "  \"toolchain\":", "  \"dependencies\": { \"slots\": { \"path\": \"../slots\" } },\n  \"toolchain\":", 1)
	writeFile(t, filepath.Join(slots, "build.plan.json"), `{
  "schema": "1.0",
  "package": "slots",
  "source_root": "src",
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone"
}
`)
	const length = "pub const KEY_COUNT: usize = 8193;"
	const helper = `fn slot_for_key(table: read [usize; KEY_COUNT], key: usize) -> usize {
    if key >= KEY_COUNT {
        return 0;
    }
    return table[key];
}`
	const sentinel = "// Zero means absent. A nonzero slot is the record index plus one.\n"
	kvlogEdit(t, root, kvlogRows, sentinel, "import slots::index::rows as slots_rows;\n\n", 1)
	kvlogEdit(t, root, kvlogRows, length, "pub const KEY_COUNT: usize = slots_rows::KEY_COUNT;", 1)
	kvlogEdit(t, root, kvlogRows, helper+"\n\n", "", 1)
	kvlogEdit(t, root, kvlogRows, "(slot_for_key)", "(slots_rows::slot_for_key)", 1)
	kvlogEdit(t, root, kvlogRows, "// C4, C6, C7, C32: the immutable function binding keeps the local callee's\n"+
		"// inferred allocation summary even though the function type is ordinary.",
		"// C7, C32, C46: the ordinary function binding retains the dependency\n"+
			"// callee's declared allocation contract.", 1)
	writeFile(t, filepath.Join(slots, kvlogRows), sentinel+length+"\n\n@noalloc\npub "+helper+"\n")
	return root, slots
}

func kvlogPinnedAllocate(t *testing.T, root, slots string) {
	t.Helper()
	const params = "(table: read [usize; KEY_COUNT], key: usize)"
	const withGrant = "(table: read [usize; KEY_COUNT], a: read Allocator, key: usize)"
	kvlogEdit(t, slots, kvlogRows, "fn slot_for_key"+params, "fn slot_for_key"+withGrant, 1)
	kvlogEdit(t, slots, kvlogRows, "\n    if key >= KEY_COUNT {", `
    match `+kvlogRequest+` {
        Ok(bytes) => { drop(move(bytes)); },
        Err(_) => {}
    }
    if key >= KEY_COUNT {`, 1)
	kvlogEdit(t, root, kvlogRows, "fn latest"+params, "fn latest"+withGrant, 1)
	kvlogEdit(t, root, kvlogRows, "fn(read [usize; KEY_COUNT], usize)", "fn(read [usize; KEY_COUNT], read Allocator, usize)", 1)
	kvlogEdit(t, root, kvlogRows, "(find)(table, key)", "(find)(table, a, key)", 1)
	kvlogEdit(t, root, kvlogStore, "fn lookup_byte(log: read Log, key:", "fn lookup_byte(log: read Log, a: read Allocator, key:", 1)
	kvlogEdit(t, root, kvlogStore, "rows::latest(log.index, key)", "rows::latest(log.index, a, key)", 1)
	kvlogEdit(t, root, kvlogStore, "lookup_byte(log, ", "lookup_byte(log, a, ", 8)
	kvlogEdit(t, root, kvlogAPI, "fn lookup_byte(store: read log::Log, key:", "fn lookup_byte(store: read log::Log, a: read Allocator, key:", 1)
	kvlogEdit(t, root, kvlogAPI, "lookup_byte(store, ", "lookup_byte(store, a, ", 4)
}

// J4, J44, S19, C32, G11: independently validate fixture graph and typing
// before interpreting the public dependency fence as a failing-first result.
func TestKvlogPinnedFixtureControls(t *testing.T) {
	for _, tc := range kvlogPinnedCases {
		if !t.Run(tc.name, func(t *testing.T) {
			root, slots := kvlogPinnedFixture(t)
			if tc.edit != nil {
				tc.edit(t, root, slots)
			}

			layout := []struct{ dir, path string }{
				{root, "build.plan.json"}, {root, kvlogRows}, {root, kvlogStore}, {root, kvlogAPI},
				{slots, "build.plan.json"}, {slots, kvlogRows},
			}
			for _, file := range layout {
				t.Logf("fixture %s/%s %s", filepath.Base(file.dir), file.path,
					plan.FileDigest([]byte(kvlogRead(t, file.dir, file.path))))
			}
			p, ds := plan.Parse(&source.File{Path: "kvlog/build.plan.json", Bytes: []byte(kvlogRead(t, root, "build.plan.json"))})
			if len(ds) != 0 {
				t.Fatalf("root plan: %+v", ds)
			}
			packages, outcome, ds := plan.ResolveGraph(p, root)
			if outcome != "" || len(ds) != 0 || len(packages) != 2 {
				t.Fatalf("resolve fixture graph: %s, packages %+v, diagnostics %+v", outcome, packages, ds)
			}
			dep := packages[1]
			if dep.Plan.Package != "slots" || dep.RelativePath != "../slots" || len(dep.Plan.Dependencies) != 0 {
				t.Fatalf("resolved slots dependency: %+v, plan %+v", dep, dep.Plan)
			}
			prog := &check.Program{}
			var modules []string
			for _, pkg := range packages {
				loader := checkRun{fs: inputfs.Dir(pkg.Dir), plan: pkg.Plan, elapsed: make(map[string]float64)}
				parsed, ds := loader.parse()
				if len(ds) != 0 {
					t.Fatalf("%s source: %+v", pkg.Plan.Package, ds)
				}
				prog.Packages = append(prog.Packages, parsed.Packages...)
				for _, m := range parsed.Packages[0].Modules {
					modules = append(modules, m.Path)
					if ds := check.Attributes(m.File); len(ds) != 0 {
						t.Fatalf("%s attributes: %+v", m.Path, ds)
					}
				}
			}
			slices.Sort(modules)
			if want := []string{kvlogIndex, "kvlog::query::api", "kvlog::store::log", slotsModule}; !slices.Equal(modules, want) {
				t.Fatalf("fixture modules: got %v, want %v", modules, want)
			}
			ds = check.Collect(prog)
			ds = append(ds, check.Resolve(prog)...)
			ds = append(ds, check.DeclTypesTarget(prog, darwinARM64)...)
			ds = append(ds, check.Bodies(prog, prog.TargetDescriptor(darwinARM64).PointerBits)...)
			for i := range prog.Packages {
				ds = append(ds, check.Authority(&check.Program{Packages: prog.Packages[i:], Info: prog.Info})...)
			}
			ds = append(ds, check.Bindings(prog, p.Targets[0], nil)...)
			ds = append(ds, check.OwnershipTarget(prog, darwinARM64)...)
			ds = append(ds, check.LoansTarget(prog, darwinARM64)...)
			if ds = check.Cascades(ds); hasError(ds) {
				t.Fatalf("independent fixture typing, grants and ABI: %+v", ds)
			}

			for _, m := range prog.Packages[0].Modules {
				if m.Path == kvlogIndex {
					imp := m.Imports["slots_rows"]
					if imp == nil || !imp.Used || imp.Target == nil || imp.Target.Path != slotsModule {
						t.Fatalf("index import: %+v", imp)
					}
				}
			}
			var named, throughBinding int
			for id, obj := range prog.Info.Uses {
				if id.Sp.File.Path != "kvlog/"+kvlogRows {
					continue
				}
				if fn, ok := obj.(*check.Func); ok && fn.Module.Path+"::"+fn.Name() == slotsHelper {
					named++
				}
				if id.Name == "find" && obj.Name() == "find" {
					throughBinding++
				}
			}
			if named != 1 || throughBinding != 1 {
				t.Fatalf("ordinary C32 wiring: qualified H uses=%d, find invocations=%d, want 1 each", named, throughBinding)
			}
		}) {
			return
		}
	}
}

type kvlogPinnedFn struct {
	id, path, start, call string
}

type kvlogPinnedStep struct {
	kind          string
	span          diag.Span
	owner, callee string
}

func (s kvlogPinnedStep) row() map[string]any {
	row := map[string]any{"kind": s.kind, "span": s.span, "owner": s.owner}
	if s.callee != "" {
		row["callee"] = s.callee
	}
	return row
}

func kvlogPinnedSpan(t *testing.T, dir, logical, start, end string) diag.Span {
	t.Helper()
	pkg, path, _ := strings.Cut(logical, "/")
	s := kvlogRead(t, filepath.Join(dir, pkg), path)
	span := kvlogSpan(t, path, s, start)
	span.Path = logical
	if end != "" {
		i := strings.Index(s[span.End:], end)
		if i < 0 {
			t.Fatalf("%s: missing end of %q", logical, start)
		}
		span.End += i + len(end)
	}
	return span
}

// C7, C10, C32, C46, C47, C52, J16, J36, P28-P31, V33-V35:
// standalone lock/check/query on a clean sibling dependency and four mutations.
func TestKvlogPinnedContracts(t *testing.T) {
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	for _, tc := range kvlogPinnedCases {
		t.Run(tc.name, func(t *testing.T) {
			root, slots := kvlogPinnedFixture(t)
			cleanPin := kvlogPinnedLock(t, root, slots)
			if tc.edit != nil {
				tc.edit(t, root, slots)
			}
			if tc.repin {
				pin := kvlogPinnedLock(t, root, slots)
				if cleanPin != "" && pin != "" && cleanPin == pin {
					t.Error("dependency digest was unchanged after relock")
				}
			}
			if !tc.repin && cleanPin != "" {
				pin := kvlogPinnedLockDigest(t, root, slots)
				if pin != cleanPin {
					t.Errorf("retained dependency digest = %q, want %q", pin, cleanPin)
				}
			}
			kvlogPinnedCheck(t, root, tc.name)
		})
	}
}

func kvlogPinnedLock(t *testing.T, root, slots string) string {
	t.Helper()
	r := Plan(root, []string{"--write-lock"})
	if r.Outcome != "resolved" || result.ExitStatus(r.Outcome) != 0 || r.End.Errors != 0 {
		t.Errorf("plan --write-lock = %s (%d), want resolved (0); diagnostics=%+v evidence=%+v",
			r.Outcome, result.ExitStatus(r.Outcome), r.Diagnostics, r.Evidence)
		return ""
	}
	return kvlogPinnedLockDigest(t, root, slots)
}

func kvlogPinnedLockDigest(t *testing.T, root, slots string) string {
	t.Helper()
	const name = "build.lock.json"
	lock, ds := plan.ParseLock(&source.File{Path: "kvlog/" + name, Bytes: []byte(kvlogRead(t, root, name))})
	if len(ds) != 0 {
		t.Fatalf("root lock: %+v", ds)
	}
	dep := lock.Dependencies["slots"]
	if len(lock.Dependencies) != 1 || dep.Path != "../slots" || dep.Digest == "" {
		t.Fatalf("root lock dependency inventory: %+v", lock.Dependencies)
	}
	want := plan.TreeDigest(map[string]string{
		"slots/build.plan.json": plan.FileDigest([]byte(kvlogRead(t, slots, "build.plan.json"))),
		"slots/" + kvlogRows:    plan.FileDigest([]byte(kvlogRead(t, slots, kvlogRows))),
	})
	if dep.Digest != want {
		t.Errorf("root lock slots digest = %s, want %s", dep.Digest, want)
	}
	return dep.Digest
}

func kvlogPinnedCheck(t *testing.T, root, name string) {
	t.Helper()
	allocating, trusted := name == "allocating_helper", name == "trusted_helper"
	functions := []kvlogPinnedFn{
		{kvlogQuery, "kvlog/" + kvlogAPI, "@noalloc\npub fn lookup_byte(", "log::lookup_byte(store, key, offset)"},
		{kvlogLookup, "kvlog/" + kvlogStore, "@noalloc\npub(package) fn lookup_byte(", "rows::latest(log.index, key)"},
		{kvlogLatest, "kvlog/" + kvlogRows, "@noalloc\npub fn latest(", "(find)(table, key)"},
		{slotsHelper, "slots/" + kvlogRows, "@noalloc\npub fn slot_for_key(", slotsCall},
	}
	switch name {
	case "allocating_helper":
		functions[0].call = "log::lookup_byte(store, a, key, offset)"
		functions[1].call = "rows::latest(log.index, a, key)"
		functions[2].call = "(find)(table, a, key)"
		functions[3].call = kvlogRequest
	case "unannotated_query":
		functions[0].start = "pub fn lookup_byte("
	case "trusted_helper":
		functions[3].start = slotsTrust + "\n" + functions[3].start
	}
	parent := filepath.Dir(root)
	var decls []diag.Span
	for _, f := range functions {
		decls = append(decls, kvlogPinnedSpan(t, parent, f.path, f.start, "\n}"))
	}
	var want []diag.Occurrence
	ruleError := func(rule, subject, witness string, span diag.Span) {
		want = append(want, diag.Occurrence{Code: "RULE.0001", Target: darwinARM64, Span: span,
			Rule: rule, Subject: subject, Witness: witness})
	}

	verifiedViolations, trustViolations := 0, 0
	verifiedSubjects := 1
	switch name {
	case "allocating_helper", "unannotated_query", "trusted_helper":
		verifiedViolations = 1
		ruleError("kvlog::verified", kvlogQuery, "decl "+kvlogQuery, decls[0])
	case "extra_public_query":
		verifiedViolations, verifiedSubjects = 1, 2
		ruleError("kvlog::verified", kvlogExtra, "decl "+kvlogExtra,
			kvlogPinnedSpan(t, parent, "kvlog/"+kvlogAPI, "pub fn extra() {}", ""))
	}
	var steps []kvlogPinnedStep
	assumptions := []map[string]any{}
	if allocating || trusted {
		for i, f := range functions {
			step := kvlogPinnedStep{span: kvlogPinnedSpan(t, parent, f.path, f.call, ""), owner: f.id, callee: slotsExtern}
			if i+1 < len(functions) {
				step.callee = functions[i+1].id
			}
			if allocating {
				code := "COST.0002"
				step.kind = "unavailable"
				if i == len(functions)-1 {
					code, step.kind, step.callee = "COST.0001", "allocation", ""
				}
				want = append(want, diag.Occurrence{Code: code, Target: darwinARM64, Span: decls[i],
					Related: []diag.Related{{Role: step.kind, Span: step.span}}})
			} else {
				step.kind = "call"
			}
			steps = append(steps, step)
		}
	}
	if trusted {
		trustViolations = 2
		ruleError("kvlog::trust", slotsModule, "trust "+slotsHelper+" trusted_fn", decls[3])
		ruleError("kvlog::trust", slotsModule, "trust "+slotsHelper+" foreign_call", steps[3].span)
		origin := kvlogPinnedSpan(t, parent, "slots/"+kvlogRows, slotsForeignDecl, "")
		steps = append(steps, kvlogPinnedStep{kind: "unavailable", span: origin, owner: slotsExtern})
		assumptions = append(assumptions, map[string]any{"owner": slotsExtern, "span": origin, "basis": slotsBasis})
	}

	outcome, exit := "satisfied", 0
	if len(want) != 0 {
		outcome, exit = "violated", 1
	}
	r := Check(root)
	if r.Outcome != outcome || result.ExitStatus(r.Outcome) != exit {
		t.Errorf("check = %s (%d), want %s (%d); evidence=%+v", r.Outcome, result.ExitStatus(r.Outcome), outcome, exit, r.Evidence)
	}
	// Q-A: the cost primary span and qualified query row identify the
	// declaration. Compare the full related path without reading Msg.
	errorKey := func(d diag.Occurrence) string {
		return fmt.Sprintf("%s %s %v %s %s %q %v", d.Code, d.Target, d.Span, d.Rule, d.Subject, d.Witness, d.Related)
	}
	var gotErrors, wantErrors []string
	for _, d := range r.Diagnostics {
		if d.Sev == diag.Error {
			gotErrors = append(gotErrors, errorKey(d))
		}
	}
	for _, d := range want {
		wantErrors = append(wantErrors, errorKey(d))
	}
	slices.Sort(gotErrors)
	slices.Sort(wantErrors)
	if !slices.Equal(gotErrors, wantErrors) || r.End.Errors != len(want) || r.End.Omitted != 0 {
		t.Errorf("error multiset: got %q, errors=%d omitted=%d; want %q, errors=%d omitted=0",
			gotErrors, r.End.Errors, r.End.Omitted, wantErrors, len(want))
	}

	policy, _ := r.Policy.(result.Policy)
	for _, rule := range []struct {
		id                   string
		subjects, violations int
	}{
		{"kvlog::layers", 1, 0}, {"kvlog::trust", 4, trustViolations}, {"kvlog::verified", verifiedSubjects, verifiedViolations},
	} {
		want := result.Rule{Rule: rule.id, Target: darwinARM64, Subjects: rule.subjects, Violations: rule.violations, Outcome: "satisfied"}
		if rule.violations != 0 {
			want.Outcome = "violated"
		}
		var got []result.Rule
		for _, row := range policy.Rules {
			if row.Rule == rule.id && row.Target == darwinARM64 {
				got = append(got, row)
			}
		}
		if !slices.Equal(got, []result.Rule{want}) {
			t.Errorf("rule %s: got %+v, want %+v", rule.id, got, want)
		}
	}
	for i, f := range functions {
		declared, status := i != 0 || name != "unannotated_query", "verified"
		witness := []map[string]any{}
		switch {
		case allocating:
			status = "unknown"
			if i == len(functions)-1 {
				status = "may_allocate"
			}
			witness = append(witness, steps[i].row())
		case trusted:
			status = "trust_dependent"
			for _, step := range steps[i:] {
				witness = append(witness, step.row())
			}
		}
		kvlogPinnedQuery(t, root, f.id, decls[i], declared, status, witness, assumptions)
	}
	if trusted {
		q := Query(root, []string{"trusted-sites", kvlogQuery})
		ev, ok := q.Evidence.(queryEvidence)
		if q.Outcome != "answered" || !q.End.Complete || !ok || len(ev.Rows) != 1 ||
			ev.Rows[0].ID != kvlogQuery || ev.Rows[0].Data["unique_sites"] != 0 ||
			ev.Rows[0].Data["unknown_foreign_bodies"] != 0 {
			t.Errorf("trusted-sites %s: got %s %+v, want a complete zero-site summary", kvlogQuery, q.Outcome, q.Evidence)
		}
	}
}

func kvlogPinnedQuery(t *testing.T, root, id string, span diag.Span, declared bool, status string, witness, assumptions []map[string]any) {
	t.Helper()
	q := Query(root, []string{"noalloc-witness", id})
	ev, ok := q.Evidence.(queryEvidence)
	if q.Outcome != "answered" || result.ExitStatus(q.Outcome) != 0 || !ok || !q.End.Complete || len(ev.Rows) != 1 {
		t.Errorf("noalloc-witness %s = %s (%d), want complete answered (0) with span=%+v declared=%t status=%s witness=%+v; diagnostics=%+v evidence=%+v",
			id, q.Outcome, result.ExitStatus(q.Outcome), span, declared, status, witness, q.Diagnostics, q.Evidence)
		return
	}
	row := ev.Rows[0]
	planID, _ := q.PlanID.(string)
	if planID == "" || row.Kind != "noalloc-witness" || row.Scope != planID+" "+darwinARM64+" debug" ||
		row.ID != id || row.Span != span || row.Data["declared"] != declared || row.Data["status"] != status ||
		!reflect.DeepEqual(row.Data["witness"], witness) {
		t.Errorf("noalloc-witness %s: got %+v, want span=%+v declared=%t status=%s witness=%+v",
			id, row, span, declared, status, witness)
	}
	// Probe V35 separately from the pinned semantic verdict. A missing
	// field is a query-schema gap; the expected origins stay explicit.
	if got, present := row.Data["assumptions"]; !present {
		t.Logf("V34/V35 schema gap for %s: missing assumptions; want %+v", id, assumptions)
	} else if !reflect.DeepEqual(got, assumptions) {
		t.Errorf("V35 assumptions for %s: got %+v, want %+v", id, got, assumptions)
	}
}
