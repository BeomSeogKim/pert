package policy

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"pert/internal/facts"
	"pert/internal/source"
	"pert/internal/syntax"
)

type Status int

const (
	Satisfied Status = iota
	Violated
	Indeterminate
)

// Witness is one violating witness (J31-J33).
type Witness struct {
	ID    string        // the J32 canonical SITE text (the stable witness ID)
	Edge  string        // the edge ("imports", ...), "" for a subject witness
	Sites []source.Span // J33 order; empty for a subject witness
}

// Subject is the outcome of a rule for one member of its selector.
type Subject struct {
	ID        string // module or declaration ID
	Uncertain bool   // an uncertain member (P8, P25)
	Status    Status
	Witnesses []Witness // only when Violated; ordered by ID, bytewise
	// Missing is the first unknown the evaluation met (P22, Q8), only when
	// Indeterminate: ["uncertain", selector, subject] for an uncertain
	// member, else ["incomplete", edge, owner] or ["unknown", table, field,
	// rowID] or ["uncertain", selector, subject] from the rule predicate.
	Missing []string
}

// Result is the outcome of one rule on one fact set.
type Result struct {
	Rule      *Rule
	ID        string    // package-qualified rule ID, e.g. "app::layers"
	Empty     bool      // P7: no member at all, uncertain ones included, and the selector is not optional
	NoCertain bool      // P25: possible members but no certain one, and the selector is not optional
	Subjects  []Subject // ordered by subject ID, bytewise
}

// Evaluate evaluates every rule of files (one package's policy files, pkg
// its name) over set. Results are ordered by rule ID.
func Evaluate(pkg string, files []*File, set *facts.Set) []Result {
	e := evaluator{
		selectors:  make(map[string]*Selector),
		members:    make(map[string]map[string]member),
		subjects:   make(map[string][]member),
		edges:      make(map[facts.EdgeKey][]edgeRow),
		incomplete: set.Incomplete,
	}
	e.index(set)

	var rules []*Rule
	for _, f := range files {
		for _, item := range f.Items {
			switch item := item.(type) {
			case *Selector:
				e.selectors[item.ID.Name] = item
			case *Rule:
				rules = append(rules, item)
			}
		}
	}

	var results []Result
	for _, rule := range rules {
		selector := e.selectors[rule.Every.Name]
		selected := e.selectMembers(rule.Every.Name)
		result := Result{
			Rule:      rule,
			ID:        pkg + "::" + rule.ID.Name,
			Empty:     !selector.Optional && len(selected) == 0,
			NoCertain: !selector.Optional && len(selected) > 0,
		}
		for _, m := range selected {
			subject := Subject{ID: m.id, Uncertain: m.uncertain}
			// P25
			value, missing := e.verdict(rule.Must, m, m.row)
			switch {
			case value == isTrue:
				subject.Status = Satisfied
			case value == isFalse && !m.uncertain:
				subject.Status = Violated
				subject.Witnesses = e.witnesses(rule.Must, m)
			default:
				subject.Status = Indeterminate
				// Selection precedes the predicate in evaluation order.
				if m.uncertain {
					missing = []string{"uncertain", rule.Every.Name, m.id}
				}
				subject.Missing = missing
			}
			if !m.uncertain {
				result.NoCertain = false
			}
			result.Subjects = append(result.Subjects, subject)
		}
		slices.SortFunc(result.Subjects, func(a, b Subject) int { return cmp.Compare(a.ID, b.ID) })
		results = append(results, result)
	}
	slices.SortFunc(results, func(a, b Result) int { return cmp.Compare(a.ID, b.ID) })
	return results
}

type truth uint8

// P23: min and max in this order are Kleene conjunction and disjunction.
const (
	isFalse truth = iota
	isUnknown
	isTrue
)

func boolTruth(value bool) truth {
	if value {
		return isTrue
	}
	return isFalse
}

type factRow struct {
	table  string
	id     string // the subject ID, or the J32 ID of an edge row
	fields map[string]string
}

func (r factRow) read(name string) (string, bool) {
	value, ok := r.fields[name]
	if !ok {
		return "", false
	}
	// P15: an enum value outside the schema reads as unknown.
	for _, field := range facts.Tables[r.table] {
		if field.Name == name && field.Kind == facts.Enum {
			return value, slices.Contains(field.Enum, value)
		}
	}
	return value, true
}

