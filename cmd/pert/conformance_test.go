package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	cliMac    = "aarch64-apple-darwin"
	cliLinux  = "x86_64-unknown-linux-gnu"
	cliSource = "fn sample() {}\n"
	cliTest   = "@test\nfn sample() {}\n"
)

// X12–X19, V1, V2, V4, V19, V25–V28: exercise the same dispatch,
// rendering and exit-status path as main with real packages and inputs.
func TestCLIConformance(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}
	data, err := filepath.Abs("../../internal/driver/testdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(data, "toolchain"))
	const policy = "sha256:23547bbada729c109dda4c7be9d2c57d65a0aab1c575f01f8691e8cb04220aae"

	simple := func(t *testing.T) { cliPackage(t, cliMac, cliSource, "") }
	violated := func(t *testing.T) {
		cliPackage(t, cliMac, "fn a() -> u8 { return missing(); }\n", "")
	}
	unsupported := func(t *testing.T) {
		cliPackage(t, cliMac, "fn a() -> u8 { return missing(); }\nfn b(x: read [u8; sizeof(u32)]) {}\n", "")
	}
	locked := func(t *testing.T) {
		simple(t)
		if err := os.Remove("build.lock.json"); err != nil {
			t.Fatal(err)
		}
	}
	dependencies := func(t *testing.T) {
		// The current driver emits its pre-target failure for dependencies.
		t.Chdir(filepath.Join(data, "deps"))
	}
	const executable = `,"products":[{"kind":"executable","name":"sample","entry":"app::sample"}]`
	const absentEntry = `,"products":[{"kind":"executable","name":"sample","entry":"app::missing"}]`
	const library = `,"products":[{"kind":"static_library","name":"sample","entry":"app::sample"}]`
	const unknownDeadline = `,"tests":{"deadlines":{"app::sample::missing":100}}`
	invalidProduct := func(t *testing.T) {
		simple(t)
		cliPlan(t, cliMac, executable)
	}
	invalidDeadline := func(t *testing.T) {
		simple(t)
		cliPlan(t, cliMac, unknownDeadline)
	}
	native := func(t *testing.T) {
		t.Helper()
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("stage 0 runs native tests only on arm64 macOS")
		}
		if err := exec.Command("xcrun", "--sdk", "macosx", "--show-sdk-path").Run(); err != nil {
			t.Skipf("macOS SDK unavailable: %v", err)
		}
	}
	rejectEmit := func(t *testing.T) {
		// A deterministic compiler failure after the SDK and clang probes.
		bin := t.TempDir()
		t.Setenv("PERT_CLI_TEST_SDK", t.TempDir())
		t.Setenv("PATH", bin)
		if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte(`#!/bin/sh
case "$1" in
  --sdk) printf '%s\n' "$PERT_CLI_TEST_SDK" ;;
  --find) exit 0 ;;
  *) exit 1 ;;
esac
`), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name    string
		args    []string
		outcome string
		exit    int
		setup   func(*testing.T)
	}{
		{"check/invalid", []string{"check", "--bad"}, "invalid_invocation", 2, nil},
		{"check/missing", []string{"check"}, "missing_prerequisite", 2, locked},
		{"check/missing_main", []string{"check"}, "invalid_invocation", 2, invalidProduct},
		{"check/unknown_deadline_id", []string{"check"}, "invalid_invocation", 2, invalidDeadline},
		{"check/unsupported", []string{"check"}, "unsupported", 2, unsupported},
		{"check/violated", []string{"check"}, "violated", 1, violated},
		{"check/satisfied_release", []string{"check", "--config", "release"}, "satisfied", 0, simple},
		{"check/clean_match", []string{"check", "--expect-policy", policy}, "satisfied", 0, func(t *testing.T) {
			t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(data, "milestone", "toolchain"))
			t.Chdir(filepath.Join(data, "milestone", "clean"))
		}},
		{"check/current_internal_failure", []string{"check", "--config", "release"}, "internal_failure", 3, dependencies},

		{"build/missing_main", []string{"build"}, "invalid_invocation", 2, invalidProduct},
		{"build/invalid_entry_before_source_error", []string{"build"}, "invalid_invocation", 2, func(t *testing.T) {
			violated(t)
			cliPlan(t, cliMac, executable)
		}},
		{"build/missing_main_before_missing_lock", []string{"build"}, "invalid_invocation", 2, func(t *testing.T) {
			locked(t)
			cliPlan(t, cliMac, executable)
		}},
		{"build/absent_entry_before_missing_lock", []string{"build"}, "invalid_invocation", 2, func(t *testing.T) {
			locked(t)
			cliPlan(t, cliMac, absentEntry)
		}},
		{"build/unknown_main_with_missing_lock", []string{"build"}, "missing_prerequisite", 2, func(t *testing.T) {
			locked(t)
			cliPlan(t, cliMac, executable)
			cliWrite(t, "src/sample.pert", "fn bad( {\n")
		}},
		{"build/missing_main_with_unrelated_syntax_error", []string{"build"}, "invalid_invocation", 2, func(t *testing.T) {
			invalidProduct(t)
			cliWrite(t, "src/other.pert", "fn bad( {\n")
		}},
		{"build/invalid", []string{"build", "--bad"}, "invalid_invocation", 2, nil},
		{"build/missing_sdk", []string{"build"}, "missing_prerequisite", 2, func(t *testing.T) {
			cliPackage(t, cliMac, cliSource, library)
			t.Setenv("PATH", t.TempDir())
		}},
		{"build/unsupported", []string{"build"}, "unsupported", 2, unsupported},
		{"build/violated", []string{"build"}, "violated", 1, violated},
		{"build/emission_failure", []string{"build"}, "build_failed", 1, func(t *testing.T) {
			cliPackage(t, cliMac, cliSource, library)
			rejectEmit(t)
		}},
		{"build/native_product", []string{"build", "--config", "release"}, "built", 0, func(t *testing.T) {
			native(t)
			cliPackage(t, cliMac, cliSource, library)
		}},
		{"build/current_internal_failure", []string{"build", "--config", "release"}, "internal_failure", 3, dependencies},

		{"test/invalid", []string{"test", "--bad"}, "invalid_invocation", 2, nil},
		{"test/malformed_declaration_id", []string{"test", "app::sample::if"}, "invalid_invocation", 2, simple},
		{"test/malformed_fixture_id", []string{"test", "app/../fixtures/negative"}, "invalid_invocation", 2, simple},
		{"test/missing", []string{"test"}, "missing_prerequisite", 2, locked},
		{"test/unsupported", []string{"test"}, "unsupported", 2, unsupported},
		{"test/violated", []string{"test"}, "violated", 1, violated},
		{"test/emission_failure", []string{"test"}, "build_failed", 1, func(t *testing.T) {
			if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
				t.Skip("stage 0 runs native tests only on arm64 macOS")
			}
			cliPackage(t, cliMac, cliTest, "")
			rejectEmit(t)
		}},
		{"test/valid_fixture_id_with_space", []string{"test", "app/fixtures/with space"}, "failed", 1, simple},
		{"test/unknown_deadline_id", []string{"test"}, "invalid_invocation", 2, invalidDeadline},
		{"test/rule_fixture_deadline", []string{"test", "shop::domain::pricing::missing"}, "failed", 1, func(t *testing.T) {
			t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(data, "milestone", "toolchain"))
			example := filepath.Join(data, "../../../examples/policy")
			if err := os.CopyFS(".", os.DirFS(example)); err != nil {
				t.Fatal(err)
			}
			p, err := os.ReadFile("build.plan.json")
			if err != nil {
				t.Fatal(err)
			}
			cliWrite(t, "build.plan.json", strings.TrimSuffix(strings.TrimSpace(string(p)), "}")+
				`,"tests":{"deadlines":{"shop/fixtures/layers/pass":100}}}`)
			cliInvoke(t, []string{"plan", "--write-lock"}, 0)
		}},
		{"test/unmatched", []string{"test", "app::sample::missing"}, "failed", 1, simple},
		{"test/empty_discovery", []string{"test"}, "failed", 1, simple},
		{"test/assertion_failed", []string{"test"}, "failed", 1, func(t *testing.T) {
			native(t)
			cliPackage(t, cliMac, "@test\nfn sample() { assert(false); }\n", "")
		}},
		{"test/no_runner", []string{"test"}, "incomplete", 2, func(t *testing.T) {
			cliPackage(t, cliLinux, cliTest, "")
		}},
		{"test/native_pass", []string{"test", "app::sample::sample"}, "passed", 0, func(t *testing.T) {
			native(t)
			cliPackage(t, cliMac, cliTest, "")
		}},
		{"test/current_internal_failure", []string{"test", "--config", "release"}, "internal_failure", 3, dependencies},

		{"fmt/invalid", []string{"fmt", "--bad"}, "invalid_invocation", 2, nil},
		{"fmt/missing_source_root", []string{"fmt"}, "missing_prerequisite", 2, func(t *testing.T) {
			simple(t)
			if err := os.RemoveAll("src"); err != nil {
				t.Fatal(err)
			}
		}},
		{"fmt/internal_failure", []string{"fmt", "sample.pert"}, "internal_failure", 3, func(t *testing.T) {
			cliWrite(t, "sample.pert", "fn  sample(){}\n")
			if err := os.Chmod(".", 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(".", 0o755); err != nil {
					t.Error(err)
				}
			})
			if os.Geteuid() == 0 {
				t.Skip("the directory mode does not prevent writes as root")
			}
		}},
		{"fmt/syntax_error", []string{"fmt", "--check", "dirty.pert", "bad.pert"}, "syntax_error", 1, func(t *testing.T) {
			cliWrite(t, "dirty.pert", "fn  sample(){}\n")
			cliWrite(t, "bad.pert", "fn bad( {\n")
		}},
		{"fmt/not_canonical", []string{"fmt", "--check", "sample.pert"}, "not_canonical", 1, func(t *testing.T) {
			cliWrite(t, "sample.pert", "fn  sample(){}\n")
		}},
		{"fmt/canonical", []string{"fmt", "--check", "sample.pert"}, "canonical", 0, func(t *testing.T) {
			cliWrite(t, "sample.pert", cliSource)
		}},
		{"fmt/rewritten", []string{"fmt", "sample.pert"}, "canonical", 0, func(t *testing.T) {
			cliWrite(t, "sample.pert", "fn  sample(){}\n")
		}},

		{"query/invalid", []string{"query", "--bad"}, "invalid_invocation", 2, nil},
		{"query/malformed_before_missing_lock", []string{"query", "symbol-at", "app::sample::sample"}, "invalid_invocation", 2, locked},
		{"query/missing", []string{"query", "definition", "app::sample::sample"}, "missing_prerequisite", 2, locked},
		{"query/unavailable", []string{"query", "definition", "app::sample::sample"}, "unavailable", 2, func(t *testing.T) {
			cliPackage(t, cliMac, "fn bad( {\n", "")
		}},
		{"query/absent", []string{"query", "definition", "app::sample::missing"}, "absent", 1, simple},
		{"query/absent_references", []string{"query", "references", "app::sample::missing"}, "absent", 1, simple},
		{"query/absent_view_loans", []string{"query", "view-loans", "app::sample::missing"}, "absent", 1, simple},
		{"query/absent_member_references", []string{"query", "references", "app::sample::Pair.missing"}, "absent", 1, func(t *testing.T) {
			cliPackage(t, cliMac, "struct Pair { first: u8 }\n", "")
		}},
		{"query/unknown_deadline_id", []string{"query", "test-ids"}, "invalid_invocation", 2, invalidDeadline},
		{"query/answered", []string{"query", "definition", "app::sample::sample"}, "answered", 0, simple},
		{"query/empty_collection", []string{"query", "callers", "app::sample::sample"}, "answered", 0, simple},
		{"query/test_ids", []string{"query", "test-ids"}, "answered", 0, func(t *testing.T) {
			cliWrite(t, "fixtures/negative/build.plan.json",
				`{"schema":"1.0","package":"app","toolchain":"test","targets":[{"id":"`+cliLinux+`"}]}`)
			cliWrite(t, "fixtures/negative/src/sample.pert", "fn a() -> u8 { return missing(); }\n")
			cliPackage(t, cliLinux, cliTest, `,"compile_fixtures":[{"path":"fixtures/negative"}],`+
				`"tests":{"deadlines":{"app/fixtures/negative":100,"app::sample::sample":100}}`)
		}},
		{"query/incomplete_test_ids", []string{"query", "test-ids"}, "answered", 0, func(t *testing.T) {
			cliPackage(t, cliMac, "fn bad( {\n", "")
		}},
		{"query/incomplete_references", []string{"query", "references", "app::sample::sample"}, "answered", 0, simple},
		{"query/incomplete_member_references", []string{"query", "references", "app::sample::Pair.first"}, "answered", 0, func(t *testing.T) {
			cliPackage(t, cliMac, "struct Pair { first: u8 }\n", "")
		}},
		{"query/empty_test_ids", []string{"query", "test-ids"}, "answered", 0, simple},
		{"query/current_internal_failure", []string{"query", "definition", "app::sample::sample"}, "internal_failure", 3, dependencies},

		{"plan/invalid", []string{"plan", "--bad"}, "invalid_invocation", 2, nil},
		{"plan/missing", []string{"plan"}, "missing_prerequisite", 2, locked},
		{"plan/missing_main", []string{"plan"}, "invalid_invocation", 2, invalidProduct},
		{"plan/unknown_deadline_id", []string{"plan"}, "invalid_invocation", 2, invalidDeadline},
		{"plan/write_lock_missing_main", []string{"plan", "--write-lock"}, "invalid_invocation", 2, func(t *testing.T) {
			locked(t)
			cliPlan(t, cliMac, executable)
		}},
		{"plan/internal_failure", []string{"plan", "--write-lock"}, "internal_failure", 3, func(t *testing.T) {
			locked(t)
			if err := os.Mkdir("build.lock.json", 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"plan/resolved", []string{"plan"}, "resolved", 0, simple},
		{"plan/write_lock", []string{"plan", "--write-lock"}, "resolved", 0, locked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := tc.args
			var envelope map[string]json.RawMessage
			t.Run("json", func(t *testing.T) {
				t.Chdir(t.TempDir())
				if tc.setup != nil {
					tc.setup(t)
				}
				out := cliProcess(t, bin, append(slices.Clone(args), "--json"), tc.exit)
				envelope = cliJSON(t, out, args, tc.outcome)
				cliEvidence(t, tc.name, envelope)
				if tc.name == "plan/write_lock_missing_main" {
					if _, err := os.Stat("build.lock.json"); !os.IsNotExist(err) {
						t.Fatalf("invalid plan published a lock: %v", err)
					}
				}
			})
			t.Run("text", func(t *testing.T) {
				t.Chdir(t.TempDir())
				if tc.setup != nil {
					tc.setup(t)
				}
				out := cliProcess(t, bin, args, tc.exit)
				cliText(t, out, args, tc.outcome, envelope)
			})
		})
	}
}

