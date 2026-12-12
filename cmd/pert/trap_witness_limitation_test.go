package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
)

// D27, V36: the required result length blocks the selected caller; the
// sibling is independent. T240 tracks only the two known reason mismatches.
func TestCLITrapWitnessCallLengthLimitation(t *testing.T) {
	toolchain, err := filepath.Abs("../../internal/driver/testdata/toolchain")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	t.Chdir(t.TempDir())
	cliWrite(t, "build.plan.json", `{"schema":"1.0","package":"probe","toolchain":"test","targets":[{"id":"`+cliMac+`"}]}`)
	cliWrite(t, "src/m.pert", "import probe::missing;\nfn f() -> [u8; missing::n()] { return [1u8]; }\nfn selected() -> usize { return len(f()); }\nfn sibling() {}\n")
	cliInvoke(t, []string{"plan", "--write-lock"}, 0)
	known := map[string]string{
		"selected/json": "want id=stage_not_reached span=stage_not_reached, got id=not_observable span=not_observable",
		"selected/text": "want id=stage_not_reached span=stage_not_reached, got id=not_observable span=not_observable",
	}
	for _, selected := range []string{"selected", "sibling"} {
		t.Run(selected, func(t *testing.T) {
			args := []string{"query", "trap-witness", "--target", cliMac, "probe::m::" + selected}
			envelope := cliJSON(t, cliInvoke(t, cliJSONArgs(args), 2), args, "unavailable")
			compact := cliInvoke(t, args, 2)
			cliText(t, compact, args, "unavailable", envelope)
			var planID string
			cliDecode(t, envelope["plan_id"], &planID)
			cliEqual(t, "configuration", envelope["configuration"], "debug")
			var evidence struct{ Rows []map[string]json.RawMessage }
			var end map[string]json.RawMessage
			var diagnostics []map[string]json.RawMessage
			cliDecode(t, envelope["evidence"], &evidence)
			cliDecode(t, envelope["end"], &end)
			cliDecode(t, envelope["diagnostics"], &diagnostics)
			cliEqual(t, "complete", end["complete"], false)
			cliEqual(t, "reports", end["reports"], 0)
			cliEqual(t, "omitted", end["omitted"], 0)
			// T34's second diagnostic is not decided here; reject unrelated errors.
			roots, lengths := 0, 0
			for _, d := range diagnostics {
				var code string
				cliDecode(t, d["code"], &code)
				switch code {
				case "NAME.0001":
					roots++
					trapOracleDiagnostics(t, []map[string]json.RawMessage{d}, trapOracleRoot{"NAME.0001", []any{"probe/src/m.pert", 7, 21}}, []string{cliMac}, false)
				case "CONST.0002":
					lengths++
					trapOracleDiagnostics(t, []map[string]json.RawMessage{d}, trapOracleRoot{"CONST.0002", []any{"probe/src/m.pert", 38, 50}}, []string{cliMac}, false)
				default:
					t.Errorf("unexpected diagnostic %s", code)
				}
			}
			if roots != 1 {
				t.Errorf("import roots = %d, want 1", roots)
			}
			if lengths > 1 {
				t.Errorf("length diagnostics = %d, want at most 1", lengths)
			}
			cliEqual(t, "errors", end["errors"], len(diagnostics))
			for _, wire := range []struct {
				name string
				rows []map[string]json.RawMessage
			}{
				{"json", evidence.Rows}, {"text", trapOracleTextRecords(compact, "row")},
			} {
				t.Run(wire.name, func(t *testing.T) {
					if len(wire.rows) != 1 {
						t.Fatalf("rows = %d, want 1", len(wire.rows))
					}
					row := wire.rows[0]
					cliEqual(t, "kind", row["kind"], "trap-witness")
					cliEqual(t, "scope", row["scope"], planID+" "+cliMac+" debug")
					if wire.name == "json" {
						cliEqual(t, "data", row["data"], map[string]any{})
						if len(row) != 5 {
							t.Errorf("row keys = %d, want 5", len(row))
						}
					} else if len(row) != 4 {
						t.Errorf("text row keys = %d, want 4", len(row))
					}
					want := "not_observable"
					if selected == "selected" {
						want = "stage_not_reached"
					}
					id, span := trapOracleReason(t, "id", row["id"]), trapOracleReason(t, "span", row["span"])
					if id != want || span != want {
						cell := selected + "/" + wire.name
						mismatch := fmt.Sprintf("want id=%s span=%s, got id=%s span=%s", want, want, id, span)
						trapOracleMismatch(t, known, cell, mismatch)
					}
				})
			}
		})
	}
	for cell, mismatch := range known {
		t.Errorf("stale known mismatch: %s %s", cell, mismatch)
	}
}
