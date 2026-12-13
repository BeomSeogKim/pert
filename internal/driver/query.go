package driver

import (
	"slices"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/inputfs"
	"pert/internal/lex"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
)

// queryKinds are the query kinds of D19, in its order.
var queryKinds = []string{
	"symbol-at", "definition", "references", "callers", "type-at", "callee-at",
	"view-loans", "releases", "trusted-sites", "test-ids", "facts",
	"noalloc-witness", "trap-witness", "parameter-authority", "std", "ir", "asm",
}

// queryRow is one V24 row. ID and Span hold a value or a diag.Unavailable.
type queryRow struct {
	Kind  string         `json:"kind"`
	ID    any            `json:"id"`
	Span  any            `json:"span"`
	Scope string         `json:"scope"`
	Data  map[string]any `json:"data"`
}

// queryEvidence holds the V19 evidence of a query result.
type queryEvidence struct {
	Rows    []queryRow      `json:"rows"`
	Failure *result.Failure `json:"failure,omitempty"`
}

// querySelector is the D18 selector: an exact declaration or module ID
// (D23), or a logical path (G25) with its source digest and byte offset.
type querySelector struct {
	id                 string
	path, digest       string
	offset             int
	position, explicit bool
}

// Query runs pert query on the package whose build.plan.json is in dir:
// `query KIND [--config C] [--target T] [SELECTOR]` (D18).
func Query(dir string, args []string) *result.Result {
	kind, config, target, sel, ok := parseQueryArgs(args)
	if !ok {
		r := result.New("query", args, "invalid_invocation")
		r.Outcome = "invalid_invocation"
		r.Evidence = queryEvidence{Rows: []queryRow{}}
		r.End.Complete = false
		recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation",
			"Expected query KIND [--config debug|release] [--target T]. Use an ID or a qualified name, or --path P --digest D --offset N for a position. The test-ids kind takes no selector."))
		return r
	}

	c := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool),
	}
	outcome, findings := c.run()
	reason := "stage_not_reached"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("query", args, reason)
	r.Configuration = config
	r.Outcome = outcome
	c.populateResult(r)
	evidence := queryEvidence{Rows: []queryRow{}}
	targets := c.targets()
	for _, t := range targets {
		stageReason := reason
		if c.missingPins[t] {
			stageReason = "missing_prerequisite"
		} else if c.toolchainID != "" && !c.missingSource {
			stageReason = "stage_not_reached"
		}
		r.Targets = append(r.Targets, targetResult(t, c.failed[t], c.checked[t], stageReason))
	}

	// V4: the first three rows apply to query as to every command.
	switch outcome {
	case "internal_failure":
		evidence.Failure = &result.Failure{
			Stage: "dependencies", Fingerprint: "dependencies-unsupported",
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: replayInvocation("query", args),
		}
	case "invalid_invocation", "missing_prerequisite":
	default:
		if target == "" && len(targets) == 1 {
			target = targets[0]
		}
		if !slices.Contains(targets, target) {
			r.Outcome = "invalid_invocation"
			findings = append(findings, inputError("TOOL.0001", "invalid_invocation",
				"Name one declared target of the plan with --target.")...)
			break
		}
		q := queryRun{c: &c, kind: kind, target: target, config: config, sel: sel, args: args}
		planID, _ := r.PlanID.(string)
		q.scope = planID + " " + target + " " + config
		var complete bool
		r.Outcome, evidence.Rows, complete, findings = q.answer(findings)
		r.End.Complete = r.End.Complete && complete
		evidence.Failure = q.failure
		if q.emit != nil {
			i := slices.Index(targets, target)
			t := r.Targets[i].(result.Target)
			t.Stages.Emit = *q.emit
			r.Targets[i] = t
		}
	}
	if r.Outcome != "answered" {
		r.End.Complete = false
	}
	r.Evidence = evidence
	recordDiagnostics(r, targets, findings)
	return r
}