// unknownField names the evidence a field that reads as unknown lacks.
func (r factRow) unknownField(name string) []string {
	return []string{"unknown", r.table, name, r.id}
}

func (r factRow) equal(name, want string) (truth, []string) {
	got, known := r.read(name)
	// P6: Call.to has an explicit test for its Unknown alternative.
	if r.table == "Call" && name == "to" && want == "unknown" {
		return boolTruth(!known), nil
	}
	if !known {
		return isUnknown, r.unknownField(name)
	}
	return boolTruth(got == want), nil
}

type member struct {
	id, module string
	row        factRow
	uncertain  bool
}

type evaluator struct {
	selectors  map[string]*Selector
	members    map[string]map[string]member
	subjects   map[string][]member
	edges      map[facts.EdgeKey][]edgeRow
	incomplete map[facts.EdgeKey]bool
}

// selectMembers evaluates each referenced selector once for this fact set (P5, P8).
func (e *evaluator) selectMembers(id string) map[string]member {
	if members, ok := e.members[id]; ok {
		return members
	}

	s := e.selectors[id]
	members := make(map[string]member)
	for _, candidate := range e.subjects[s.Relation.Name] {
		value := e.eval(s.Where, candidate, candidate.row)
		if value != isFalse {
			candidate.uncertain = candidate.uncertain || value == isUnknown
			members[candidate.id] = candidate
		}
	}
	e.members[id] = members
	return members
}

func (e *evaluator) eval(p Pred, subject member, row factRow) truth {
	value, _ := e.verdict(p, subject, row)
	return value
}

// verdict evaluates p and, when the value is unknown, also returns the
// evidence that is missing (P22, Q8): the first unknown in evaluation order
// that the value depends on. An unknown that P23 or P24 absorbs, as in
// `false and unknown`, is not reported.
func (e *evaluator) verdict(p Pred, subject member, row factRow) (truth, []string) {
	switch p := p.(type) {
	case nil, *TruePred:
		return isTrue, nil
	case *ParenPred:
		return e.verdict(p.X, subject, row)
	case *NotPred:
		value, missing := e.verdict(p.X, subject, row)
		switch value {
		case isTrue:
			return isFalse, nil
		case isFalse:
			return isTrue, nil
		default:
			return isUnknown, missing
		}
	case *BinaryPred:
		left, leftMissing := e.verdict(p.X, subject, row)
		if p.Op == "and" {
			if left == isFalse {
				return isFalse, nil
			}
		} else if left == isTrue {
			return isTrue, nil
		}
		right, rightMissing := e.verdict(p.Y, subject, row)
		value := min(left, right)
		if p.Op != "and" {
			value = max(left, right)
		}
		if value != isUnknown {
			return value, nil
		}
		if left == isUnknown {
			return value, leftMissing
		}
		return value, rightMissing
	case *UnderPred:
		module := subject.module
		if p.Field != nil {
			value, known := row.read(p.Field.Name)
			if !known {
				return isUnknown, row.unknownField(p.Field.Name)
			}
			module = value
		}
		// P5: the prefix ends at a whole segment.
		path := predicatePath(p.Path)
		return boolTruth(module == path || strings.HasPrefix(module, path+"::")), nil
	case *EqPred:
		return row.equal(p.Field.Name, predicatePath(p.Value))
	case *InPred:
		value := isFalse
		var missing []string
		for _, v := range p.Values {
			next, nextMissing := row.equal(p.Field.Name, predicatePath(v))
			if next == isUnknown && missing == nil {
				missing = nextMissing
			}
			value = max(value, next)
			if value == isTrue {
				return isTrue, nil
			}
		}
		if value == isFalse {
			missing = nil
		}
		return value, missing
	case *FieldPred:
		return row.equal(p.Field.Name, "true")
	case *InSelectorPred:
		m, ok := e.selectMembers(p.ID.Name)[subject.id]
		if !ok {
			return isFalse, nil
		}
		if m.uncertain {
			return isUnknown, []string{"uncertain", p.ID.Name, subject.id}
		}
		return isTrue, nil
	case *ExistsPred:
		// P24: a true row decides even when the edge set is incomplete.
		key := facts.EdgeKey{Edge: p.Edge.Name, Owner: subject.id}
		value := isFalse
		var missing []string
		if e.incomplete[key] {
			value = isUnknown
			missing = []string{"incomplete", key.Edge, key.Owner}
		}
		for _, edge := range e.edges[key] {
			next, nextMissing := e.verdict(p.P, subject, edge.row)
			if next == isUnknown && missing == nil {
				missing = nextMissing
			}
			value = max(value, next)
			if value == isTrue {
				return isTrue, nil
			}
		}
		if value == isFalse {
			missing = nil
		}
		return value, missing
	default:
		panic("unrecognized policy predicate")
	}
}

