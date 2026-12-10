package driver

import (
	"io"
	"strings"

	"pert/internal/result"
)

type fmtFile struct {
	File   string `json:"file"`
	Status string `json:"status"`
}

type fmtEvidence struct {
	Files   []fmtFile       `json:"files"`
	Failure *result.Failure `json:"failure,omitempty"`
}

// WriteFmtText adds the V25 fmt evidence records to T16's shared envelope,
// which currently writes only check evidence.
func WriteFmtText(w io.Writer, r *result.Result) error {
	var envelope strings.Builder
	if err := r.WriteText(&envelope); err != nil {
		return err
	}
	text := envelope.String()
	at := strings.Index(text, "\ntime\t")
	if at < 0 {
		at = strings.Index(text, "\nend\t")
	}
	at++
	var out strings.Builder
	out.WriteString(text[:at])
	evidence := r.Evidence.(fmtEvidence)
	for _, file := range evidence.Files {
		rec, err := result.Record("file", []result.Field{
			{Key: "file", Val: file.File}, {Key: "status", Val: file.Status},
		})
		if err != nil {
			return err
		}
		out.WriteString(rec)
	}
	if f := evidence.Failure; f != nil {
		rec, err := result.Record("failure", []result.Field{
			{Key: "stage", Val: f.Stage}, {Key: "fingerprint", Val: f.Fingerprint},
			{Key: "target", Val: f.Target}, {Key: "flags", Val: f.Flags}, {Key: "replay", Val: f.Replay},
		})
		if err != nil {
			return err
		}
		out.WriteString(rec)
	}
	out.WriteString(text[at:])
	_, err := io.WriteString(w, out.String())
	return err
}