func parseQueryArgs(args []string) (kind, config, target string, sel querySelector, ok bool) {
	if len(args) == 0 || !slices.Contains(queryKinds, args[0]) {
		return
	}
	kind, config = args[0], "debug" // C16, owner proposal Q-E.
	var havePath, haveDigest, haveOffset bool
	seen := make(map[string]bool)
	for i := 1; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			if sel.explicit {
				return
			}
			sel.id, sel.explicit = a, true
			continue
		}
		if seen[a] || i+1 == len(args) {
			return
		}
		seen[a] = true
		i++
		v := args[i]
		switch a {
		case "--config":
			if v != "debug" && v != "release" {
				return
			}
			config = v
		case "--target":
			target = v
		case "--path":
			sel.path, havePath = v, true
		case "--digest":
			sel.digest, haveDigest = v, true
		case "--offset":
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return
			}
			sel.offset, haveOffset = n, true
		default:
			return
		}
	}
	sel.position = havePath || haveDigest || haveOffset
	if sel.position && (!havePath || !haveDigest || !haveOffset || sel.explicit) {
		return
	}
	// X29, D18: test-ids enumerates a plan and takes no selector; every
	// other kind takes exactly one.
	if (kind == "test-ids") == (sel.explicit || sel.position) {
		return
	}
	// D18, D25, V4: validate selector forms before resolving prerequisites.
	switch kind {
	case "symbol-at", "callee-at", "type-at":
		if !sel.position {
			return
		}
	case "std", "ir", "asm", "trap-witness":
		if sel.position || !isQualifiedQueryName(sel.id) {
			return
		}
	}
	return kind, config, target, sel, true
}

// D18, D23, C15: both a qualified name and a function identity have at
// least two S2 identifiers separated by "::".
func isQualifiedQueryName(name string) bool {
	parts := strings.Split(name, "::")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if !lex.IsIdent(part) {
			return false
		}
	}
	return true
}

type queryRun struct {
	c       *checkRun
	kind    string
	target  string
	config  string
	scope   string
	sel     querySelector
	set     *facts.Set
	args    []string
	emit    *result.Stage
	failure *result.Failure
}

func (q *queryRun) program() *check.Program { return q.c.programFor(q.target) }