func predicatePath(p *syntax.Path) string {
	parts := make([]string, len(p.Segs))
	for i, part := range p.Segs {
		parts[i] = part.Name
	}
	return strings.Join(parts, "::")
}

// edgeIdentity includes all P11 fields except site (J33). The base SITE
// includes owner and any target, index or kind. The other fields distinguish
// rows whose remaining fields are stored separately from that text.
type edgeIdentity struct {
	base        string
	paramType   string
	authority   string
	exposesIO   bool
	declared    bool
	status      string
	assumptions string
}

type edgeRow struct {
	row  factRow
	key  edgeIdentity
	id   string
	site source.Span
}

// index records the edges under the subjects that can traverse them (P12).
func (e *evaluator) index(set *facts.Set) {
	modules := make(map[string]string, len(set.Decls))
	for _, m := range set.Modules {
		row := factRow{"Module", m.ID, map[string]string{"id": m.ID, "path": m.Path}}
		e.subjects["Module"] = append(e.subjects["Module"], member{m.ID, m.ID, row, m.Uncertain})
	}
	for _, d := range set.Decls {
		fields := map[string]string{
			"id": d.ID, "module": d.Module, "kind": d.Kind,
			"visibility": d.Visibility, "exported": strconv.FormatBool(d.Exported),
		}
		if d.HasSignature {
			fields["signature"] = d.Signature
		}
		row := factRow{"Decl", d.ID, fields}
		e.subjects["Decl"] = append(e.subjects["Decl"], member{d.ID, d.Module, row, d.Uncertain})
		modules[d.ID] = d.Module
	}

	for _, r := range set.Imports {
		id := "import " + r.Owner + " -> " + r.To
		row := factRow{"Import", id, map[string]string{"owner": r.Owner, "to": r.To}}
		e.addEdge("imports", r.Owner, edgeRow{row, edgeIdentity{base: id}, id, r.Site})
	}
	for _, r := range set.Calls {
		fields := map[string]string{"owner": r.Owner}
		to := "unknown"
		if r.To != "" {
			fields["to"] = r.To
			to = r.To
		}
		id := "call " + r.Owner + " -> " + to
		row := factRow{"Call", id, fields}
		e.addEdge("calls", r.Owner, edgeRow{row, edgeIdentity{base: id}, id, r.Site})
	}
	for _, r := range set.Params {
		index := strconv.Itoa(r.Index)
		id := "param " + r.Owner + " " + index
		authority := authorityText(r.Authority)
		fields := map[string]string{
			"owner": r.Owner, "index": index, "type": r.Type,
			"authority": authority, "exposes_io": strconv.FormatBool(r.ExposesIO),
		}
		key := edgeIdentity{base: id, paramType: r.Type, authority: authority, exposesIO: r.ExposesIO}
		e.addEdge("params", r.Owner, edgeRow{row: factRow{"Param", id, fields}, key: key, id: id})
	}
	for _, r := range set.Contracts {
		id := "contract " + r.Owner
		fields := map[string]string{
			"owner": r.Owner, "status": r.Status, "declared": strconv.FormatBool(r.Declared),
		}
		key := edgeIdentity{base: id, declared: r.Declared, status: r.Status}
		e.addEdge("contract", r.Owner, edgeRow{row: factRow{"Contract", id, fields}, key: key, id: id})
	}

	trustGroups := make(map[string]map[string]map[string]struct{})
	trustKeys := make([]edgeIdentity, len(set.Trusts))
	for i, r := range set.Trusts {
		base := "trust " + r.Owner + " " + r.Kind
		authority := authorityText(r.Authority)
		trustKeys[i] = edgeIdentity{base: base, authority: authority, assumptions: r.Assumptions}
		if trustGroups[base] == nil {
			trustGroups[base] = make(map[string]map[string]struct{})
		}
		if trustGroups[base][authority] == nil {
			trustGroups[base][authority] = make(map[string]struct{})
		}
		trustGroups[base][authority][r.Assumptions] = struct{}{}
	}
	for i, r := range set.Trusts {
		key := trustKeys[i]
		id := key.base
		// J32-J33: disambiguation considers all edges of this owner and kind.
		authorities := trustGroups[key.base]
		if len(authorities) > 1 {
			id += " " + key.authority
		}
		if len(authorities[key.authority]) > 1 {
			id += " " + quoteAssumptions(key.assumptions)
		}
		fields := map[string]string{
			"owner": r.Owner, "kind": r.Kind, "authority": key.authority, "assumptions": r.Assumptions,
		}
		edge := edgeRow{factRow{"Trust", id, fields}, key, id, r.Site}
		e.addEdge("sites", r.Owner, edge)
		if module, ok := modules[r.Owner]; ok {
			e.addEdge("sites", module, edge)
		}
	}
}

