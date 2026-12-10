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
	if len(targets) == 0 {
		// V14 requires the target key even when the invocation has no plan.
		// Keep one unscoped occurrence with an empty target in that case.
		targets = []string{""}
	}
	var occurrences []rankedOccurrence
	for _, d := range findings {
		domain := registry.DomainIndex(d.Code)
		span, _ := d.Span.(diag.Span)
		// The driver and its first-slice producers use only JSON-safe spans.
		spanJSON, _ := json.Marshal(d.Span)
		for _, target := range targets {
			d.Target = target
			compact, _ := json.Marshal(d)
			// ID is the first member. Its removal leaves the sort order of
			// the remaining compact objects unchanged (V15).
			_, canonical, _ := bytes.Cut(compact, []byte(","))
			// The plan, configuration and item lines are empty in this slice.
			identity := strings.Join([]string{"", target, "", d.Code, string(spanJSON), d.Rule, d.Witness, ""}, "\n") + "\n"
			occurrences = append(occurrences, rankedOccurrence{d, span, domain, identity, canonical})
		}
	}
	slices.SortStableFunc(occurrences, func(a, b rankedOccurrence) int {
		return cmp.Or(
			cmp.Compare(a.domain, b.domain), cmp.Compare(a.Target, b.Target),
			cmp.Compare(a.span.Path, b.span.Path), cmp.Compare(a.span.Start, b.span.Start),
			cmp.Compare(a.Code, b.Code), cmp.Compare(a.Witness, b.Witness),
			bytes.Compare(a.canonical, b.canonical),
		)
	})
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