// answer returns the V4 outcome, the rows, whether the collection is known
// to be whole (D20, D21), and the findings extended by any selector error.
func (q *queryRun) answer(findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	if q.kind == "test-ids" {
		// X29: discovery enumerates the X9 set without emitting or running
		// test code. It does not require a native runner.
		rows := []queryRow{}
		complete := q.program() != nil && q.c.format != "unavailable"
		if complete {
			for _, tc := range discoverTests(q.c.plan, q.program()) {
				var span any = unavailable("not_observable")
				if tc.fn != nil {
					span = diag.FromSource(tc.fn.Name.Sp)
				}
				rows = append(rows, q.row(tc.id, span, map[string]any{"kind": tc.kind}))
			}
		}
		return "answered", rows, complete, findings
	}
	if q.kind == "std" {
		return q.standardLibrary(findings)
	}
	// V4: a stale selector is an invalid invocation before any lookup.
	if q.sel.position && q.program() != nil {
		if stale := q.staleSelector(); stale != "" {
			return "invalid_invocation", []queryRow{}, false,
				append(findings, inputError("TOOL.0002", "invalid_invocation", stale)...)
		}
	}
	if !q.c.checked[q.target] || q.program() == nil || q.program().Info == nil {
		// V36: a loaded program without format evidence failed to parse.
		if (q.kind == "trap-witness" || q.kind == "noalloc-witness") &&
			q.program() != nil && q.c.format == "unavailable" {
			return q.unavailable("source_does_not_parse", findings)
		}
		return q.unavailable("stage_not_reached", findings)
	}
	switch q.kind {
	case "type-at":
		return q.typeAt(findings)
	case "ir", "asm":
		return q.functionArtifact(findings)
	case "symbol-at", "definition", "callers", "callee-at", "facts",
		"noalloc-witness", "parameter-authority", "trusted-sites", "releases":
	case "references", "view-loans":
		if q.sel.position {
			return q.unavailable("not_observable", findings)
		}
	}
	q.set = check.Facts(q.program(), q.target)

	if q.kind == "trap-witness" {
		return q.trapWitness(findings)
	}
	if q.kind == "callee-at" {
		outcome, rows := q.calleeAt()
		return outcome, rows, outcome == "answered", findings
	}
	id := q.sel.id
	var at check.Object
	if q.sel.position {
		ident, obj := q.identAt()
		at = obj
		if ident == nil {
			return "absent", []queryRow{}, true, findings
		}
		var ok bool
		if id, ok = objectID(obj); !ok {
			// D23 gives locals, parameters and built-in names no ID; a
			// field or variant has one, but the facts hold no member rows.
			return q.unavailable("not_observable", findings)
		}
		if q.kind == "symbol-at" {
			return "answered", []queryRow{q.row(id, diag.FromSource(ident.Sp), map[string]any{"name": ident.Name})}, true, findings
		}
	}
	if q.kind == "trusted-sites" {
		return q.trustedSitesAnswer(id, at, findings)
	}
	mod, decl := q.lookup(id)
	if mod == nil && decl == nil {
		if (q.kind == "references" || q.kind == "view-loans") && q.hasMember(id) {
			return q.unavailable("not_observable", findings)
		}
		// D18, D21: resolve the exact subject before collecting its rows.
		return "absent", []queryRow{}, true, findings
	}
	switch q.kind {
	case "definition":
		if decl != nil {
			return "answered", []queryRow{q.declRow(*decl)}, true, findings
		}
		return "answered", []queryRow{q.moduleRow(*mod)}, true, findings
	case "facts":
		rows, complete := q.facts(id, mod != nil)
		return "answered", rows, complete, findings
	case "callers":
		rows, complete := q.callers(id)
		return "answered", rows, complete, findings
	case "parameter-authority":
		rows := []queryRow{}
		for _, p := range q.set.Params {
			if p.Owner == id {
				rows = append(rows, q.paramRow(p))
			}
		}
		return "answered", rows, !q.set.Incomplete[facts.EdgeKey{Edge: "params", Owner: id}], findings
	case "releases":
		if decl == nil || decl.Kind != "fn" {
			return "absent", []queryRow{}, true, findings
		}
		if q.set.Incomplete[facts.EdgeKey{Edge: "calls", Owner: id}] {
			return q.unavailable("stage_not_reached", findings)
		}
		return "answered", q.releaseRows(*decl), true, findings
	case "noalloc-witness":
		if decl == nil || (decl.Kind != "fn" && decl.Kind != "extern_fn") {
			return "absent", []queryRow{}, true, findings
		}
		// D28, V36: a failed declaration check blocks its allocation analysis.
		if q.set.Incomplete[facts.EdgeKey{Edge: "contract", Owner: id}] {
			return q.unavailable("stage_not_reached", findings)
		}
		return q.noallocWitness(*decl, findings)
	}
	return q.unavailable("not_observable", findings)
}

// D25–D27, V36: ordinary-view function definitions are selectable even
// without trap analysis. The selected function's completeness is independent
// of errors in other declarations.
func (q *queryRun) trapWitness(findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	id := q.sel.id
	var selected *facts.Decl
	for i := range q.set.Decls {
		decl := &q.set.Decls[i]
		if decl.ID != id || decl.Kind != "fn" {
			continue
		}
		if selected != nil {
			return "invalid_invocation", []queryRow{}, false, append(findings,
				inputError("TOOL.0003", "invalid_invocation", "More than one ordinary function definition has the selected declaration ID.")...)
		}
		selected = decl
	}
	if selected == nil {
		return "absent", []queryRow{}, true, findings
	}
	if q.set.Incomplete[facts.EdgeKey{Edge: "calls", Owner: id}] ||
		q.program().FunctionHasBlockedPremise(q.target, selected.Span) {
		return q.unavailable("stage_not_reached", findings)
	}
	return q.unavailable("not_observable", findings)
}

