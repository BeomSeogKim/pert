package policy

import (
	"cmp"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/lit"
	"pert/internal/source"
)

// TargetResults is the evaluation of one declared target.
type TargetResults struct {
	Target  string
	Set     *facts.Set
	Results []Result
}

// Exempted is one witness that a valid exemption covers (V17).
type Exempted struct {
	Target    string
	Rule      string // package-qualified
	Witness   string
	Exemption *Exemption
	Sites     []source.Span
}

// Diagnose returns the RULE occurrences of every target (Target set, ID
// left empty: the driver assigns V15 IDs) and the exempted witnesses.
// files are the package's policy files, already checked (policy.Check).
func Diagnose(pkg string, files []*File, targets []TargetResults) ([]diag.Occurrence, []Exempted) {
	// J34: resolve an exemption against all violating witnesses before
	// deciding whether to emit or cover a witness on any one target.
	var occurrences []diag.Occurrence
	var exempted []Exempted
	rules, selectors, exemptions := diagnosticDeclarations(pkg, files)
	matches := make(map[ruleSite]siteMatch)
	diagnoses := make([]targetDiagnosis, len(targets))
	for i, target := range targets {
		diagnoses[i] = diagnoseTarget(target, selectors, matches)
	}
	coverage, exemptionErrors := resolveExemptions(pkg, rules, exemptions, matches)
	for i, target := range targets {
		result := diagnoses[i]
		result.other = append(result.other, exemptionErrors...)
		slices.SortStableFunc(result.other, compareDiagnosticOffsets)
		for _, o := range result.other {
			o.Target = target.Target
			occurrences = append(occurrences, o)
		}
		// P9, Q10: RULE.0001 follows the non-witness diagnostics.
		slices.SortStableFunc(result.witnesses, compareWitnessOccurrences)
		for _, w := range result.witnesses {
			rule := w.occurrence.Rule
			if e := coverage[ruleWitness{rule, w.identity}]; e != nil {
				exempted = append(exempted, Exempted{target.Target, rule, w.occurrence.Witness, e, w.sites})
				continue
			}
			w.occurrence.Target = target.Target
			occurrences = append(occurrences, w.occurrence)
		}
	}
	return occurrences, exempted
}

type ruleSite struct{ rule, site string }

type ruleWitness struct {
	rule     string
	identity edgeIdentity
}

type siteMatch struct {
	identity  edgeIdentity
	nameable  bool
	ambiguous bool
}

type witnessOccurrence struct {
	occurrence diag.Occurrence
	identity   edgeIdentity
	sites      []source.Span
}

type targetDiagnosis struct {
	other     []diag.Occurrence
	witnesses []witnessOccurrence
}

// diagnoseTarget reads the evaluator's results (P20, P22, P25, Q7, Q8).
func diagnoseTarget(target TargetResults, selectors map[string]*Selector, matches map[ruleSite]siteMatch) targetDiagnosis {
	var out targetDiagnosis
	index := indexDiagnosticFacts(target.Set)
	for _, result := range target.Results {
		if result.Empty {
			o := diag.At("RULE.0007", diag.Error, result.Rule.Sp, "The rule's nonoptional selector has no subjects.")
			o.Rule = result.ID
			out.other = append(out.other, o)
		}
		if result.NoCertain {
			o := diag.At("RULE.0002", diag.Error, result.Rule.Sp, "The rule's nonoptional selector has no certain subjects.")
			o.Rule = result.ID
			o.Fact = []string{"uncertain", result.Rule.Every.Name}
			out.other = append(out.other, o)
		}
		for _, subject := range result.Subjects {
			switch subject.Status {
			case Indeterminate:
				selector := selectors[result.Rule.Every.Name]
				span, reason := index.subjectSpan(subject.ID, selector.Relation.Name == "Module")
				o := ruleOccurrence("RULE.0002", span, reason, "The rule outcome is indeterminate for this subject.")
				o.Rule, o.Subject, o.Fact = result.ID, subject.ID, subject.Missing
				out.other = append(out.other, o)
			case Violated:
				for _, witness := range subject.Witnesses {
					w := index.violation(result, subject.ID, witness)
					out.witnesses = append(out.witnesses, w)
					recordSiteMatch(matches, result.ID, witness.ID, w.identity)
				}
			}
		}
	}
	return out
}

