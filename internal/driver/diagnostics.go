package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/registry"
	"pert/internal/result"
)

type rankedOccurrence struct {
	diag.Occurrence
	span      diag.Span
	domain    int
	identity  string
	canonical []byte
}

// replayInvocation preserves the arguments of the D22 replay on a shell.
func replayInvocation(command string, args []string) string {
	words := []string{"pert", command}
	for _, arg := range args {
		if arg == "" || strings.ContainsFunc(arg, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
				r >= '0' && r <= '9' || strings.ContainsRune("-_./:", r))
		}) {
			arg = "'" + strings.ReplaceAll(arg, "'", "'\\''") + "'"
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}

// D7, V14–V16: the driver fills target and ID on each JSON occurrence;
// the result writer groups only the compact text.
func recordDiagnostics(r *result.Result, targets []string, findings []diag.Occurrence) {
	for _, o := range rankOccurrences(r, "", scopeDiagnostics(findings, targets)) {
		r.Diagnostics = append(r.Diagnostics, o.Occurrence)
		switch o.Sev {
		case diag.Error:
			r.End.Errors++
		case diag.Report:
			r.End.Reports++
		}
	}
}

// V15: assign ordinals in compact JSON order before applying D7's output order.
func rankOccurrences(r *result.Result, item string, findings []diag.Occurrence) []rankedOccurrence {
	planID, _ := r.PlanID.(string)
	configuration, _ := r.Configuration.(string)
	occurrences := make([]rankedOccurrence, 0, len(findings))
	for _, d := range findings {
		span, present := d.Span.(diag.Span)
		var spanJSON []byte
		if present {
			spanJSON, _ = json.Marshal(span)
		}
		compact, _ := json.Marshal(d)
		// The first member is always id. Dropping its common opening brace
		// as well leaves the compact JSON comparison unchanged.
		_, canonical, _ := bytes.Cut(compact, []byte(","))
		itemID := item
		if d.Code == "RULE.0006" && len(d.Fact) > 1 && d.Fact[0] == "item" {
			itemID = d.Fact[1]
		}
		identity := strings.Join([]string{planID, d.Target, configuration, d.Code, string(spanJSON), d.Rule, d.Witness, itemID}, "\n") + "\n"
		occurrences = append(occurrences, rankedOccurrence{d, span, registry.DomainIndex(d.Code), identity, canonical})
	}
	slices.SortStableFunc(occurrences, func(a, b rankedOccurrence) int {
		return bytes.Compare(a.canonical, b.canonical)
	})
	ordinals := make(map[string]int)
	for i := range occurrences {
		o := &occurrences[i]
		ordinals[o.identity]++
		o.ID = "occ:" + plan.FileDigest([]byte(o.identity+strconv.Itoa(ordinals[o.identity])+"\n"))
	}
	slices.SortStableFunc(occurrences, compareOccurrences)
	return occurrences
}

// V16: only findings without a target are copied to every applicable target.
func scopeDiagnostics(findings []diag.Occurrence, targets []string) []diag.Occurrence {
	if len(targets) == 0 {
		// V14 requires the target key even when the invocation has no plan.
		// Keep one unscoped occurrence with an empty target in that case.
		targets = []string{""}
	}
	var scoped []diag.Occurrence
	for _, d := range findings {
		if d.Target != "" {
			scoped = append(scoped, d)
			continue
		}
		for _, target := range targets {
			d.Target = target
			scoped = append(scoped, d)
		}
	}
	return scoped
}

// D7, Q10, P9: witness diagnostics follow other RULE records and use
// rule/target/subject/witness order in place of primary source offset.
func compareOccurrences(a, b rankedOccurrence) int {
	if a.domain != b.domain {
		return cmp.Compare(a.domain, b.domain)
	}
	aw, bw := a.Code == "RULE.0001", b.Code == "RULE.0001"
	switch {
	case aw && bw:
		return cmp.Or(
			cmp.Compare(a.Rule, b.Rule), cmp.Compare(a.Target, b.Target),
			cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Witness, b.Witness), bytes.Compare(a.canonical, b.canonical),
		)
	case aw:
		return 1
	case bw:
		return -1
	}
	return cmp.Or(
		cmp.Compare(a.Target, b.Target), cmp.Compare(a.span.Path, b.span.Path),
		cmp.Compare(a.span.Start, b.span.Start), cmp.Compare(a.Code, b.Code),
		cmp.Compare(a.Witness, b.Witness), bytes.Compare(a.canonical, b.canonical),
	)
}