// O26, C11, C14: report source-origin sites and their static count.
func (q *queryRun) releaseRows(d facts.Decl) []queryRow {
	rows := []queryRow{}
	implicit := 0
	for _, release := range q.set.Releases {
		if release.Owner != d.ID {
			continue
		}
		data := map[string]any{"type": release.Type, "implicit": !release.Explicit}
		if release.Binding != "" {
			data["binding"] = release.Binding
		}
		rows = append(rows, q.row(d.ID, diag.FromSource(release.Site), data))
		if !release.Explicit {
			implicit++
		}
	}
	return append(rows, q.row(d.ID, diag.FromSource(d.Span), map[string]any{
		"implicit_release_sites": implicit, "evidence_class": "static_estimate",
	}))
}

func (q *queryRun) unavailable(reason string, findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	// D21, V4: an incomplete collection is still an answer.
	switch q.kind {
	case "references", "callers", "view-loans", "releases", "trusted-sites", "facts", "parameter-authority":
		return "answered", []queryRow{}, false, findings
	}
	u := unavailable(reason)
	return "unavailable", []queryRow{{Kind: q.kind, ID: u, Span: u, Scope: q.scope, Data: map[string]any{}}}, false, findings
}

func (q *queryRun) row(id any, span any, data map[string]any) queryRow {
	return queryRow{Kind: q.kind, ID: id, Span: span, Scope: q.scope, Data: data}
}

// D18, G25: a position names one module's current snapshot and a byte inside it.
func (q *queryRun) staleSelector() string {
	m := q.module()
	switch {
	case m == nil:
		return "No module of the plan has the logical path " + q.sel.path + "."
	case plan.FileDigest(m.Src.Bytes) != q.sel.digest:
		return "The source digest of " + q.sel.path + " is not " + q.sel.digest + "."
	case q.sel.offset >= len(m.Src.Bytes):
		return "The offset lies outside " + q.sel.path + "."
	}
	return ""
}

func (q *queryRun) module() *check.Module {
	for _, pkg := range q.program().Packages {
		for _, m := range pkg.Modules {
			if m.Src.Path == q.sel.path {
				return m
			}
		}
	}
	return nil
}

// identAt returns the innermost declaring or using identifier that holds
// the selected byte, and the object it denotes.
func (q *queryRun) identAt() (*syntax.Ident, check.Object) {
	var best *syntax.Ident
	var obj check.Object
	for _, names := range []map[*syntax.Ident]check.Object{q.program().Info.Defs, q.program().Info.Uses} {
		for ident, o := range names {
			sp := ident.Sp
			if sp.File == nil || sp.File.Path != q.sel.path || q.sel.offset < sp.Start || q.sel.offset >= sp.End {
				continue
			}
			if best == nil || sp.End-sp.Start < best.Sp.End-best.Sp.Start {
				best, obj = ident, o
			}
		}
	}
	return best, obj
}

// objectID is the D23 ID of a module-level declaration or a module. Fields
// and variants have D23 IDs too, but no fact row describes them.
func objectID(obj check.Object) (string, bool) {
	switch o := obj.(type) {
	case *check.Func:
		return o.Module.Path + "::" + o.Name(), true
	case *check.Const:
		return o.Module.Path + "::" + o.Name(), true
	case *check.TypeObj:
		return o.Module.Path + "::" + o.Name(), true
	case *check.ModuleObj:
		if o.Module != nil {
			return o.Module.Path, true
		}
	}
	return "", false
}

func (q *queryRun) lookup(id string) (*facts.Module, *facts.Decl) {
	for i := range q.set.Decls {
		if q.set.Decls[i].ID == id {
			return nil, &q.set.Decls[i]
		}
	}
	for i := range q.set.Modules {
		if q.set.Modules[i].ID == id {
			return &q.set.Modules[i], nil
		}
	}
	return nil, nil
}

