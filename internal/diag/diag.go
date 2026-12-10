// Package diag holds diagnostic occurrences (chapter 15, V14).
package diag

import (
	"bytes"
	"encoding/json"

	"pert/internal/source"
)

// Severity is error or report (D5).
type Severity string

const (
	Error  Severity = "error"
	Report Severity = "report"
)

// Unavailable is the value of a field that could not be resolved (X19, V1).
type Unavailable struct {
	Reason string `json:"unavailable"`
}

// Span is the JSON form of a span: [path, start, end] (chapter 16, "span").
type Span struct {
	Path       string
	Start, End int
}

// FromSource converts a source span.
func FromSource(s source.Span) Span {
	return Span{Path: s.File.Path, Start: s.Start, End: s.End}
}

func (s Span) MarshalJSON() ([]byte, error) {
	return marshal([]any{s.Path, s.Start, s.End})
}

// marshal is json.Marshal without HTML escaping: an encoder that escapes
// HTML still escapes this output, and one that does not (the text form of
// V26) keeps it verbatim.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

// Related is a [role, span] pair.
type Related struct {
	Role string
	Span Span
}

func (r Related) MarshalJSON() ([]byte, error) {
	return marshal([]any{r.Role, r.Span})
}

// Occurrence is one diagnostic occurrence. Field order is the key order of
// the schema in chapter 16. Keys marked omitempty are absent when empty
// (V14); Span is either a Span or an Unavailable.
type Occurrence struct {
	ID       string    `json:"id"`
	Code     string    `json:"code"`
	Sev      Severity  `json:"sev"`
	Target   string    `json:"target"`
	At       string    `json:"at,omitempty"`
	Span     any       `json:"span"`
	Msg      string    `json:"msg"`
	Related  []Related `json:"related,omitempty"`
	Rule     string    `json:"rule,omitempty"`
	Fact     []string  `json:"fact,omitempty"`
	Subject  string    `json:"subject,omitempty"`
	Witness  string    `json:"witness,omitempty"`
	RuleSpan *Span     `json:"rule_span,omitempty"`
	Because  string    `json:"because,omitempty"`
	Repair   string    `json:"repair,omitempty"`
	Exempt   string    `json:"exempt,omitempty"`
}

// At builds an occurrence at a source span; ID and Target are filled in by
// the command that reports it.
func At(code string, sev Severity, s source.Span, msg string) Occurrence {
	return Occurrence{Code: code, Sev: sev, At: s.At(), Span: FromSource(s), Msg: msg}
}