func cliProcess(t *testing.T, bin string, args []string, exit int) []byte {
	t.Helper()
	out, err := exec.Command(bin, args...).Output()
	status := 0
	var stderr []byte
	if err != nil {
		failure, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("start pert %v: %v", args, err)
		}
		status = failure.ExitCode()
		stderr = failure.Stderr
	}
	if status != exit {
		t.Fatalf("pert %v exited %d, want %d\n%s\n%s", args, status, exit, out, stderr)
	}
	return out
}

func cliWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func cliPackage(t *testing.T, target, source, extra string) {
	t.Helper()
	cliPlan(t, target, extra)
	cliWrite(t, "src/sample.pert", source)
	cliInvoke(t, []string{"plan", "--write-lock"}, 0)
}

func cliPlan(t *testing.T, target, extra string) {
	t.Helper()
	cliWrite(t, "build.plan.json", `{"schema":"1.0","package":"app","toolchain":"test","targets":[{"id":"`+target+`"}]`+extra+"}")
}

func cliInvoke(t *testing.T, args []string, exit int) []byte {
	t.Helper()
	var out bytes.Buffer
	if got := run(args, &out); got != exit {
		t.Fatalf("pert %v exited %d, want %d\n%s", args, got, exit, &out)
	}
	return out.Bytes()
}

