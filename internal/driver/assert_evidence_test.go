package driver

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/interp"
	"pert/internal/lower"
	"pert/internal/syntax"
)

// X6, I20, I24: compare the scalar trap with the reference interpreter,
// then inspect the runner's JSON evidence from both native configurations.
func TestAssertEqualEvidence(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	appendTestSource(t, dir, `
enum Color { Red, Blue }
struct Record { shade: Color, data: [u8; 20], extra: Option<u8> }

fn next(value: write i64) -> i64 {
    let before = value;
    value = before + 1i64;
    return before;
}

@test(trap = assert_failed)
fn scalar_evidence() {
    assert_eq(3u8, 4u8);
}

@test(trap = assert_failed)
fn ordered_evidence() {
    var value = -9223372036854775808i64;
    assert_eq(next(write value), next(write value));
}

@test(trap = assert_failed)
fn array_evidence() {
    assert_eq(Record(shade: Color::Red, data: [0u8; 20], extra: Some(3)),
              Record(shade: Color::Blue, data: [1u8; 20], extra: Some(4)));
}

@test(trap = assert_failed)
fn plain_evidence() {
    assert(false);
}
`)
	const entry = "app::cases::scalar_evidence"
	run := checkRun{dir: dir, fs: os.DirFS(dir), elapsed: make(map[string]float64), missingPins: make(map[string]bool)}
	if outcome, findings := run.run(); outcome != "satisfied" {
		t.Fatalf("check: %s: %v", outcome, findings)
	}
	cases, findings := selectTests(run.plan, run.program, []string{entry})
	if len(cases) != 1 || len(findings) != 0 {
		t.Fatalf("select scalar test: %v", findings)
	}
	target := run.plan.Targets[0]
	module, err := lower.TestModule(run.program, cases[0].module, target.ID, map[*syntax.FnDecl]bool{cases[0].fn: true})
	if err != nil {
		t.Fatal(err)
	}
	reference := interp.Run(module, entry, nil, nil)
	requireReferenceResult(t, entry, reference, "assert_failed")

	expected := map[string][]string{
		entry:                          {"3", "4"},
		"app::cases::ordered_evidence": {"-9223372036854775808", "-9223372036854775807"},
		"app::cases::array_evidence": {
			"Record{shade: Color::Red, data: [0, 0, 0, 0, ...], extra: Some(3)}",
			"Record{shade: Color::Blue, data: [1, 1, 1, 1, ...], extra: Some(4)}",
		},
		"app::cases::plain_evidence": nil,
	}
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			r := Test(dir, []string{"--config", config, entry, "app::cases::array_evidence",
				"app::cases::ordered_evidence", "app::cases::plain_evidence"})
			if r.Outcome != "passed" {
				t.Fatalf("test: %s: %v", r.Outcome, r.Diagnostics)
			}
			var output bytes.Buffer
			if err := r.WriteJSON(&output); err != nil {
				t.Fatal(err)
			}
			var parsed struct {
				Evidence struct {
					Items []struct {
						ID   string
						Trap struct {
							Kind        string
							Span        json.RawMessage
							Termination string
							Operands    []string
						}
					}
				}
			}
			if err := json.Unmarshal(output.Bytes(), &parsed); err != nil {
				t.Fatal(err)
			}
			if len(parsed.Evidence.Items) != len(expected) {
				t.Fatalf("got %d items, want %d", len(parsed.Evidence.Items), len(expected))
			}
			for _, item := range parsed.Evidence.Items {
				trap := item.Trap
				if trap.Kind != "assert_failed" || trap.Termination != "SIGABRT" {
					t.Errorf("%s: wrong trap: %+v", item.ID, trap)
				}
				if item.ID == entry {
					site := reference.Trap.Site
					wantSpan, err := json.Marshal(diag.Span{Path: site.File.Path, Start: site.Start, End: site.End})
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(trap.Span, wantSpan) {
						t.Errorf("native span %+v differs from interpreter span %+v", trap.Span, site)
					}
				}
				if want, ok := expected[item.ID]; !ok || !slices.Equal(trap.Operands, want) {
					t.Errorf("%s: operands = %q, want %q", item.ID, trap.Operands, want)
				}
			}
		})
	}
}
