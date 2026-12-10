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

// D7, V14–V16: the driver fills target and ID on each JSON occurrence;
// the result writer groups only the compact text.
func recordDiagnostics(r *result.Result, targets []string, findings []diag.Occurrence) {
	var occurrences []rankedOccurrence
	for _, d := range scopeDiagnostics(findings, targets) {
		domain := registry.DomainIndex(d.Code)
		span, _ := d.Span.(diag.Span)
		spanJSON, _ := json.Marshal(d.Span)
		compact, _ := json.Marshal(d)
		// ID is the first member. Its removal leaves the sort order of
		// the remaining compact objects unchanged (V15).
		_, canonical, _ := bytes.Cut(compact, []byte(","))
		// The plan, configuration and item lines are empty in this slice.
		identity := strings.Join([]string{"", d.Target, "", d.Code, string(spanJSON), d.Rule, d.Witness, ""}, "\n") + "\n"
		occurrences = append(occurrences, rankedOccurrence{d, span, domain, identity, canonical})
	}
	slices.SortStableFunc(occurrences, compareOccurrences)
	ordinals := make(map[string]int)
	for _, o := range occurrences {
		ordinals[o.identity]++
		o.ID = "occ:" + plan.FileDigest([]byte(o.identity+strconv.Itoa(ordinals[o.identity])+"\n"))
		r.Diagnostics = append(r.Diagnostics, o.Occurrence)
		switch o.Sev {
		case diag.Error:
			r.End.Errors++
		case diag.Report:
			r.End.Reports++
		}
	}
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