func (e *evaluator) addEdge(edge, owner string, row edgeRow) {
	key := facts.EdgeKey{Edge: edge, Owner: owner}
	e.edges[key] = append(e.edges[key], row)
}

func authorityText(authority []string) string {
	// P11 fact rows already store members in facts.Authorities order.
	return "{" + strings.Join(authority, ", ") + "}"
}

// P26 uses Unicode escapes for every control character, no HTML escapes, and
// literal U+2028 and U+2029. Preserve JSON's escaped backslash as a unit.
var assumptionEscapes = strings.NewReplacer(
	`\\`, `\\`,
	`\b`, `\u0008`, `\t`, `\u0009`, `\n`, `\u000a`, `\f`, `\u000c`, `\r`, `\u000d`,
	"\x7f", `\u007f`, `\u003c`, "<", `\u003e`, ">", `\u0026`, "&",
	`\u2028`, "\u2028", `\u2029`, "\u2029",
)

func quoteAssumptions(assumptions string) string {
	encoded, _ := json.Marshal(assumptions) // Marshaling a string cannot fail.
	return assumptionEscapes.Replace(string(encoded))
}

func withoutParens(p Pred) Pred {
	for paren, ok := p.(*ParenPred); ok; paren, ok = p.(*ParenPred) {
		p = paren.X
	}
	return p
}

func (e *evaluator) witnesses(predicate Pred, subject member) []Witness {
	witnesses := make(map[edgeIdentity]*Witness)
	// J31: flatten only top-level conjunctions, ignoring parentheses.
	var collect func(Pred)
	collect = func(p Pred) {
		p = withoutParens(p)
		if binary, ok := p.(*BinaryPred); ok && binary.Op == "and" {
			collect(binary.X)
			collect(binary.Y)
			return
		}
		if e.eval(p, subject, subject.row) != isFalse {
			return
		}
		if not, ok := p.(*NotPred); ok {
			if exists, ok := withoutParens(not.X).(*ExistsPred); ok {
				key := facts.EdgeKey{Edge: exists.Edge.Name, Owner: subject.id}
				for _, edge := range e.edges[key] {
					if e.eval(exists.P, subject, edge.row) == isTrue {
						w := witnesses[edge.key]
						if w == nil {
							w = &Witness{ID: edge.id, Edge: key.Edge}
							witnesses[edge.key] = w
						}
						if edge.site.File != nil {
							w.Sites = append(w.Sites, edge.site)
						}
					}
				}
				return
			}
		}
		id := strings.ToLower(subject.row.table) + " " + subject.id
		witnesses[edgeIdentity{base: id}] = &Witness{ID: id}
	}
	collect(predicate)

	var sorted []Witness
	for _, w := range witnesses {
		slices.SortFunc(w.Sites, compareSites)
		w.Sites = slices.CompactFunc(w.Sites, func(a, b source.Span) bool {
			return compareSites(a, b) == 0
		})
		sorted = append(sorted, *w)
	}
	slices.SortFunc(sorted, func(a, b Witness) int { return cmp.Compare(a.ID, b.ID) })
	return sorted
}

// compareSites follows J33; end offset breaks ties at the same start.
func compareSites(a, b source.Span) int {
	if order := cmp.Compare(a.File.Path, b.File.Path); order != 0 {
		return order
	}
	if order := cmp.Compare(a.Start, b.Start); order != 0 {
		return order
	}
	return cmp.Compare(a.End, b.End)
}
