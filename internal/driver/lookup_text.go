package driver

import (
	"io"
	"strings"

	"pert/internal/result"
)

// WriteLookupText adds the V25 evidence records of query (`row`) and
// explain (`explain`) to the shared envelope text, before the `time`
// records, as WriteFmtText does for fmt.
func WriteLookupText(w io.Writer, r *result.Result) error {
	var envelope strings.Builder
	if err := r.WriteText(&envelope); err != nil {
		return err
	}
	var records []string
	var failure *result.Failure
	add := func(tag string, fields ...result.Field) error {
		rec, err := result.Record(tag, fields)
		records = append(records, rec)
		return err
	}
	switch e := r.Evidence.(type) {
	case queryEvidence:
		for _, row := range e.Rows {
			if err := add("row", result.Field{Key: "kind", Val: row.Kind}, result.Field{Key: "id", Val: row.ID},
				result.Field{Key: "span", Val: row.Span}, result.Field{Key: "scope", Val: row.Scope},
				result.Field{Key: "data", Val: row.Data}); err != nil {
				return err
			}
		}
		failure = e.Failure
	case explainEvidence:
		// An unavailable explain value has no keys of its own to render.
		if x, ok := e.Explain.(explainRecord); ok {
			if err := add("explain", result.Field{Key: "code", Val: x.Code}, result.Field{Key: "status", Val: x.Status},
				result.Field{Key: "successors", Val: x.Successors}, result.Field{Key: "meaning", Val: x.Meaning},
				result.Field{Key: "trigger", Val: x.Trigger}, result.Field{Key: "fails", Val: x.Fails},
				result.Field{Key: "passes", Val: x.Passes}, result.Field{Key: "rules", Val: x.Rules},
				result.Field{Key: "occurrence", Val: x.Occurrence}); err != nil {
				return err
			}
		}
		failure = e.Failure
	}
	if f := failure; f != nil {
		if err := add("failure", result.Field{Key: "stage", Val: f.Stage}, result.Field{Key: "fingerprint", Val: f.Fingerprint},
			result.Field{Key: "target", Val: f.Target}, result.Field{Key: "flags", Val: f.Flags},
			result.Field{Key: "replay", Val: f.Replay}); err != nil {
			return err
		}
	}
	text := envelope.String()
	at := strings.Index(text, "\ntime\t")
	if at < 0 {
		at = strings.Index(text, "\nend\t")
	}
	at++
	_, err := io.WriteString(w, text[:at]+strings.Join(records, "")+text[at:])
	return err
}