type diagnosticFacts struct {
	decls map[string]source.Span
	edges map[string]edgeRow
}

// indexDiagnosticFacts reuses the evaluator's J32 IDs and P11 field values.
func indexDiagnosticFacts(set *facts.Set) diagnosticFacts {
	index := diagnosticFacts{
		decls: make(map[string]source.Span, len(set.Decls)),
		edges: make(map[string]edgeRow),
	}
	for _, decl := range set.Decls {
		index.decls[decl.ID] = decl.Span
	}
	e := evaluator{
		subjects: make(map[string][]member),
		edges:    make(map[facts.EdgeKey][]edgeRow),
	}
	e.index(set)
	for _, rows := range e.edges {
		for _, edge := range rows {
			if old, exists := index.edges[edge.id]; exists && old.key != edge.key {
				// A J32 ID must determine one row (J33). No fact can be
				// recovered from this ID if it names conflicting rows.
				index.edges[edge.id] = edgeRow{}
			} else {
				index.edges[edge.id] = edge
			}
		}
	}
	return index
}

func (f diagnosticFacts) subjectSpan(id string, module bool) (source.Span, string) {
	if module {
		return source.Span{}, "module"
	}
	return f.decls[id], "decl"
}

// violation constructs a P20, Q7 occurrence from its J31 witness.
func (f diagnosticFacts) violation(result Result, subject string, witness Witness) witnessOccurrence {
	var span source.Span
	var fact []string
	reason := "site"
	identity := edgeIdentity{base: witness.ID}
	switch {
	case witness.Edge == "":
		kind, _, _ := strings.Cut(witness.ID, " ")
		span, reason = f.subjectSpan(subject, kind == "module")
		fact = []string{kind, subject}
	default:
		if len(witness.Sites) > 0 {
			span = witness.Sites[0]
		}
		if edge := f.edges[witness.ID]; edge.row.table != "" {
			identity = edge.key
			fact = edgeFact(witness.Edge, edge.row)
		}
	}
	o := ruleOccurrence("RULE.0001", span, reason, "The project rule is violated.")
	o.Rule, o.Subject, o.Witness = result.ID, subject, witness.ID
	o.Fact = fact
	ruleSpan := diag.FromSource(result.Rule.Sp)
	o.RuleSpan = &ruleSpan
	o.Because = lit.Text(result.Rule.Because.Text)
	if result.Rule.Repair != nil {
		o.Repair = lit.Text(result.Rule.Repair.Text)
	}
	o.Exempt = "no"
	if result.Rule.Exemptible {
		o.Exempt = "exemptible"
	}
	for i := 1; i < len(witness.Sites); i++ {
		o.Related = append(o.Related, diag.Related{Role: "site", Span: diag.FromSource(witness.Sites[i])})
	}
	return witnessOccurrence{o, identity, witness.Sites}
}

func edgeFact(edge string, row factRow) []string {
	fact := []string{edge}
	for _, field := range facts.Tables[row.table] {
		if field.Kind == facts.Site {
			continue
		}
		value, known := row.read(field.Name)
		if !known {
			value = "unknown"
		}
		fact = append(fact, value)
	}
	return fact
}

func ruleOccurrence(code string, span source.Span, reason, msg string) diag.Occurrence {
	if span.File == nil {
		return diag.Occurrence{Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: reason}, Msg: msg}
	}
	return diag.At(code, diag.Error, span, msg)
}