func cliJSON(t *testing.T, out []byte, args []string, outcome string) map[string]json.RawMessage {
	t.Helper()
	if !utf8.Valid(out) || bytes.Count(out, []byte{'\n'}) != 1 || !bytes.HasSuffix(out, []byte{'\n'}) {
		t.Fatalf("V1 requires one UTF-8 result and one LF: %q", out)
	}
	d := json.NewDecoder(bytes.NewReader(out))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		t.Fatalf("result object: %v (%v)", token, err)
	}
	keys := strings.Fields("schema command selectors outcome plan_id input_hash configuration toolchain rule_set policy format targets diagnostics evidence end elapsed_ms")
	envelope := make(map[string]json.RawMessage, len(keys))
	for _, key := range keys {
		token, err := d.Token()
		if err != nil || token != key {
			t.Fatalf("V1 key %q: got %v (%v)", key, token, err)
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil || string(value) == "null" {
			t.Fatalf("V1 value %s: %s (%v)", key, value, err)
		}
		envelope[key] = value
	}
	if token, err := d.Token(); err != nil || token != json.Delim('}') {
		t.Fatalf("closing result object: %v (%v)", token, err)
	}
	if token, err := d.Token(); err != io.EOF {
		t.Fatalf("extra result data: %v (%v)", token, err)
	}
	cliEqual(t, "schema", envelope["schema"], "1.1")
	cliEqual(t, "command", envelope["command"], args[0])
	cliEqual(t, "outcome", envelope["outcome"], outcome)
	cliEqual(t, "selectors", envelope["selectors"], append(slices.Clone(args[1:]), "--json"))
	for _, key := range strings.Fields("plan_id input_hash toolchain rule_set configuration") {
		raw := envelope[key]
		if raw[0] == '{' {
			var unavailable map[string]string
			cliDecode(t, raw, &unavailable)
			reasons := strings.Fields("invalid_invocation plan_error missing_prerequisite not_requested stage_not_reached source_does_not_parse no_runner not_observable not_measured internal_failure")
			if len(unavailable) != 1 || !slices.Contains(reasons, unavailable["unavailable"]) {
				t.Errorf("V1 unavailable %s: %s", key, raw)
			}
			continue
		}
		var value string
		cliDecode(t, raw, &value)
		if key == "configuration" {
			if value != "debug" && value != "release" {
				t.Errorf("V1 configuration: %s", raw)
			}
			continue
		}
		digest, ok := strings.CutPrefix(value, "sha256:")
		if _, err := hex.DecodeString(digest); !ok || len(digest) != 64 || strings.ToLower(digest) != digest || err != nil {
			t.Errorf("V1, X28 %s digest: %s", key, raw)
		}
	}
	var format string
	cliDecode(t, envelope["format"], &format)
	if format != "canonical" && format != "not_canonical" && format != "unavailable" {
		t.Errorf("V1 format: %q", format)
	}
	for _, key := range []string{"targets", "diagnostics"} {
		var records []map[string]json.RawMessage
		cliDecode(t, envelope[key], &records)
	}
	var durations map[string]float64
	cliDecode(t, envelope["elapsed_ms"], &durations)
	var evidence map[string]json.RawMessage
	cliDecode(t, envelope["evidence"], &evidence)
	key := map[string]string{"check": "items", "test": "items", "fmt": "files", "query": "rows", "plan": "plan"}[args[0]]
	if key != "" && (evidence[key] == nil || string(evidence[key]) == "null") {
		t.Errorf("V19 requires %q in %s evidence: %s", key, args[0], envelope["evidence"])
	}
	for field := range evidence {
		if field != key && !(args[0] == "build" && field == "products") && !(outcome == "internal_failure" && field == "failure") {
			t.Errorf("V19 unexpected %q in %s evidence", field, args[0])
		}
	}
	if outcome == "internal_failure" {
		var failure struct{ Stage, Fingerprint, Replay string }
		cliDecode(t, evidence["failure"], &failure)
		if failure.Stage == "" || failure.Fingerprint == "" || failure.Replay != "pert "+strings.Join(args, " ") {
			t.Errorf("D22 failure evidence: %s", evidence["failure"])
		}
	}
	return envelope
}

