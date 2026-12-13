package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"pert/internal/plan"
)

// J16, J41, J45, J46, D19, V4: all query kinds verify pins before lookup.
func TestQueryPins(t *testing.T) {
	data, err := filepath.Abs("../../internal/driver/testdata/toolchain")
	if err != nil {
		t.Fatal(err)
	}
	toolchain := t.TempDir()
	if err := os.CopyFS(toolchain, os.DirFS(data)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	cliWrite(t, filepath.Join(toolchain, "components.json"), `{"compiler":"bin","stdlib":"stdlib"}`)
	cliWrite(t, filepath.Join(toolchain, "stdlib/query.json"), `[{"name":"thread::join","declarations":["thread::join(move(task))"],"signatures":["thread::join(move(task)) -> T"],"contracts":{"trap_conditions":"none directly","allocation":"none","authority":"none","constant_eligible":false,"trusted_only":false},"documentation":"Join.","examples":[]}]`)
	t.Chdir(t.TempDir())
	const source = "fn sample() -> u32 { return helper(); }\nfn helper() -> u32 { return 2; }\n"
	cliPackage(t, cliMac, source, "")
	rootPlan, err := os.ReadFile("build.plan.json")
	if err != nil {
		t.Fatal(err)
	}
	rootLock, err := os.ReadFile("build.lock.json")
	if err != nil {
		t.Fatal(err)
	}
	at := func(token string) []string {
		return []string{"--path", "app/src/sample.pert", "--digest", plan.FileDigest([]byte(source)), "--offset", strconv.Itoa(strings.Index(source, token))}
	}
	id := []string{"app::sample::sample"}
	cases := []struct {
		kind     string
		selector []string
		outcome  string
		exit     int
	}{
		{"symbol-at", at("helper()"), "answered", 0}, {"definition", id, "answered", 0},
		{"references", id, "answered", 0}, {"callers", id, "answered", 0},
		{"type-at", at("2;"), "answered", 0}, {"callee-at", at("helper()"), "answered", 0},
		{"view-loans", id, "answered", 0}, {"releases", id, "answered", 0},
		{"trusted-sites", id, "answered", 0}, {"test-ids", nil, "answered", 0},
		{"facts", id, "answered", 0}, {"noalloc-witness", id, "answered", 0},
		{"trap-witness", id, "unavailable", 2}, {"parameter-authority", id, "answered", 0},
		{"std", []string{"thread::join"}, "answered", 0}, {"ir", id, "answered", 0},
		{"asm", id, "answered", 0},
	}
	assert := func(t *testing.T, args []string, outcome string, exit int, code string) {
		t.Helper()
		before, err := os.ReadFile("build.lock.json")
		if err != nil {
			t.Fatal(err)
		}
		wire := cliJSON(t, cliInvoke(t, cliJSONArgs(args), exit), args, outcome)
		compact := cliInvoke(t, args, exit)
		cliText(t, compact, args, outcome, wire)
		if code != "" {
			var ds []struct {
				Code string `json:"code"`
			}
			cliDecode(t, wire["diagnostics"], &ds)
			found := false
			for _, d := range ds {
				if d.Code == code {
					found = true
				}
			}
			if !found || !strings.Contains(string(compact), "\tcode=\""+code+"\"") {
				t.Errorf("missing %s: %s\n%s", code, wire["diagnostics"], compact)
			}
		}
		if code != "" && code != "TOOL.0001" {
			var evidence struct {
				Rows []json.RawMessage `json:"rows"`
			}
			cliDecode(t, wire["evidence"], &evidence)
			if len(evidence.Rows) != 0 {
				t.Errorf("lookup ran before pin failure: %s", wire["evidence"])
			}
		}
		after, err := os.ReadFile("build.lock.json")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Error("query rewrote lock")
		}
	}
	t.Run("root_control", func(t *testing.T) {
		for _, tc := range cases {
			t.Run(tc.kind, func(t *testing.T) {
				assert(t, append([]string{"query", tc.kind}, tc.selector...), tc.outcome, tc.exit, "")
			})
		}
	})
	const depPlan = `{"schema":"1.0","package":"dep","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"}]}`
	const depSource = "pub fn value() -> u32 { return 1; }\n"
	depDigest := plan.TreeDigest(map[string]string{"dep/build.plan.json": plan.FileDigest([]byte(depPlan)), "dep/src/value.pert": plan.FileDigest([]byte(depSource))})
	var lock map[string]json.RawMessage
	if err := json.Unmarshal(rootLock, &lock); err != nil {
		t.Fatal(err)
	}
	deps, _ := json.Marshal(map[string]any{"dep": map[string]string{"path": "dep", "digest": depDigest}})
	lock["dependencies"] = deps
	completeLock, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	depRootPlan := strings.TrimSuffix(string(rootPlan), "}") + `,"dependencies":{"dep":{"path":"dep"}}}`
	t.Run("clean_dependency", func(t *testing.T) {
		cliWrite(t, "build.plan.json", depRootPlan)
		cliWrite(t, "dep/build.plan.json", depPlan)
		cliWrite(t, "dep/src/value.pert", depSource)
		cliInvoke(t, []string{"plan", "--write-lock"}, 0)
		created, err := os.ReadFile("build.lock.json")
		if err != nil {
			t.Fatal(err)
		}
		var generated struct {
			Dependencies map[string]struct {
				Path   string `json:"path"`
				Digest string `json:"digest"`
			} `json:"dependencies"`
		}
		if err := json.Unmarshal(created, &generated); err != nil {
			t.Fatal(err)
		}
		files := make(map[string]string)
		for _, path := range []string{"dep/build.plan.json", "dep/src/value.pert"} {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			files[path] = plan.FileDigest(b)
		}
		row, ok := generated.Dependencies["dep"]
		if !ok || len(generated.Dependencies) != 1 || row.Path != "dep" || row.Digest != plan.TreeDigest(files) || row.Digest != depDigest {
			t.Fatalf("generated dependency row = %+v, want path dep and fixture digest %s", generated.Dependencies, depDigest)
		}
		for _, tc := range cases {
			t.Run(tc.kind, func(t *testing.T) {
				assert(t, append([]string{"query", tc.kind}, tc.selector...), tc.outcome, tc.exit, "")
			})
		}
	})
	for _, scenario := range []struct {
		name, outcome, code string
		mutate              func(*testing.T)
	}{
		{"missing_entry", "invalid_invocation", "PLAN.0018", func(t *testing.T) { cliWrite(t, "build.lock.json", string(rootLock)) }},
		{"changed_source", "missing_prerequisite", "PLAN.0021", func(t *testing.T) { cliWrite(t, "dep/src/value.pert", depSource+"\n") }},
		{"removed_source", "missing_prerequisite", "PLAN.0021", func(t *testing.T) {
			if err := os.Remove("dep/src/value.pert"); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing_plan", "missing_prerequisite", "PLAN.0020", func(t *testing.T) {
			if err := os.Remove("dep/build.plan.json"); err != nil {
				t.Fatal(err)
			}
		}},
		{"missing_directory", "missing_prerequisite", "PLAN.0020", func(t *testing.T) {
			if err := os.RemoveAll("dep"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			cliWrite(t, "build.plan.json", depRootPlan)
			cliWrite(t, "build.lock.json", string(completeLock))
			cliWrite(t, "dep/build.plan.json", depPlan)
			cliWrite(t, "dep/src/value.pert", depSource)
			scenario.mutate(t)
			for _, tc := range cases {
				t.Run(tc.kind, func(t *testing.T) {
					assert(t, append([]string{"query", tc.kind}, tc.selector...), scenario.outcome, 2, scenario.code)
				})
			}
			t.Run("invalid_arguments_first", func(t *testing.T) {
				assert(t, []string{"query", "trap-witness", "bad"}, "invalid_invocation", 2, "TOOL.0001")
			})
		})
	}
}
