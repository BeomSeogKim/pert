package driver

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"pert/internal/result"
)

func run(t *testing.T, name string) (*result.Result, string) {
	t.Helper()
	fixtureToolchain(t)
	r := Check(filepath.Join("testdata", name))
	if r == nil {
		t.Fatal("nil result")
	}
	var codes []string
	for _, d := range r.Diagnostics {
		codes = append(codes, d.Code)
	}
	sort.Strings(codes)
	return r, strings.Join(codes, " ")
}

func TestGivenOutcomes(t *testing.T) {
	cases := []struct {
		dir, outcome, codes string
		exit                int
	}{
		{"ok", "satisfied", "", 0},            // plan, lock, two valid modules
		{"syntax", "violated", "SYN.0001", 1}, // one module with a syntax error
		{"lexical", "violated", "LEX.0007", 1},
		{"noplan", "invalid_invocation", "PLAN.0022", 2},
		{"badplan", "invalid_invocation", "PLAN.0004", 2}, // plan without "toolchain"
		{"nolock", "missing_prerequisite", "PLAN.0020", 2},
		{"badlock", "invalid_invocation", "PLAN.0018", 2}, // lock lacks the plan's target
		{"badname", "violated", "NAME.0011", 1},           // src/bad-name.pert
		{"deps", "missing_prerequisite", "PLAN.0020", 2},  // the declared sibling ../core is absent
		{"undefined", "violated", "NAME.0001", 1},         // unresolved source name
		{"policy", "violated", "RULE.0001", 1},
		{"noncanonical", "satisfied", "", 0},
		{"digest", "missing_prerequisite", "PLAN.0021", 2},
	}
	for _, c := range cases {
		r, codes := run(t, c.dir)
		if r.Outcome != c.outcome || codes != c.codes || result.ExitStatus(r.Outcome) != c.exit {
			t.Errorf("%s: got %s %q exit %d, want %s %q exit %d", c.dir, r.Outcome, codes,
				result.ExitStatus(r.Outcome), c.outcome, c.codes, c.exit)
		}
	}
}