// These checks distinguish the command paths that share an outcome.
func cliEvidence(t *testing.T, name string, envelope map[string]json.RawMessage) {
	t.Helper()
	var evidence, end map[string]json.RawMessage
	cliDecode(t, envelope["evidence"], &evidence)
	cliDecode(t, envelope["end"], &end)
	switch name {
	case "check/clean_match":
		var policy map[string]json.RawMessage
		cliDecode(t, envelope["policy"], &policy)
		cliEqual(t, "policy.report", policy["report"], "clean_match")
	case "build/native_product":
		var products []struct{ Target, Product, Path, Digest string }
		cliDecode(t, evidence["products"], &products)
		var rawTargets []struct {
			Stages map[string]struct {
				Outcome  string
				Artifact json.RawMessage
			}
		}
		cliDecode(t, envelope["targets"], &rawTargets)
		if len(products) != 1 || len(rawTargets) != 1 {
			t.Fatalf("V31 product evidence: %s", evidence["products"])
		}
		product := products[0]
		stages := rawTargets[0].Stages
		if product.Target != cliMac || product.Product != "sample" ||
			product.Path != "build/"+cliMac+"/release/libsample.a" ||
			stages["link"].Outcome != "ok" || stages["exec"].Outcome != "not_requested" {
			t.Fatalf("X12, X23, V31: product %+v, stages %+v", product, stages)
		}
		cliEqual(t, "link.artifact", stages["link"].Artifact, product.Digest)
	case "test/native_pass", "test/assertion_failed", "test/no_runner":
		var items []struct {
			ID, Outcome, Reason string
			Entered             bool
		}
		cliDecode(t, evidence["items"], &items)
		if len(items) != 1 || items[0].ID != "app::sample::sample" {
			t.Fatalf("X9, X10 selected item: %s", evidence["items"])
		}
		item := items[0]
		if name == "test/no_runner" {
			if item.Outcome != "unavailable" || item.Entered || item.Reason == "" {
				t.Errorf("X10 missing runner evidence: %+v", item)
			}
		} else if !item.Entered || item.Outcome != map[string]string{"test/native_pass": "pass", "test/assertion_failed": "fail"}[name] {
			t.Errorf("X5, X10 execution evidence: %+v", item)
		}
	case "query/test_ids", "query/empty_test_ids", "query/incomplete_test_ids", "query/incomplete_references",
		"query/incomplete_member_references", "query/empty_collection", "query/absent_references", "query/absent_view_loans",
		"query/absent_member_references":
		var rows []struct{ ID string }
		cliDecode(t, evidence["rows"], &rows)
		if name == "query/test_ids" {
			if len(rows) != 2 || rows[0].ID != "app/fixtures/negative" || rows[1].ID != "app::sample::sample" {
				t.Fatalf("X29 discovered IDs: %s", evidence["rows"])
			}
		} else if len(rows) != 0 {
			t.Fatalf("D21 requires an empty collection: %s", evidence["rows"])
		}
		cliEqual(t, "end.complete", end["complete"], !strings.HasPrefix(name, "query/incomplete_") &&
			!strings.HasPrefix(name, "query/absent_"))
	case "fmt/not_canonical", "fmt/syntax_error":
		var diagnostics []struct{ Code string }
		cliDecode(t, envelope["diagnostics"], &diagnostics)
		if !slices.ContainsFunc(diagnostics, func(d struct{ Code string }) bool { return d.Code == "TOOL.0014" }) {
			t.Errorf("S5 formatting report missing: %s", envelope["diagnostics"])
		}
		var files []struct{ File, Status string }
		cliDecode(t, evidence["files"], &files)
		if len(files) != 1 || files[0].Status != "not_canonical" {
			t.Errorf("M28, V19 give per-file status to parseable files: %s", evidence["files"])
		}
	}
}

