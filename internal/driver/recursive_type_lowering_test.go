package driver

import (
	"os"
	"path/filepath"
	"testing"

	"pert/internal/diag"
)

// I7: the reported shapes finish the check and IR query with their original
// by-value parameters. The shared acyclic control still lends from its origin.
func TestRecursiveTypeLowering(t *testing.T) {
	for _, tc := range []struct {
		name, param string
	}{
		{"direct", "S"},
		{"mutual", "S"},
		{"array", "S"},
		{"enum", "E"},
		{"option", "S"},
		{"zero-array", "S"},
		{"local-option", ""},
		{"shared-acyclic", "RawPtr<Pair>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var src string
			if tc.name == "shared-acyclic" {
				src = `struct Leaf { cells: [u8; 2] }
struct Pair { a: Leaf, b: Leaf }
fn f(p: read Pair) -> View<Bytes> from p { return p.b.cells[..]; }`
			} else {
				data, err := os.ReadFile(filepath.Join("..", "lower", "testdata", "t220", tc.name+".pert"))
				if err != nil {
					t.Fatal(err)
				}
				src = string(data)
			}
			dir := packageWithDeclarationLayout(t, src)
			for _, target := range []string{darwinARM64, linuxDeclarationTarget} {
				r := Query(dir, []string{"ir", "app::a::f", "--target", target})
				rows := r.Evidence.(queryEvidence).Rows
				if r.Outcome != "answered" || !r.End.Complete || len(rows) != 1 {
					t.Fatalf("%s: query = %s, rows %v, diagnostics %v", target, r.Outcome, rows, r.Diagnostics)
				}
				for _, d := range r.Diagnostics {
					if tc.name == "shared-acyclic" || d.Sev != diag.Report || d.Code != "NAME.0009" {
						t.Errorf("%s: unexpected diagnostic: %v", target, d)
					}
				}
				params := rows[0].Data["ir"].(map[string]any)["params"].([]map[string]any)
				if tc.param == "" && len(params) != 0 || tc.param != "" && (len(params) != 1 || params[0]["type"] != tc.param) {
					t.Errorf("%s: IR parameters = %v, want %q", target, params, tc.param)
				}
			}
		})
	}
}
