package driver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/result"
)

const witnessSelectorTarget = "aarch64-apple-darwin"

func witnessPosition(kind, path, digest string, offset int) []string {
	return []string{kind, "--target", witnessSelectorTarget, "--config", "release",
		"--path", path, "--digest", digest, "--offset", strconv.Itoa(offset)}
}

func witnessSelectorResult(t *testing.T, r *result.Result, outcome string, exit int, complete bool, rowCount int, codes ...string) []queryRow {
	t.Helper()
	rows := r.Evidence.(queryEvidence).Rows
	if r.Outcome != outcome || result.ExitStatus(r.Outcome) != exit ||
		r.End.Complete != complete || len(rows) != rowCount {
		t.Fatalf("got %s (%d), complete=%t, rows=%+v; want %s (%d), complete=%t, %d rows; diagnostics=%+v",
			r.Outcome, result.ExitStatus(r.Outcome), r.End.Complete, rows, outcome, exit, complete, rowCount, r.Diagnostics)
	}
	if len(r.Diagnostics) != len(codes) {
		t.Fatalf("diagnostics=%+v, want %v", r.Diagnostics, codes)
	}
	for i, code := range codes {
		if d := r.Diagnostics[i]; d.Code != code || d.Sev != diag.Error {
			t.Errorf("diagnostic %d: got %+v, want error %s", i, d, code)
		}
	}
	return rows
}

// D18, D25, D28, V33: inspect bytes within the declaration name, and
// reject an invalid snapshot before trying to resolve the declaration.
func TestWitnessSelectorRootPosition(t *testing.T) {
	fixtureToolchain(t)
	const src = "// café\n@noalloc\nfn selected() {}\n"
	const path, id = "app/src/a.pert", "app::a::selected"
	dir := packageCopy(t, "syntax", func(name, content string) string {
		if name == "src/a.pert" {
			return src
		}
		return content
	})
	digest := plan.FileDigest([]byte(src))
	offset := strings.Index(src, "selected") + 3
	pos := func(kind, path, digest string, offset int) *result.Result {
		return Query(dir, witnessPosition(kind, path, digest, offset))
	}
	byID := witnessSelectorResult(t, Query(dir, []string{"noalloc-witness", "--target", witnessSelectorTarget,
		"--config", "release", id}), "answered", 0, true, 1)
	q := pos("noalloc-witness", path, digest, offset)
	rows := witnessSelectorResult(t, q, "answered", 0, true, 1)
	row := rows[0]
	wantSpan := diag.Span{Path: path, Start: strings.Index(src, "@noalloc"), End: len(src) - 1}
	if !reflect.DeepEqual(rows, byID) || row.Kind != "noalloc-witness" ||
		row.ID != id || row.Span != wantSpan || row.Data["status"] != "verified" ||
		row.Data["declared"] != true || row.Scope != fmt.Sprintf("%s %s release", q.PlanID, witnessSelectorTarget) {
		t.Errorf("position row %+v, ID rows %+v; want %s at %+v in release scope", row, byID, id, wantSpan)
	}
	for _, tc := range []struct {
		name, path, digest string
		offset             int
	}{
		{"stale_digest", path, plan.FileDigest([]byte(src + "\n")), offset},
		{"absent_path", "src/a.pert", digest, offset},
		{"offset_at_end", path, digest, len(src)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			witnessSelectorResult(t, pos("noalloc-witness", tc.path, tc.digest, tc.offset),
				"invalid_invocation", 2, false, 0, "TOOL.0002")
		})
	}
	witnessSelectorResult(t, pos("noalloc-witness", path, digest, 0), "absent", 1, false, 0)
	for _, kind := range []string{"trap-witness", "std", "ir", "asm"} {
		t.Run(kind+"_rejects_position", func(t *testing.T) {
			witnessSelectorResult(t, pos(kind, path, digest, offset), "invalid_invocation", 2, false, 0, "TOOL.0001")
		})
	}
}

