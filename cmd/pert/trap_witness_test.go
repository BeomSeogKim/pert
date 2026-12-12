package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/plan"
)

// D18, D19, D25–D27, V4, V24, V36: run both encodings through CLI dispatch.
func TestCLITrapWitness(t *testing.T) {
	root, err := filepath.Abs("../../internal/driver/testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(root, "toolchain"))
	t.Chdir(t.TempDir())
	const source = `
pub fn visible() {}
fn private_body() {}
struct Record { value: u8 }
const limit: u8 = 3;
@authority(none)
@unsafe_call("none")
extern(C, "abort") fn foreign_abort();
@test
fn test_only() {}
`
	cliPackage(t, cliMac, source, "")
	cliInvoke(t, []string{"check"}, 0)

	assertQuery := func(t *testing.T, selectors []string, exit int, outcome, reason, code string) {
		t.Helper()
		args := append([]string{"query"}, selectors...)
		envelope := cliJSON(t, cliInvoke(t, cliJSONArgs(args), exit), args, outcome)
		compact := cliInvoke(t, args, exit)
		cliText(t, compact, args, outcome, envelope)
		var evidence struct {
			Rows []map[string]json.RawMessage
		}
		cliDecode(t, envelope["evidence"], &evidence)
		if reason == "" {
			if len(evidence.Rows) != 0 {
				t.Fatalf("rows = %v, want none", evidence.Rows)
			}
		} else {
			if len(evidence.Rows) != 1 {
				t.Fatalf("rows = %v, want one unavailable row", evidence.Rows)
			}
			row := evidence.Rows[0]
			cliEqual(t, "kind", row["kind"], "trap-witness")
			for _, field := range []string{"id", "span"} {
				cliEqual(t, field, row[field], map[string]string{"unavailable": reason})
			}
			var planID, config string
			cliDecode(t, envelope["plan_id"], &planID)
			cliDecode(t, envelope["configuration"], &config)
			cliEqual(t, "scope", row["scope"], planID+" "+cliMac+" "+config)
			cliEqual(t, "data", row["data"], map[string]any{})
		}
		var end map[string]json.RawMessage
		cliDecode(t, envelope["end"], &end)
		cliEqual(t, "complete", end["complete"], false)
		type diagnostic struct{ Code string }
		var diagnostics []diagnostic
		cliDecode(t, envelope["diagnostics"], &diagnostics)
		jsonHasCode := func(code string) bool {
			return slices.ContainsFunc(diagnostics, func(d diagnostic) bool { return d.Code == code })
		}
		textHasCode := func(code string) bool {
			return strings.Contains(string(compact), "\tcode=\""+code+"\"")
		}
		if jsonHasCode("TOOL.0015") || textHasCode("TOOL.0015") {
			t.Fatal("query unexpectedly reported TOOL.0015")
		}
		if code != "" && (!jsonHasCode(code) || !textHasCode(code)) {
			t.Errorf("expected diagnostic %s in both encodings; JSON diagnostics %s\n%s", code, envelope["diagnostics"], compact)
		}
	}

	t.Run("clean", func(t *testing.T) {
		assertQuery(t, []string{"trap-witness", "--target", cliMac, "--config", "release", "app::sample::visible"},
			2, "unavailable", "not_observable", "")
		for _, id := range []string{"app::sample::missing", "app::sample", "app::sample::record", "app::sample::Record",
			"app::sample::limit", "app::sample::foreign_abort", "app::sample::test_only"} {
			t.Run(id, func(t *testing.T) {
				assertQuery(t, []string{"trap-witness", id}, 1, "absent", "", "")
			})
		}
	})
	t.Run("invalid", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
		}{
			{"missing", []string{"trap-witness"}},
			{"unqualified", []string{"trap-witness", "sample"}},
			{"empty_component", []string{"trap-witness", "app::::sample"}},
			{"keyword", []string{"trap-witness", "app::fn::sample"}},
			{"discard", []string{"trap-witness", "app::sample::_"}},
			{"member", []string{"trap-witness", "app::sample::Record.value"}},
			{"extra", []string{"trap-witness", "app::sample::visible", "app::sample::private_body"}},
			{"position", []string{"trap-witness", "--path", "app/src/sample.pert", "--digest", plan.FileDigest([]byte(source)), "--offset", "8"}},
			{"unknown_kind", []string{"not-a-query", "app::sample::visible"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assertQuery(t, tc.args, 2, "invalid_invocation", "", "TOOL.0001")
			})
		}
	})
	t.Run("isolated_check_error", func(t *testing.T) {
		cliWrite(t, "src/sample.pert", source+"fn broken() -> u8 { return true; }\n")
		assertQuery(t, []string{"trap-witness", "app::sample::private_body"}, 2, "unavailable", "not_observable", "TYPE.0001")
		assertQuery(t, []string{"trap-witness", "app::sample::broken"}, 2, "unavailable", "stage_not_reached", "TYPE.0001")
	})
	t.Run("ambiguous", func(t *testing.T) {
		cliWrite(t, "src/sample.pert", source+"fn private_body() {}\n")
		assertQuery(t, []string{"trap-witness", "app::sample::private_body"}, 2, "invalid_invocation", "", "TOOL.0003")
	})
	t.Run("unparseable", func(t *testing.T) {
		cliWrite(t, "src/sample.pert", source+"fn broken(\n")
		assertQuery(t, []string{"trap-witness", "app::sample::visible"}, 2, "unavailable", "source_does_not_parse", "")
	})
	t.Run("missing_lock", func(t *testing.T) {
		if err := os.Remove("build.lock.json"); err != nil {
			t.Fatal(err)
		}
		assertQuery(t, []string{"trap-witness", "app::sample::visible"}, 2, "missing_prerequisite", "", "")
		assertQuery(t, []string{"trap-witness", "app::sample::_"}, 2, "invalid_invocation", "", "TOOL.0001")
	})
	t.Run("invalid_plan", func(t *testing.T) {
		cliWrite(t, "build.plan.json", "{")
		assertQuery(t, []string{"trap-witness", "app::sample::visible"}, 2, "invalid_invocation", "", "")
	})
	t.Run("internal_failure", func(t *testing.T) {
		t.Chdir(filepath.Join(root, "deps"))
		assertQuery(t, []string{"trap-witness", "app::sample::visible"}, 3, "internal_failure", "", "TOOL.0011")
	})
}
