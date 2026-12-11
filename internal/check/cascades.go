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
	// D6, Q2, O7 (T161): a move rejected because a loan of its place is
	// live leaves the place moved on the next iteration; that state is
	// the rejected move's consequence.
	{outer: "LOAN.0007", inner: "OWN.0003", drop: "OWN.0003"},
	{outer: "LOAN.0010", inner: "OWN.0003", drop: "OWN.0003"},
	// D6, Q2, O19 (T161): a returned view whose origin ended inside the
	// returned expression fails the declared origin; the ending is the
	// same problem.
	{outer: "LOAN.0006", inner: "LOAN.0007", drop: "LOAN.0007"},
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
	// D6, V4 (T161): a stage-0 fence reports a valid program the
	// implementation cannot build; where an error lies inside the fenced
	// expression the program is invalid, and that error is its verdict.
	for i, fence := range ds {
		if fence.Code != UnsupportedCode {
			continue
		}
		for _, d := range ds {
			if d.Code != UnsupportedCode && d.Sev == diag.Error && spanContains(fence.Span, d.Span) {
				drop[i] = true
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