// D21, D27, D28, V36: distinguish parse failure from a selected declaration
// blocked during analysis. Diagnostics from independent declarations survive.
func TestWitnessSelectorUnavailability(t *testing.T) {
	fixtureToolchain(t)
	const path = "app/src/a.pert"
	const good = "fn good() {}\n"
	const syntaxError = good + "const x: i32 = 1\n"
	const semanticErrors = good + "fn broken() -> u8 { return true; }\nfn other() -> u8 { return false; }\nfn unknown(cb: fn()) { cb(); }\n"
	pkg := func(fixture, src string) string {
		return packageCopy(t, fixture, func(name, content string) string {
			if name == "src/a.pert" {
				return src
			}
			return content
		})
	}
	t.Run("parse_failure", func(t *testing.T) {
		dir := pkg("syntax", syntaxError)
		for _, kind := range []string{"noalloc-witness", "trap-witness"} {
			t.Run(kind, func(t *testing.T) {
				q := Query(dir, []string{kind, "app::a::good"})
				witnessUnavailableRenderings(t, q, kind, witnessSelectorTarget, "debug", "source_does_not_parse", "SYN.0001")
			})
		}
		offset := strings.Index(good, "good")
		q := Query(dir, witnessPosition("noalloc-witness", path, plan.FileDigest([]byte(syntaxError)), offset))
		witnessUnavailableRenderings(t, q, "noalloc-witness", witnessSelectorTarget, "release", "source_does_not_parse", "SYN.0001")
		q = Query(dir, witnessPosition("noalloc-witness", path, plan.FileDigest([]byte(good)), offset))
		witnessSelectorResult(t, q, "invalid_invocation", 2, false, 0, "SYN.0001", "TOOL.0002")
	})
	t.Run("semantic_errors", func(t *testing.T) {
		dir := pkg("syntax", semanticErrors)
		for _, kind := range []string{"noalloc-witness", "trap-witness"} {
			t.Run(kind, func(t *testing.T) {
				q := Query(dir, []string{kind, "app::a::broken"})
				witnessUnavailableRenderings(t, q, kind, witnessSelectorTarget, "debug", "stage_not_reached", "TYPE.0001", "TYPE.0001")
			})
		}
		for _, name := range []string{"good", "unknown"} {
			id := "app::a::" + name
			q := Query(dir, []string{"noalloc-witness", id})
			row := witnessSelectorResult(t, q, "answered", 0, true, 1, "TYPE.0001", "TYPE.0001")[0]
			status := "verified"
			if name == "unknown" {
				status = "unknown"
			}
			if row.ID != id || row.Data["status"] != status {
				t.Errorf("independent noalloc evidence: %+v, want %s with status %s", row, id, status)
			}
		}
		q := Query(dir, []string{"trap-witness", "app::a::good"})
		witnessUnavailableRenderings(t, q, "trap-witness", witnessSelectorTarget, "debug", "not_observable", "TYPE.0001", "TYPE.0001")
	})
	t.Run("lock_precedence", func(t *testing.T) {
		dir := pkg("badlock", syntaxError)
		args := witnessPosition("noalloc-witness", path, plan.FileDigest([]byte(good)), strings.Index(good, "good"))
		trap := []string{"trap-witness", "app::a::good"}
		for _, selector := range [][]string{args, trap} {
			witnessSelectorResult(t, Query(dir, selector), "invalid_invocation", 2, false, 0, "PLAN.0018")
		}
		if err := os.Remove(filepath.Join(dir, "build.lock.json")); err != nil {
			t.Fatal(err)
		}
		for _, selector := range [][]string{args, trap} {
			witnessSelectorResult(t, Query(dir, selector), "missing_prerequisite", 2, false, 0, "PLAN.0020")
		}
		witnessSelectorResult(t, Query(dir, witnessPosition("trap-witness", path, plan.FileDigest([]byte(good)), 0)),
			"invalid_invocation", 2, false, 0, "TOOL.0001")
	})
}

func witnessUnavailableRenderings(t *testing.T, q *result.Result, kind, target, config, reason string, codes ...string) {
	t.Helper()
	witnessSelectorResult(t, q, "unavailable", 2, false, 1, codes...)
	scope := fmt.Sprintf("%s %s %s", q.PlanID, target, config)

	var jsonOut, textOut bytes.Buffer
	if err := q.WriteJSON(&jsonOut); err != nil {
		t.Fatal(err)
	}
	if err := WriteLookupText(&textOut, q); err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Outcome  string `json:"outcome"`
		Evidence struct {
			Rows []json.RawMessage `json:"rows"`
		} `json:"evidence"`
		End struct {
			Complete *bool `json:"complete"`
			Errors   int   `json:"errors"`
		} `json:"end"`
		Diagnostics []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"kind":%q,"id":{"unavailable":%q},"span":{"unavailable":%q},"scope":%q,"data":{}}`, kind, reason, reason, scope)
	if wire.Outcome != "unavailable" || wire.End.Complete == nil || *wire.End.Complete ||
		wire.End.Errors != len(codes) || len(wire.Evidence.Rows) != 1 || string(wire.Evidence.Rows[0]) != want {
		t.Errorf("JSON witness: rows=%s outcome=%s end=%+v; want %s", wire.Evidence.Rows, wire.Outcome, wire.End, want)
	}
	text := textOut.String()
	want = fmt.Sprintf("row\tkind=%q\tid={\"unavailable\":%q}\tspan={\"unavailable\":%q}\tscope=%q\n", kind, reason, reason, scope)
	if !strings.HasPrefix(text, "result 1.1 query unavailable\n") ||
		strings.Count(text, "\nrow\t") != 1 || !strings.Contains(text, "\n"+want) ||
		!strings.Contains(text, fmt.Sprintf("\nend\tcomplete=false\terrors=%d\t", len(codes))) {
		t.Errorf("compact text witness: want %q and an incomplete unavailable result; got\n%s", want, text)
	}
	if len(wire.Diagnostics) != len(codes) || strings.Count(text, "\ndiag\t") != len(codes) {
		t.Fatalf("expected %d diagnostics in each rendering; JSON=%v", len(codes), wire.Diagnostics)
	}
	for i, code := range codes {
		d := wire.Diagnostics[i]
		if d.Code != code || d.ID == "" || !strings.Contains(text, fmt.Sprintf("\tid=[%q]", d.ID)) {
			t.Errorf("diagnostic %d: want code %s and matching ID in both renderings, got %+v", i, code, d)
		}
	}
}
