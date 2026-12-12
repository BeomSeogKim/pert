package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

// J36, J38, D6, V4, V14-V16: each independent creation fault is retained.
func TestRootCreationRegression(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	cases := []struct {
		name, a, b string
		codes      []string
	}{
		{"clean", "ok", "ok", nil},
		{"single-absent-a", "absent", "ok", []string{"PLAN.0020"}},
		{"single-kind-a", "kind", "ok", []string{"PLAN.0008"}},
		{"single-absent-b", "ok", "absent", []string{"PLAN.0020"}},
		{"single-kind-b", "ok", "kind", []string{"PLAN.0008"}},
		{"both-absent", "absent", "absent", []string{"PLAN.0020", "PLAN.0020"}},
		{"both-kind", "kind", "kind", []string{"PLAN.0008", "PLAN.0008"}},
		{"mixed-a", "absent", "kind", []string{"PLAN.0020", "PLAN.0008"}},
		{"mixed-b", "kind", "absent", []string{"PLAN.0008", "PLAN.0020"}},
	}
	for _, c := range cases {
		for _, reverse := range []bool{false, true} {
			for _, old := range []bool{false, true} {
				name := fmt.Sprintf("%s/reverse=%t/old=%t", c.name, reverse, old)
				t.Run(name, func(t *testing.T) {
					dir := copyMilestone(t, "clean")
					path := filepath.Join(dir, "build.plan.json")
					b, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					var p map[string]any
					if e = json.Unmarshal(b, &p); e != nil {
						t.Fatal(e)
					}
					bindings := []string{"alpha/a.h", "beta/b.h"}
					if reverse {
						bindings[0], bindings[1] = bindings[1], bindings[0]
					}
					p["bindings"] = bindings
					b, e = json.Marshal(p)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, b, 0644); e != nil {
						t.Fatal(e)
					}
					for i, state := range []string{c.a, c.b} {
						name := []string{"alpha/a.h", "beta/b.h"}[i]
						full := filepath.Join(dir, name)
						if e = os.MkdirAll(filepath.Dir(full), 0755); e != nil {
							t.Fatal(e)
						}
						switch state {
						case "ok":
							if e = os.WriteFile(full, []byte("content "+name+"\n"), 0644); e != nil {
								t.Fatal(e)
							}
						case "kind":
							if e = os.Mkdir(full, 0755); e != nil {
								t.Fatal(e)
							}
						}
					}
					lock := filepath.Join(dir, "build.lock.json")
					malformed := []byte("{ real malformed old lock\n")
					if old {
						if e = os.WriteFile(lock, malformed, 0644); e != nil {
							t.Fatal(e)
						}
					} else if e = os.Remove(lock); e != nil {
						t.Fatal(e)
					}
					r := Plan(dir, []string{"--write-lock"})
					if len(c.codes) > 0 {
						rootCreationResult(t, r, c.codes)
						got, e := os.ReadFile(lock)
						if old {
							if e != nil || !bytes.Equal(got, malformed) {
								t.Fatalf("old lock changed: %q %v", got, e)
							}
						} else if !os.IsNotExist(e) {
							t.Fatalf("unexpected lock: %q %v", got, e)
						}
						// Restore the actual failed requests and verify a complete replacement.
						for i, state := range []string{c.a, c.b} {
							if state == "ok" {
								continue
							}
							name := []string{"alpha/a.h", "beta/b.h"}[i]
							full := filepath.Join(dir, name)
							if state == "kind" {
								if e = os.Remove(full); e != nil {
									t.Fatal(e)
								}
							}
							if e = os.WriteFile(full, []byte("content "+name+"\n"), 0644); e != nil {
								t.Fatal(e)
							}
						}
						r = Plan(dir, []string{"--write-lock"})
					}
					if r.Outcome != "resolved" || result.ExitStatus(r.Outcome) != 0 || len(r.Diagnostics) != 0 || !r.End.Complete || r.End.Errors != 0 || r.End.Reports != 0 || r.End.Omitted != 0 {
						t.Fatalf("success result: %+v", r)
					}
					got, e := os.ReadFile(lock)
					if e != nil {
						t.Fatal(e)
					}
					var decoded struct {
						Bindings map[string]string `json:"bindings"`
					}
					if e = json.Unmarshal(got, &decoded); e != nil {
						t.Fatal(e)
					}
					if len(decoded.Bindings) != 2 {
						t.Fatalf("bindings %v", decoded.Bindings)
					}
					for _, name := range []string{"alpha/a.h", "beta/b.h"} {
						sum := sha256.Sum256([]byte("content " + name + "\n"))
						want := fmt.Sprintf("sha256:%x", sum)
						if decoded.Bindings["app/"+name] != want {
							t.Errorf("binding %s got %q want %q", name, decoded.Bindings["app/"+name], want)
						}
					}
				})
			}
		}
	}
}

func rootCreationResult(t *testing.T, r *result.Result, codes []string) {
	t.Helper()
	if r.Outcome != "missing_prerequisite" || result.ExitStatus(r.Outcome) != 2 || r.End.Complete || r.End.Errors != len(codes) || r.End.Reports != 0 || r.End.Omitted != 0 || len(r.Diagnostics) != len(codes) {
		t.Fatalf("failure result: %+v diagnostics %+v", r, r.Diagnostics)
	}
	want := map[string]int{}
	for _, c := range codes {
		want[c]++
	}
	ids := map[string]bool{}
	idPattern := regexp.MustCompile(`^occ:sha256:[0-9a-f]{64}$`)
	for _, d := range r.Diagnostics {
		want[d.Code]--
		if d.Sev != diag.Error || d.Target != "aarch64-apple-darwin" || d.Span != (diag.Unavailable{Reason: "missing_prerequisite"}) || !idPattern.MatchString(d.ID) || ids[d.ID] || d.Msg == "" {
			t.Errorf("occurrence: %+v", d)
		}
		ids[d.ID] = true
	}
	for code, n := range want {
		if n != 0 {
			t.Errorf("code %s count delta %d", code, n)
		}
	}
}
