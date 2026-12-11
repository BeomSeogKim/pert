package driver

import (
	"encoding/json"
	"unicode/utf8"

	"pert/internal/diag"
)

// D16, K2, J18, J37: a stage-0 stdlib component may supply a complete
// query.json catalog. Check pins and the returned bytes together (J17).
type stdEntry struct {
	Name          string         `json:"name"`
	Declarations  []string       `json:"declarations"`
	Signatures    []string       `json:"signatures"`
	Contracts     map[string]any `json:"contracts"`
	Documentation string         `json:"documentation"`
	Examples      []string       `json:"examples"`
}

func (q *queryRun) standardLibrary(findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	if q.c.stdlibPin == "" {
		return q.unavailable("not_observable", findings)
	}
	data, digest, err := q.c.toolchain.ReadComponentFile("stdlib", "query.json")
	if err != nil {
		d := executionFinding(q.target, "PLAN.0020", "Cannot read the standard-library catalog from the verified component.", diag.Error)
		return "missing_prerequisite", []queryRow{}, false, append(findings, d)
	}
	if digest != q.c.stdlibPin {
		d := executionFinding(q.target, "PLAN.0021", "The standard-library component digest differs from its lock pin.", diag.Error)
		return "missing_prerequisite", []queryRow{}, false, append(findings, d)
	}
	var entries []stdEntry
	if !utf8.Valid(data) || json.Unmarshal(data, &entries) != nil || entries == nil {
		return q.unavailable("not_observable", findings)
	}
	catalog := make(map[string]stdEntry, len(entries))
	for _, entry := range entries {
		if !isQualifiedQueryName(entry.Name) || catalog[entry.Name].Name != "" ||
			len(entry.Declarations) == 0 || len(entry.Signatures) == 0 || len(entry.Contracts) == 0 ||
			entry.Documentation == "" || entry.Examples == nil {
			return q.unavailable("not_observable", findings)
		}
		catalog[entry.Name] = entry
	}
	entry, ok := catalog[q.sel.id]
	if !ok {
		return "absent", []queryRow{}, true, findings
	}
	return "answered", []queryRow{q.row(entry.Name, unavailable("not_observable"), map[string]any{
		"declarations": entry.Declarations, "signatures": entry.Signatures, "contracts": entry.Contracts,
		"documentation": entry.Documentation, "examples": entry.Examples,
	})}, true, findings
}