// D23, F5: fields and variants have selector IDs but no declaration rows.
func (q *queryRun) hasMember(id string) bool {
	owner, member, ok := strings.Cut(id, ".")
	if !ok {
		return false
	}
	for _, obj := range q.program().Info.Defs {
		typ, ok := obj.(*check.TypeObj)
		if !ok || typ.Named.Obj.ID() != owner {
			continue
		}
		switch decl := typ.Named.Obj.Decl.(type) {
		case *syntax.StructDecl:
			if slices.ContainsFunc(decl.Fields, func(field *syntax.Field) bool { return field.Name.Name == member }) {
				return true
			}
		case *syntax.EnumDecl:
			if slices.ContainsFunc(decl.Variants, func(variant *syntax.Variant) bool { return variant.Name.Name == member }) {
				return true
			}
		}
	}
	return false
}

// incomplete lists the P24 edge sets of an owner that are incomplete.
func (q *queryRun) incomplete(owner string) []string {
	var edges []string
	for key := range q.set.Incomplete {
		if key.Owner == owner {
			edges = append(edges, key.Edge)
		}
	}
	slices.Sort(edges)
	return edges
}

// The data of a fact row uses the field names of the P11 table, with the
// table name and, for D21, the owner's incomplete edge sets.
func (q *queryRun) moduleRow(m facts.Module) queryRow {
	data := map[string]any{"table": "Module", "id": m.ID, "path": m.Path}
	if edges := q.incomplete(m.ID); len(edges) != 0 {
		data["incomplete"] = edges
	}
	return q.row(m.ID, unavailable("not_observable"), data)
}

func (q *queryRun) declRow(d facts.Decl) queryRow {
	var signature any = d.Signature
	if !d.HasSignature {
		signature = unavailable("not_observable")
	}
	data := map[string]any{
		"table": "Decl", "id": d.ID, "module": d.Module, "kind": d.Kind,
		"visibility": d.Visibility, "exported": d.Exported, "signature": signature,
	}
	if edges := q.incomplete(d.ID); len(edges) != 0 {
		data["incomplete"] = edges
	}
	return q.row(d.ID, diag.FromSource(d.Span), data)
}

