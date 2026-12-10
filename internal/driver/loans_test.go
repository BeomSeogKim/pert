package driver

import (
	"bytes"
	"path/filepath"
	"testing"

	"pert/internal/golden"
	"pert/internal/result"
)

func TestLoanConformance(t *testing.T) {
	for _, tc := range []struct {
		name, code string
	}{
		{"wrong-origin", "LOAN.0006"},
		{"mutation-while-borrowed", "LOAN.0001"},
		{"unknown-allocation", "COST.0002"}, // C7, C10
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := filepath.Join("conformance", tc.name)
			r, codes := run(t, name)
			if r.Outcome != "violated" || result.ExitStatus(r.Outcome) != 1 || codes != tc.code {
				t.Fatalf("got %s with %q, want violated with %s", r.Outcome, codes, tc.code)
			}
			for stage := range r.ElapsedMS {
				r.ElapsedMS[stage] = 0
			}
			for _, output := range []struct {
				name  string
				write func(*bytes.Buffer) error
			}{
				{"result.json", func(b *bytes.Buffer) error { return r.WriteJSON(b) }},
				{"result.txt", func(b *bytes.Buffer) error { return r.WriteText(b) }},
			} {
				var b bytes.Buffer
				if err := output.write(&b); err != nil {
					t.Fatal(err)
				}
				golden.Check(t, filepath.Join("testdata", name, output.name), b.Bytes())
			}
		})
	}
}
