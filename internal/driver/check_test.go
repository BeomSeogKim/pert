package driver

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/golden"
	"pert/internal/result"
)

func TestCheckGoldens(t *testing.T) {
	for _, name := range []string{"ok", "syntax", "lexical", "noplan", "badplan", "nolock", "badlock", "badname", "deps"} {
		t.Run(name, func(t *testing.T) {
			r, _ := run(t, name)
			// Keep V3's measured stage set in both snapshots, with deterministic
			// durations. The command's actual results use the measured values.
			for stage, ms := range r.ElapsedMS {
				if ms < 0 {
					t.Fatalf("%s duration is negative: %g", stage, ms)
				}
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

func TestCheckStagesAndBindings(t *testing.T) {
	const binding = `"bindings":["api.bindings"]`
	dir := packageCopy(t, "ok", func(name, src string) string {
		switch name {
		case "build.plan.json":
			return strings.TrimSpace(src[:strings.LastIndex(src, "}")]) + "," + binding + "}"
		case "build.lock.json":
			digest := "sha256:" + strings.Repeat("0", 64)
			return strings.TrimSpace(src[:strings.LastIndex(src, "}")]) + `,"bindings":{"app/api.bindings":"` + digest + `"}}`
		}
		return src
	})
	writeFile(t, filepath.Join(dir, "api.bindings"), "")
	r := Check(dir)
	if r.Outcome != "satisfied" || r.End.Complete || len(r.ElapsedMS) != 5 {
		t.Fatalf("outcome %s, end %+v, stages %v, diagnostics %v", r.Outcome, r.End, r.ElapsedMS, r.Diagnostics)
	}
	stages := r.Targets[0].(result.Target).Stages
	for _, s := range []result.Stage{stages.Check, stages.Emit, stages.Link, stages.Exec} {
		if s.Outcome != "unavailable" || s.Reason != "stage_not_reached" {
			t.Fatalf("unexpected completed stage: %+v", s)
		}
	}

	root := filepath.Join(dir, "src")
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	r = Check(dir)
	if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PLAN.0022" || len(r.ElapsedMS) != 3 {
		t.Fatalf("outcome %s, stages %v, diagnostics %v", r.Outcome, r.ElapsedMS, r.Diagnostics)
	}
	if strings.Contains(r.Diagnostics[0].Msg, dir) {
		t.Fatalf("diagnostic contains a checkout path: %q", r.Diagnostics[0].Msg)
	}
}

func TestCheckOrdersAndGroupsTargetIndependentErrors(t *testing.T) {
	const arm, linux = "aarch64-apple-darwin", "x86_64-unknown-linux-gnu"
	dir := packageCopy(t, "syntax", func(name, src string) string {
		switch name {
		case "build.plan.json":
			return strings.Replace(src, `"targets": [`, `"targets": [{"id":"`+linux+`"},`, 1)
		case "build.lock.json":
			digest := "sha256:" + strings.Repeat("0", 64)
			return strings.Replace(src, `"`+arm+`":`, `"`+linux+`":{"descriptor":"`+digest+`"},"`+arm+`":`, 1)
		}
		return src
	})
	writeFile(t, filepath.Join(dir, "src", "b.pert"), "\"unterminated\n")
	r := Check(dir)
	if r.Outcome != "violated" || r.End.Errors != 4 || len(r.Diagnostics) != 4 {
		t.Fatalf("outcome %s, end %+v, diagnostics %+v", r.Outcome, r.End, r.Diagnostics)
	}
	for i, want := range []struct{ code, target string }{
		{"LEX.0007", arm}, {"LEX.0007", linux}, {"SYN.0001", arm}, {"SYN.0001", linux},
	} {
		d := r.Diagnostics[i]
		if d.Code != want.code || d.Target != want.target {
			t.Fatalf("diagnostic %d got %s/%s, want %s/%s", i, d.Code, d.Target, want.code, want.target)
		}
	}
	var b bytes.Buffer
	if err := r.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("diag\tcode=%q\ttargets=[%q,%q]", "LEX.0007", arm, linux)
	group := fmt.Sprintf("\tid=[%q,%q]", r.Diagnostics[0].ID, r.Diagnostics[1].ID)
	if !strings.Contains(b.String(), prefix) ||
		!strings.Contains(b.String(), group) || strings.Count(b.String(), "\ndiag\t") != 2 {
		t.Fatalf("target-independent diagnostics did not group: %s", b.String())
	}
}

func TestOccurrenceOrdinals(t *testing.T) {
	const target = "aarch64-apple-darwin"
	span := diag.Span{Path: "app/src/a.pert", Start: 3, End: 4}
	makeOccurrence := func(msg string) diag.Occurrence {
		return diag.Occurrence{Code: "SYN.0001", Sev: diag.Error, Span: span, Msg: msg}
	}
	r := result.New("check", nil, "stage_not_reached")
	recordDiagnostics(r, []string{target}, []diag.Occurrence{makeOccurrence("b"), makeOccurrence("a")})
	for i, d := range r.Diagnostics {
		msg := []string{"a", "b"}[i]
		input := fmt.Sprintf("\n%s\n\nSYN.0001\n[\"app/src/a.pert\",3,4]\n\n\n\n%d\n", target, i+1)
		if want := fmt.Sprintf("occ:sha256:%x", sha256.Sum256([]byte(input))); d.ID != want || d.Msg != msg {
			t.Errorf("diagnostic %d: got %s %q, want %s %q", i, d.ID, d.Msg, want, msg)
		}
	}
}

func packageCopy(t *testing.T, fixture string, change func(name, content string) string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"build.plan.json", "build.lock.json", "src/a.pert"} {
		contents, err := os.ReadFile(filepath.Join("testdata", fixture, name))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, name), change(name, string(contents)))
	}
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