func cliText(t *testing.T, out []byte, args []string, outcome string, envelope map[string]json.RawMessage) {
	t.Helper()
	command := args[0]
	if !utf8.Valid(out) || !bytes.HasSuffix(out, []byte{'\n'}) {
		t.Fatalf("V25 requires LF-terminated UTF-8 records: %q", out)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) < 3 || lines[0] != "result 1.1 "+command+" "+outcome {
		t.Fatalf("V25 result line: %q", lines[0])
	}
	order := strings.Fields("plan policy rule exempt target diag item product row file failure time end")
	keys := map[string]string{
		"plan":    "id inputs config toolchain rules format selectors view",
		"policy":  "identity expected baseline rule_result report exemptions",
		"rule":    "rule target outcome subjects uncertain violations exempted",
		"exempt":  "rule target witness spans because",
		"target":  "target product build runner check emit link exec",
		"diag":    "code sev targets at span msg related rule fact subject witness rule_span because repair exempt path advice fixes id",
		"item":    "id kind selected_by target outcome reason entered trap deadline_ms stdout stderr occurrences diagnostics",
		"product": "target product path digest abi external_symbols native_libraries compiler_helpers",
		"row":     "kind id span scope data",
		"file":    "file status",
		"failure": "stage fingerprint target flags replay",
		"time":    "stage ms",
		"end":     "complete errors reports omitted more",
	}
	records := make(map[string][]map[string]json.RawMessage)
	previous := -1
	for _, line := range lines[1:] {
		fields := strings.Split(line, "\t")
		tag := fields[0]
		index := slices.Index(order, tag)
		if index < 0 || index < previous {
			t.Fatalf("V25 record out of order: %s", line)
		}
		previous = index
		values := make(map[string]json.RawMessage)
		keyOrder := strings.Fields(keys[tag])
		last := -1
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			keyIndex := slices.Index(keyOrder, key)
			var compact bytes.Buffer
			if !ok || keyIndex <= last || json.Compact(&compact, []byte(value)) != nil || compact.String() != value {
				t.Fatalf("V26 invalid field: %q", field)
			}
			last = keyIndex
			values[key] = json.RawMessage(value)
		}
		records[tag] = append(records[tag], values)
	}
	if len(records["plan"]) != 1 || len(records["end"]) != 1 {
		t.Fatalf("V25 requires one plan and one end: %s", out)
	}
	if envelope == nil {
		return // The JSON case already reported the invocation or schema failure.
	}
	plan := records["plan"][0]
	selectors, err := json.Marshal(args[1:])
	if err != nil {
		t.Fatal(err)
	}
	cliSameValue(t, "selectors", plan["selectors"], selectors)
	for _, pair := range strings.Fields("id:plan_id inputs:input_hash config:configuration toolchain:toolchain rules:rule_set format:format") {
		textKey, jsonKey, _ := strings.Cut(pair, ":")
		cliSameValue(t, textKey, plan[textKey], envelope[jsonKey])
	}
	var end map[string]json.RawMessage
	cliDecode(t, envelope["end"], &end)
	for key, value := range end {
		cliSameValue(t, key, records["end"][0][key], value)
	}
	var evidence map[string]json.RawMessage
	cliDecode(t, envelope["evidence"], &evidence)
	switch command {
	case "plan":
		cliSameValue(t, "view", plan["view"], evidence["plan"])
	}
	for _, pair := range strings.Fields("item:items product:products file:files row:rows failure:failure") {
		tag, jsonKey, _ := strings.Cut(pair, ":")
		var rows []map[string]json.RawMessage
		if value := evidence[jsonKey]; value != nil {
			if tag == "failure" {
				var row map[string]json.RawMessage
				cliDecode(t, value, &row)
				rows = append(rows, row)
			} else {
				cliDecode(t, value, &rows)
			}
		}
		if len(records[tag]) != len(rows) {
			t.Errorf("X17 %s records: have %d, want %d", tag, len(records[tag]), len(rows))
			continue
		}
		for i, row := range rows {
			for key, value := range row {
				cliSameValue(t, tag+" "+key, records[tag][i][key], value)
			}
		}
	}
}

func cliDecode(t *testing.T, raw json.RawMessage, value any) {
	t.Helper()
	if err := json.Unmarshal(raw, value); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}

func cliEqual(t *testing.T, key string, raw json.RawMessage, want any) {
	t.Helper()
	expected, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	cliSameValue(t, key, raw, expected)
}

func cliSameValue(t *testing.T, key string, text, wire json.RawMessage) {
	t.Helper()
	if len(text) == 0 {
		switch string(wire) {
		case `""`, "[]", "{}", "null":
			return // V27 allows empty or absent values to be omitted in text.
		}
		t.Errorf("%s missing, want %s", key, wire)
		return
	}
	var got, want any
	cliDecode(t, text, &got)
	cliDecode(t, wire, &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %s, want %s", key, text, wire)
	}
}