func authoritySet(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

func (q *queryRun) paramRow(p facts.Param) queryRow {
	return q.row(p.Owner, unavailable("not_observable"), map[string]any{
		"table": "Param", "owner": p.Owner, "index": p.Index, "type": p.Type,
		"authority": authoritySet(p.Authority), "exposes_io": p.ExposesIO,
	})
}

func callTo(c facts.Call) string {
	if c.To == "" {
		return "Unknown" // P11, P27
	}
	return c.To
}

func (q *queryRun) callRow(c facts.Call) queryRow {
	site := diag.FromSource(c.Site)
	return q.row(c.Owner, site, map[string]any{"table": "Call", "owner": c.Owner, "to": callTo(c), "site": site})
}

// facts returns every fact row owned by a declaration or, for a module,
// its Module row, its Decl rows and its Import rows, in the table order
// of P11 and the order of check.Facts within a table.
func (q *queryRun) facts(id string, module bool) ([]queryRow, bool) {
	rows := []queryRow{}
	complete := len(q.incomplete(id)) == 0
	if module {
		for _, m := range q.set.Modules {
			if m.ID == id {
				rows = append(rows, q.moduleRow(m))
			}
		}
		for _, d := range q.set.Decls {
			if d.Module == id {
				rows = append(rows, q.declRow(d))
			}
		}
		for _, i := range q.set.Imports {
			if i.Owner == id {
				site := diag.FromSource(i.Site)
				rows = append(rows, q.row(i.Owner, site, map[string]any{"table": "Import", "owner": i.Owner, "to": i.To, "site": site}))
			}
		}
		return rows, complete
	}
	for _, d := range q.set.Decls {
		if d.ID == id {
			rows = append(rows, q.declRow(d))
		}
	}
	for _, p := range q.set.Params {
		if p.Owner == id {
			rows = append(rows, q.paramRow(p))
		}
	}
	for _, c := range q.set.Calls {
		if c.Owner == id {
			rows = append(rows, q.callRow(c))
		}
	}
	for _, c := range q.set.Contracts {
		if c.Owner == id {
			rows = append(rows, q.row(c.Owner, unavailable("not_observable"), map[string]any{
				"table": "Contract", "owner": c.Owner, "declared": c.Declared, "status": c.Status,
			}))
		}
	}
	for _, t := range q.set.Trusts {
		if t.Owner == id {
			site := diag.FromSource(t.Site)
			rows = append(rows, q.row(t.Owner, site, map[string]any{
				"table": "Trust", "site": site, "owner": t.Owner, "kind": t.Kind,
				"authority": authoritySet(t.Authority), "assumptions": t.Assumptions,
			}))
		}
	}
	return rows, complete
}

// callers lists the direct calls to a declaration. D20: an indirect call
// (to Unknown) is no caller; each is listed as its own row whose to is
// Unknown, and it or an incomplete calls edge set leaves the result
// incomplete.
func (q *queryRun) callers(id string) ([]queryRow, bool) {
	rows := []queryRow{}
	complete := true
	for _, c := range q.set.Calls {
		if c.To == id {
			rows = append(rows, q.callRow(c))
		}
	}
	for _, c := range q.set.Calls {
		if c.To == "" {
			rows = append(rows, q.callRow(c))
			complete = false
		}
	}
	for key := range q.set.Incomplete {
		if key.Edge == "calls" {
			complete = false
		}
	}
	return rows, complete
}

// calleeAt returns the innermost call site that holds the selected byte.
func (q *queryRun) calleeAt() (string, []queryRow) {
	var best *facts.Call
	for i := range q.set.Calls {
		c := &q.set.Calls[i]
		s := c.Site
		if s.File == nil || s.File.Path != q.sel.path || q.sel.offset < s.Start || q.sel.offset >= s.End {
			continue
		}
		if best == nil || s.End-s.Start < best.Site.End-best.Site.Start {
			best = c
		}
	}
	switch {
	case best == nil:
		return "absent", []queryRow{}
	case best.To == "":
		// D21: the callee of an indirect call is not known.
		u := unavailable("not_observable")
		return "unavailable", []queryRow{q.row(u, diag.FromSource(best.Site), map[string]any{
			"table": "Call", "owner": best.Owner, "to": callTo(*best), "site": diag.FromSource(best.Site),
		})}
	}
	site := diag.FromSource(best.Site)
	return "answered", []queryRow{q.row(best.To, site, map[string]any{
		"table": "Call", "owner": best.Owner, "to": best.To, "site": site,
	})}
}

// noallocWitness renders the P13 status, selected C47 witness and ordered
// C52 assumptions for the queried target (V34, V35).
func (q *queryRun) noallocWitness(d facts.Decl, findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	results, _ := check.NoallocTarget(q.program(), q.target)
	for _, res := range results {
		if res.Func.Module.Path+"::"+res.Func.Name() != d.ID {
			continue
		}
		witness := []map[string]any{}
		for _, step := range res.Witness {
			w := map[string]any{"kind": step.Kind, "span": diag.FromSource(step.Span), "owner": step.Owner}
			if step.Callee != "" {
				w["callee"] = step.Callee
			}
			witness = append(witness, w)
		}
		assumptions := make([]map[string]any, 0, len(res.Assumptions))
		for _, origin := range res.Assumptions {
			assumptions = append(assumptions, map[string]any{
				"owner": origin.Owner, "span": diag.FromSource(origin.Span), "basis": origin.Basis,
			})
		}
		return "answered", []queryRow{q.row(d.ID, diag.FromSource(d.Span), map[string]any{
			"declared": res.Declared, "status": res.Status, "witness": witness, "assumptions": assumptions,
		})}, true, findings
	}
	return "absent", []queryRow{}, true, findings
}
