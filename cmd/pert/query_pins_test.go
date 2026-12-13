package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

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
	// V14, V16, V27: compare the single occurrence in both encodings.
	assertDiagnostic := func(t *testing.T, wire map[string]json.RawMessage, compact []byte, code string) {
		t.Helper()
		var ds []map[string]json.RawMessage
		cliDecode(t, wire["diagnostics"], &ds)
		if len(ds) != 1 {
			t.Errorf("diagnostics = %s, want one %s", wire["diagnostics"], code)
			return
		}
		d := ds[0]
		for _, key := range []string{"id", "code", "sev", "target", "span", "msg"} {
			if d[key] == nil {
				t.Errorf("V14 missing %s: %s", key, wire["diagnostics"])
			}
		}
		cliEqual(t, "code", d["code"], code)
		cliEqual(t, "severity", d["sev"], "error")
		if strings.HasPrefix(code, "PLAN.") {
			cliEqual(t, "target", d["target"], "aarch64-apple-darwin")
		}
		var span any
		cliDecode(t, d["span"], &span)
		switch v := span.(type) {
		case map[string]any:
			if code == "PLAN.0018" {
				t.Errorf("Q6 missing dependency entry requires a lock span: %s", d["span"])
			}
			reason, ok := v["unavailable"].(string)
			validReason := slices.Contains([]string{"invalid_invocation", "plan_error", "missing_prerequisite", "not_requested", "stage_not_reached", "source_does_not_parse", "no_runner", "not_observable", "not_measured", "internal_failure"}, reason)
			if len(v) != 1 || !ok || !validReason || d["at"] != nil {
				t.Errorf("D2, V14 unavailable span: %s", d["span"])
			}
		case []any:
			if len(v) != 3 {
				t.Errorf("D3 span: %s", d["span"])
				break
			}
			path, ok := v[0].(string)
			start, ok1 := v[1].(float64)
			end, ok2 := v[2].(float64)
			if !ok || !ok1 || !ok2 || start < 0 || end < start || start != float64(int(start)) || end != float64(int(end)) {
				t.Errorf("D3 source span %s", d["span"])
				break
			}
			if code == "PLAN.0018" {
				if path != "app/build.lock.json" {
					t.Errorf("Q6 missing dependency entry span path = %q, want app/build.lock.json", path)
					break
				}
				section := bytes.Index(rootLock, []byte(`"dependencies"`))
				if section < 0 {
					t.Error("fixture has no dependencies section")
					break
				}
				openOffset := bytes.IndexByte(rootLock[section:], '{')
				if openOffset < 0 {
					t.Fatal("fixture dependencies section has no object")
				}
				open := section + openOffset
				closeOffset := bytes.IndexByte(rootLock[open:], '}')
				if closeOffset < 0 {
					t.Fatal("fixture dependencies section is unclosed")
				}
				close := open + closeOffset + 1
				if end <= start || int(start) < section || int(end) > close || int(start) >= close || int(end) <= open {
					t.Errorf("Q6 span %s is not within the dependency field and overlapping its object [%d,%d)", d["span"], section, close)
					break
				}
				prefix := rootLock[:int(start)]
				line := bytes.Count(prefix, []byte{'\n'}) + 1
				column := utf8.RuneCount(prefix[bytes.LastIndexByte(prefix, '\n')+1:]) + 1
				cliEqual(t, "D13 at", d["at"], fmt.Sprintf("%s:%d:%d", path, line, column))
			}
		default:
			t.Errorf("D2 span: %s", d["span"])
		}
		records := trapOracleTextRecords(compact, "diag")
		if len(records) != 1 {
			t.Errorf("compact diagnostics: %s", compact)
			return
		}
		want := make(map[string]json.RawMessage)
		for k, v := range d {
			switch k {
			case "sev":
				continue // V27 omits error severity.
			case "target":
				var target string
				cliDecode(t, v, &target)
				want["targets"], _ = json.Marshal([]string{target})
			case "id":
				var id string
				cliDecode(t, v, &id)
				want["id"], _ = json.Marshal([]string{id})
			default:
				want[k] = v
			}
		}
		if !reflect.DeepEqual(records[0], want) {
			t.Errorf("V16, V27 diagnostic parity: text %v, JSON-derived %v", records[0], want)
		}
		var end map[string]json.RawMessage
		cliDecode(t, wire["end"], &end)
		textEnd := trapOracleTextRecords(compact, "end")
		if len(textEnd) != 1 {
			t.Fatalf("V29 expected one end record: %s", compact)
		}
		for key, count := range map[string]int{"errors": 1, "reports": 0, "omitted": 0} {
			cliEqual(t, "JSON end."+key, end[key], count)
			cliEqual(t, "text end."+key, textEnd[0][key], count)
		}
		t.Logf("observed diagnostic %s span=%s", code, d["span"])
	}
	assert := func(t *testing.T, args []string, outcome string, exit int, code string) {
		t.Helper()
		before, err := os.ReadFile("build.lock.json")
		if err != nil {
			t.Fatal(err)
		}
		checkLock := func() {
			t.Helper()
			after, err := os.ReadFile("build.lock.json")
			if err != nil || !bytes.Equal(before, after) {
				t.Errorf("query changed lock: %v", err)
			}
		}
		wire := cliJSON(t, cliInvoke(t, cliJSONArgs(args), exit), args, outcome)
		checkLock()
		compact := cliInvoke(t, args, exit)
		checkLock()
		cliText(t, compact, args, outcome, wire)
		if code != "" {
			assertDiagnostic(t, wire, compact, code)
			var evidence map[string]json.RawMessage
			cliDecode(t, wire["evidence"], &evidence)
			if !reflect.DeepEqual(evidence["rows"], json.RawMessage("[]")) {
				t.Errorf("V19 query rows = %s, want []", evidence["rows"])
			}
			var end map[string]json.RawMessage
			cliDecode(t, wire["end"], &end)
			if !bytes.Equal(end["complete"], []byte("false")) {
				t.Errorf("V24: blocked query end.complete = %s, want explicit false", end["complete"])
			}
			if strings.Count(string(compact), "\ndiag\t") != 1 || !strings.Contains(string(compact), "\tcode=\""+code+"\"") || strings.Contains(string(compact), "\nrow\t") {
				t.Errorf("compact diagnostics or rows: %s", compact)
			}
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
	t.Run("creation_missing_inputs", func(t *testing.T) {
		for _, missing := range []string{"plan", "directory"} {
			for _, prior := range []bool{false, true} {
				t.Run(missing+"/prior_"+strconv.FormatBool(prior), func(t *testing.T) {
					cliWrite(t, "build.plan.json", depRootPlan)
					cliWrite(t, "dep/build.plan.json", depPlan)
					cliWrite(t, "dep/src/value.pert", depSource)
					if prior {
						cliWrite(t, "build.lock.json", string(completeLock))
					} else if err := os.Remove("build.lock.json"); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
					path := "dep/build.plan.json"
					if missing == "directory" {
						path = "dep"
					}
					if err := os.RemoveAll(path); err != nil {
						t.Fatal(err)
					}
					args := []string{"plan", "--write-lock"}
					checkLock := func() {
						b, err := os.ReadFile("build.lock.json")
						if prior && (err != nil || !bytes.Equal(b, completeLock)) {
							t.Errorf("prior lock changed: %v", err)
						}
						if !prior && !os.IsNotExist(err) {
							t.Errorf("unexpected lock: %v", err)
						}
					}
					wire := cliJSON(t, cliInvoke(t, cliJSONArgs(args), 2), args, "missing_prerequisite")
					checkLock()
					compact := cliInvoke(t, args, 2)
					checkLock()
					cliText(t, compact, args, "missing_prerequisite", wire)
					assertDiagnostic(t, wire, compact, "PLAN.0020")
					cliWrite(t, "dep/build.plan.json", depPlan)
					cliWrite(t, "dep/src/value.pert", depSource+"\n")
					cliInvoke(t, args, 0)
					got, err := os.ReadFile("build.lock.json")
					if err != nil || bytes.Equal(got, completeLock) {
						t.Errorf("changed tree not relocked: %v", err)
					}
					fileHash := func(b []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(b)) }
					lines := []string{"file " + fileHash([]byte(depPlan)) + " dep/build.plan.json\n", "file " + fileHash([]byte(depSource+"\n")) + " dep/src/value.pert\n"}
					sort.Strings(lines)
					wantDigest := fileHash([]byte(strings.Join(lines, "")))
					var written struct {
						Dependencies map[string]map[string]string `json:"dependencies"`
					}
					if err := json.Unmarshal(got, &written); err != nil {
						t.Fatal(err)
					}
					row, ok := written.Dependencies["dep"]
					if !ok || len(written.Dependencies) != 1 || !reflect.DeepEqual(row, map[string]string{"path": "dep", "digest": wantDigest}) {
						t.Errorf("J20 dependency row = %+v, want dep %s", written.Dependencies, wantDigest)
					}
					t.Logf("J20 restored dependency digest %s", wantDigest)
				})
			}
		}
	})

}