// recordSiteMatch strips the J32 assumption suffix for ambiguity detection.
// The J33 identity retains the assumptions even when a target has only one
// such edge and its witness ID has no suffix.
func recordSiteMatch(matches map[ruleSite]siteMatch, rule, witness string, identity edgeIdentity) {
	site := witness
	if strings.HasPrefix(witness, "trust ") {
		site = strings.TrimSuffix(witness, " "+quoteAssumptions(identity.assumptions))
	}
	key := ruleSite{rule, site}
	match, exists := matches[key]
	if !exists {
		match.identity = identity
	}
	match.nameable = match.nameable || site == witness
	match.ambiguous = match.ambiguous || match.identity != identity
	matches[key] = match
}

func diagnosticDeclarations(pkg string, files []*File) (map[string]*Rule, map[string]*Selector, []*Exemption) {
	rules := make(map[string]*Rule)
	selectors := make(map[string]*Selector)
	var exemptions []*Exemption
	for _, file := range files {
		if file == nil {
			continue
		}
		for _, item := range file.Items {
			switch item := item.(type) {
			case *Rule:
				rules[pkg+"::"+item.ID.Name] = item
			case *Selector:
				selectors[item.ID.Name] = item
			case *Exemption:
				exemptions = append(exemptions, item)
			}
		}
	}
	return rules, selectors, exemptions
}

// resolveExemptions checks SITE statements in file and item order
// (P17, J32-J34), so a duplicate is reported at the later statement.
func resolveExemptions(pkg string, rules map[string]*Rule, exemptions []*Exemption, matches map[ruleSite]siteMatch) (map[ruleWitness]*Exemption, []diag.Occurrence) {
	coverage := make(map[ruleWitness]*Exemption)
	var errors []diag.Occurrence
	for _, ex := range exemptions {
		ruleID := predicatePath(ex.Rule)
		if len(ex.Rule.Segs) == 1 {
			ruleID = pkg + "::" + ruleID
		}
		rule := rules[ruleID]
		if rule == nil {
			continue // RULE.0016 is reported by Check.
		}
		match := matches[ruleSite{ruleID, exemptionSiteText(ex.Site)}]
		key := ruleWitness{ruleID, match.identity}
		var code, msg string
		switch {
		case !rule.Exemptible:
			code, msg = "RULE.0008", "The project rule does not permit exemptions."
		case match.ambiguous:
			code, msg = "RULE.0005", "The exemption site matches more than one violating witness."
		case !match.nameable:
			code, msg = "RULE.0004", "The exemption site does not identify a violating witness."
		case coverage[key] != nil:
			code, msg = "RULE.0009", "A prior exemption already covers this witness."
		default:
			coverage[key] = ex
			continue
		}
		o := diag.At(code, diag.Error, ex.Sp, msg)
		o.Rule = ruleID
		errors = append(errors, o)
	}
	return coverage, errors
}

// exemptionSiteText renders the parsed SITE in canonical J32 form.
func exemptionSiteText(site *Site) string {
	text := site.Head + " " + predicatePath(site.Owner)
	switch site.Head {
	case "import", "call":
		to := "unknown"
		if !site.ToUnknown {
			to = predicatePath(site.To)
		}
		text += " -> " + to
	case "param":
		index, _ := lit.Int(site.Index.Text)
		text += " " + index.String()
	case "trust":
		text += " " + site.Kind.Name
		if site.HasAuth {
			authorities := make([]string, len(site.Authority))
			for i, authority := range site.Authority {
				authorities[i] = authority.Name
			}
			text += " " + authorityText(authorities)
		}
	}
	return text
}

func compareDiagnosticOffsets(a, b diag.Occurrence) int {
	offset := func(o diag.Occurrence) int {
		if span, ok := o.Span.(diag.Span); ok {
			return span.Start
		}
		return -1
	}
	return cmp.Compare(offset(a), offset(b))
}

func compareWitnessOccurrences(a, b witnessOccurrence) int {
	if order := cmp.Compare(a.occurrence.Rule, b.occurrence.Rule); order != 0 {
		return order
	}
	if order := cmp.Compare(a.occurrence.Subject, b.occurrence.Subject); order != 0 {
		return order
	}
	return cmp.Compare(a.occurrence.Witness, b.occurrence.Witness)
}
