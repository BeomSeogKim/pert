package check

import "pert/internal/diag"

// A cascade names two codes that two stages report for one problem: the
// occurrence of outer whose primary span contains the primary span of an
// occurrence of inner. drop is the code that D6 and Q2 designate as the
// consequence.
type cascade struct{ outer, inner, drop string }

var cascades = []cascade{
	// Q2, O19, Y9: an unbound name inside a rejected origin annotation is
	// the premise LOAN.0005 covers; NAME.0001 is the generic name row.
	{outer: "LOAN.0005", inner: "NAME.0001", drop: "NAME.0001"},
	// D6, O8, O12: a loan escapes only through the transfer that OWN.0008
	// rejects, so the escape's only evidence is that failed premise.
	{outer: "LOAN.0004", inner: "OWN.0008", drop: "LOAN.0004"},
}

// Cascades removes each occurrence that is the consequence of another
// occurrence of the same check, so that every problem is reported once
// (D6, Q2). Independent occurrences are kept in their order.
func Cascades(ds []diag.Occurrence) []diag.Occurrence {
	drop := make([]bool, len(ds))
	for _, rule := range cascades {
		for i, outer := range ds {
			if outer.Code != rule.outer {
				continue
			}
			for j, inner := range ds {
				if inner.Code == rule.inner && spanContains(outer.Span, inner.Span) {
					if rule.drop == rule.outer {
						drop[i] = true
					} else {
						drop[j] = true
					}
				}
			}
		}
	}
	var kept []diag.Occurrence
	for i, d := range ds {
		if !drop[i] {
			kept = append(kept, d)
		}
	}
	return kept
}

func spanContains(outer, inner any) bool {
	o, ok := outer.(diag.Span)
	i, ok2 := inner.(diag.Span)
	return ok && ok2 && o.Path == i.Path && o.Start <= i.Start && i.End <= o.End
}
