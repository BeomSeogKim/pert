package check

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

// The known-mismatch list may only shrink. Remove an entry when its
// cell agrees with the spec. Never add an entry or change an expectation
// to make a regression pass.
//
//go:embed testdata/ownership_oracle_known.txt
var ownershipOracleKnown string

const (
	OracleAcceptsInvalid  = "accepts-invalid"
	OracleRejectsValid    = "rejects-valid"
	OracleWrongDiagnostic = "wrong-diagnostic"
	oracleShrinkOnly      = "the known-mismatch list may only shrink; remove resolved entries, never add entries or change the oracle's expectations"
)

// OwnershipOracleMismatch collects a cell's differences. The first
// difference classifies the cell. Additional evidence stays in its log.
type OwnershipOracleMismatch struct {
	kind    string
	details []string
}

func (m *OwnershipOracleMismatch) Addf(kind, format string, args ...any) {
	if m.kind == "" {
		m.kind = kind
	}
	m.details = append(m.details, fmt.Sprintf(format, args...))
}

type ownershipOracleRatchet struct {
	t     *testing.T
	known map[string]string
	cells map[string]bool
}

func NewOwnershipOracleRatchet(t *testing.T) *ownershipOracleRatchet {
	t.Helper()
	r := &ownershipOracleRatchet{t: t, known: make(map[string]string), cells: make(map[string]bool)}
	for _, line := range strings.Split(ownershipOracleKnown, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("invalid known-mismatch entry %q; %s", line, oracleShrinkOnly)
		}
		id, kind := fields[0], fields[1]
		switch kind {
		case OracleAcceptsInvalid, OracleRejectsValid, OracleWrongDiagnostic:
		default:
			t.Fatalf("invalid mismatch kind %q for %s; %s", kind, id, oracleShrinkOnly)
		}
		suite, cell, _ := strings.Cut(id, "/")
		switch suite {
		case "TestOwnershipOracle", "TestOwnershipOracleDriverSeeds", "TestOwnershipOracleQuerySeeds", "TestOwnershipOracleTwo":
			if cell == "" {
				t.Fatalf("known-mismatch entry has no cell: %s; %s", id, oracleShrinkOnly)
			}
		default:
			t.Fatalf("unknown oracle suite in %s; %s", id, oracleShrinkOnly)
		}
		if suite != t.Name() {
			continue
		}
		if _, duplicate := r.known[id]; duplicate {
			t.Fatalf("duplicate known-mismatch entry %s; %s", id, oracleShrinkOnly)
		}
		r.known[id] = kind
	}
	t.Cleanup(func() {
		for id := range r.known {
			if !r.cells[id] {
				t.Errorf("known mismatch %s has no cell; %s", id, oracleShrinkOnly)
			}
		}
	})
	return r
}

func (r *ownershipOracleRatchet) Run(name string, check func(*testing.T, *OwnershipOracleMismatch)) {
	r.t.Helper()
	id := r.t.Name() + "/" + name
	if r.cells[id] {
		r.t.Fatalf("duplicate oracle cell %s", id)
	}
	// Register even a filtered-out subtest so -run can select one cell
	// without treating all other entries as missing.
	r.cells[id] = true
	r.t.Run(name, func(t *testing.T) {
		var mismatch OwnershipOracleMismatch
		check(t, &mismatch)
		known := r.known[id]
		switch {
		case mismatch.kind == known:
			if known != "" {
				t.Logf("KNOWN %s %s: %s", id, known, strings.Join(mismatch.details, "; "))
			}
		case mismatch.kind == "":
			t.Errorf("resolved known mismatch %s (%s); %s", id, known, oracleShrinkOnly)
		default:
			t.Errorf("unexpected mismatch %s: got %s (listed %q): %s; %s",
				id, mismatch.kind, known, strings.Join(mismatch.details, "; "), oracleShrinkOnly)
		}
	})
}
