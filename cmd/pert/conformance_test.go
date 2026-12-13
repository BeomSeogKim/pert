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
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"pert/internal/plan"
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
	const typedSource = "fn sample(x: u32) -> u32 { return x + 2; }\n"
	typed := func(t *testing.T) { cliPackage(t, cliMac, typedSource, "") }
	typeAt := func(source, digest, token string) []string {
		if digest == "" {
			digest = plan.FileDigest([]byte(source))
		}
		return []string{"query", "type-at", "--path", "app/src/sample.pert", "--digest", digest,
			"--offset", strconv.Itoa(strings.Index(source, token))}
	}
	const illTypedSource = "fn sample() -> u8 { return missing(); }\n"
	const typeMismatch = "fn sample() -> u8 { return true; }\n"
	illTyped := func(t *testing.T) { cliPackage(t, cliMac, illTypedSource, "") }
	stdCatalog := func(t *testing.T) {
		root := t.TempDir()
		if err := os.CopyFS(root, os.DirFS(filepath.Join(data, "toolchain"))); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PERT_TOOLCHAIN_ROOT", root)
		cliWrite(t, filepath.Join(root, "components.json"), `{"compiler":"bin","stdlib":"stdlib"}`)
		cliWrite(t, filepath.Join(root, "stdlib", "query.json"), `[{"name":"thread::join",
			"declarations":["thread::join(move(task))"],"signatures":["thread::join(move(task)) -> T"],
			"contracts":{"trap_conditions":"none directly","allocation":"adapter and cleanup costs (H18)",
				"authority":"no grant required","constant_eligible":false,"trusted_only":false},
			"documentation":"Wait for and consume a scoped task.","examples":["thread::join(move(task))"]}]`)
		simple(t)
	}
	violated := func(t *testing.T) {
		cliPackage(t, cliMac, "fn a() -> u8 { return missing(); }\n", "")
	}
	const unsupportedSource = `
fn reader(xs: read Slice<View<Bytes>>) { _ = len(xs); }
fn b() {
    let call_reader = reader;
    let bytes = [0u8];
    var views = [bytes[..]];
    split_write(write views[..], 1usize) as left, _ {
        call_reader(left);
    } else {}
}
`
	unsupported := func(t *testing.T) {
		cliPackage(t, cliMac, "fn a() -> u8 { return missing(); }\n"+unsupportedSource, "")
	}
	locked := func(t *testing.T) {
		simple(t)
		if err := os.Remove("build.lock.json"); err != nil {
			t.Fatal(err)
		}
	}
	missingDependency := func(t *testing.T) {
		// The fixture declares and pins ../core, whose exact sibling is absent.
		t.Chdir(filepath.Join(data, "deps"))
	}
	const executable = `,"products":[{"kind":"executable","name":"sample","entry":"app::sample"}]`
	const executables = `,"products":[{"kind":"executable","name":"sample","entry":"app::sample"},{"kind":"executable","name":"other","entry":"app::other"}]`
	const runZero = "fn main() -> u8 { return 0; }\n"
	const benchBody = "@bench\nfn checksum(input: read Bytes) -> u64 { return convert<u64>(input[0]); }\n"
	runPackage := func(t *testing.T, source string) {
		cliPackage(t, cliMac, source, executable)
	}
	benchPackage := func(t *testing.T, source, checksum, options string) {
		cliWrite(t, "fixture.bin", "abc")
		cliPackage(t, cliMac, source, `,"benchmarks":[{"id":"bytes","function":"app::sample::checksum","fixture":"fixture.bin",`+
			`"fixture_digest":"sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",`+
			`"checksum":"`+checksum+`","unit":"byte","units":3,"warmup":1,"samples":3,"batch":2048`+options+` }]`)
	}
	benchAgainst := func(t *testing.T, options string) {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir("other", 0o755); err != nil {
			t.Fatal(err)
		}
		t.Chdir(filepath.Join(dir, "other"))
		benchPackage(t, benchBody+"fn second() {}\n", "97", options)
		t.Chdir(dir)
	}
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
	nativeBench := func(t *testing.T) {
		if os.Getenv("PERT_TEST_BENCH") != "1" {
			t.Skip("set PERT_TEST_BENCH=1 to execute native benchmark samples")
		}
		native(t)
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
		{"check/missing_dependency", []string{"check", "--config", "release"}, "missing_prerequisite", 2, missingDependency},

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
		{"build/missing_dependency", []string{"build", "--config", "release"}, "missing_prerequisite", 2, missingDependency},

		{"run/invalid", []string{"run", "--bad"}, "invalid_invocation", 2, nil},
		{"run/ambiguous", []string{"run"}, "invalid_invocation", 2, func(t *testing.T) {
			cliWrite(t, "src/other.pert", runZero)
			cliPackage(t, cliMac, runZero, executables)
		}},
		{"run/missing", []string{"run"}, "missing_prerequisite", 2, func(t *testing.T) {
			runPackage(t, runZero)
			if err := os.Remove("build.lock.json"); err != nil {
				t.Fatal(err)
			}
		}},
		{"run/unsupported", []string{"run"}, "unsupported", 2, func(t *testing.T) {
			runPackage(t, runZero+unsupportedSource)
		}},
		{"run/violated", []string{"run"}, "violated", 1, func(t *testing.T) {
			runPackage(t, "fn main() -> u8 { return missing(); }\n")
		}},
		{"run/bad_entry_signature", []string{"run"}, "violated", 1, func(t *testing.T) {
			runPackage(t, "fn main() -> u64 { return 0; }\n")
		}},
		{"run/missing_dependency", []string{"run"}, "invalid_invocation", 2, missingDependency},
		{"run/internal_failure", []string{"run"}, "internal_failure", 3, func(t *testing.T) {
			native(t)
			runPackage(t, runZero)
			t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
		}},
		{"run/emission_failure", []string{"run"}, "build_failed", 1, func(t *testing.T) {
			native(t)
			runPackage(t, runZero)
			rejectEmit(t)
		}},
		{"run/exited_zero", []string{"run", "other", "--", "--json", "--config", "child"}, "exited_zero", 0, func(t *testing.T) {
			native(t)
			cliWrite(t, "src/other.pert", runZero)
			cliPackage(t, cliMac, "fn main() -> u8 { return 19; }\n", executables)
		}},
		{"run/exited_nonzero", []string{"run", "--config", "release"}, "exited_nonzero", 1, func(t *testing.T) {
			native(t)
			runPackage(t, "fn main() -> u8 { return 7; }\n")
		}},
		{"run/trapped", []string{"run", "--config", "release"}, "trapped", 1, func(t *testing.T) {
			native(t)
			runPackage(t, "fn main() -> u8 { assert(false); return 0; }\n")
		}},
		{"run/abnormal", []string{"run"}, "abnormal", 1, func(t *testing.T) {
			native(t)
			runPackage(t, `@unsafe_call("The caller accepts process termination.")
@authority(none)
extern(C, "abort") fn stop();
@trusted("The entry intentionally tests host termination.")
fn main() -> u8 { stop(); return 0; }
`)
		}},
		{"run/timeout", []string{"run", "--timeout-ms", "100"}, "timeout", 1, func(t *testing.T) {
			native(t)
			runPackage(t, "fn main() -> u8 { while true {} return 0; }\n")
		}},
		{"run/launch_failed", []string{"run"}, "launch_failed", 2, func(t *testing.T) {
			native(t)
			runPackage(t, "fn main(network: Network) -> u8 { return 0; }\n")
		}},
		{"run/optional_grant", []string{"run"}, "exited_zero", 0, func(t *testing.T) {
			native(t)
			runPackage(t, `fn main(network: Option<Network>) -> u8 {
    match network { None => { return 0; }, Some(_) => { return 1; } }
}
`)
		}},

		{"bench/invalid", []string{"bench", "--margin", "0.1"}, "invalid_invocation", 2, nil},
		{"bench/unknown_id", []string{"bench", "other"}, "invalid_invocation", 2, func(t *testing.T) {
			benchPackage(t, benchBody, "97", "")
		}},
		{"bench/fixture_digest", []string{"bench"}, "invalid_invocation", 2, func(t *testing.T) {
			benchPackage(t, benchBody, "97", "")
			cliWrite(t, "fixture.bin", "def")
		}},
		{"bench/missing", []string{"bench"}, "missing_prerequisite", 2, func(t *testing.T) {
			benchPackage(t, benchBody, "97", "")
			if err := os.Remove("fixture.bin"); err != nil {
				t.Fatal(err)
			}
		}},
		{"bench/unsupported", []string{"bench"}, "unsupported", 2, func(t *testing.T) {
			benchPackage(t, benchBody+unsupportedSource, "97", "")
		}},
		{"bench/violated", []string{"bench"}, "violated", 1, func(t *testing.T) {
			benchPackage(t, benchBody+"fn a() -> u8 { return missing(); }\n", "97", "")
		}},
		{"bench/bad_signature", []string{"bench"}, "violated", 1, func(t *testing.T) {
			benchPackage(t, "@bench\nfn checksum(input: read Bytes) -> u8 { return 97; }\n", "97", "")
		}},
		{"bench/missing_dependency", []string{"bench"}, "invalid_invocation", 2, missingDependency},
		{"bench/internal_failure", []string{"bench"}, "internal_failure", 3, func(t *testing.T) {
			native(t)
			benchPackage(t, benchBody, "97", "")
			t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "absent"))
		}},
		{"bench/fixture_symlink", []string{"bench"}, "missing_prerequisite", 2, func(t *testing.T) {
			benchPackage(t, benchBody, "97", "")
			if err := os.Rename("fixture.bin", "other.bin"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("other.bin", "fixture.bin"); err != nil {
				t.Fatal(err)
			}
		}},
		{"bench/emission_failure", []string{"bench"}, "build_failed", 1, func(t *testing.T) {
			native(t)
			benchPackage(t, benchBody, "97", "")
			rejectEmit(t)
		}},
		{"bench/checksum_mismatch", []string{"bench", "bytes"}, "checksum_mismatch", 1, func(t *testing.T) {
			nativeBench(t)
			benchPackage(t, benchBody, "98", "")
		}},
		{"bench/measured", []string{"bench"}, "measured", 0, func(t *testing.T) {
			nativeBench(t)
			benchPackage(t, benchBody, "97", "")
		}},
		{"bench/allocation", []string{"bench", "--instrument", "allocation"}, "measured", 0, func(t *testing.T) {
			nativeBench(t)
			benchPackage(t, benchBody, "97", "")
		}},
		{"bench/inconclusive", []string{"bench", "--against-config", "release", "--seed", "17"}, "inconclusive", 0, func(t *testing.T) {
			nativeBench(t)
			benchPackage(t, benchBody, "97", "")
		}},
		{"bench/protocol_mismatch", []string{"bench", "--against", "other"}, "invalid_invocation", 2, func(t *testing.T) {
			benchPackage(t, benchBody, "97", `,"margin":0.1`)
			benchAgainst(t, `,"margin":0.2`)
		}},
		{"bench/compared", []string{"bench", "--against", "other", "--seed", "17"}, "compared", 0, func(t *testing.T) {
			nativeBench(t)
			benchPackage(t, benchBody, "97", `,"margin":1e100`)
			benchAgainst(t, `,"margin":1e100`)
		}},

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
		{"test/missing_dependency", []string{"test", "--config", "release"}, "missing_prerequisite", 2, missingDependency},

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
		{"query/type_at_expr", typeAt(typedSource, "", "2;"), "answered", 0, typed},
		{"query/type_at_binding", typeAt(typedSource, "", "x:"), "answered", 0, typed},
		{"query/absent_type_at", typeAt(typedSource, "", "fn"), "absent", 1, typed},
		{"query/type_at_ill_typed", typeAt(illTypedSource, "", "missing"), "unavailable", 2, illTyped},
		{"query/type_at_uncertain", typeAt(typeMismatch, "", "true"), "answered", 0, func(t *testing.T) {
			cliPackage(t, cliMac, typeMismatch, "")
		}},
		{"query/type_at_stale", typeAt(typedSource, plan.FileDigest(nil), "2"), "invalid_invocation", 2, typed},
		{"query/type_at_id", []string{"query", "type-at", "app::sample::sample"}, "invalid_invocation", 2, simple},
		{"query/ir", []string{"query", "ir", "--config", "release", "app::sample::sample"}, "answered", 0, typed},
		{"query/absent_ir", []string{"query", "ir", "app::sample::missing"}, "absent", 1, typed},
		{"query/ir_ill_typed", []string{"query", "ir", "app::sample::sample"}, "unavailable", 2, illTyped},
		{"query/asm", []string{"query", "asm", "--config", "release", "app::sample::sample"}, "answered", 0, func(t *testing.T) {
			native(t)
			if err := exec.Command("xcrun", "--find", "llvm-objdump").Run(); err != nil {
				t.Skip("llvm-objdump unavailable")
			}
			typed(t)
		}},
		{"query/asm_cross_target", []string{"query", "asm", "app::sample::sample"}, "unavailable", 2, func(t *testing.T) {
			cliPackage(t, cliLinux, cliSource, "")
		}},
		{"query/asm_missing_sdk", []string{"query", "asm", "app::sample::sample"}, "missing_prerequisite", 2, func(t *testing.T) {
			typed(t)
			t.Setenv("PATH", t.TempDir())
		}},
		{"query/std", []string{"query", "std", "thread::join"}, "answered", 0, stdCatalog},
		{"query/absent_std", []string{"query", "std", "thread::missing"}, "absent", 1, stdCatalog},
		{"query/std_unpinned", []string{"query", "std", "thread::join"}, "unavailable", 2, simple},
		{"query/std_tampered", []string{"query", "std", "thread::join"}, "missing_prerequisite", 2, func(t *testing.T) {
			stdCatalog(t)
			cliWrite(t, filepath.Join(os.Getenv("PERT_TOOLCHAIN_ROOT"), "stdlib", "query.json"), "[]")
		}},
		{"query/std_invalid", []string{"query", "std", "load_be"}, "invalid_invocation", 2, simple},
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
		{"query/missing_dependency", []string{"query", "definition", "app::sample::sample"}, "missing_prerequisite", 2, missingDependency},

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
				out := cliProcess(t, bin, cliJSONArgs(args), tc.exit)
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

func cliJSONArgs(args []string) []string {
	if i := slices.Index(args, "--"); args[0] == "run" && i > 0 {
		return slices.Insert(slices.Clone(args), i, "--json")
	}
	return append(slices.Clone(args), "--json")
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
	cliEqual(t, "selectors", envelope["selectors"], cliJSONArgs(args)[1:])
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
	key := map[string]string{"check": "items", "test": "items", "fmt": "files", "query": "rows", "plan": "plan", "run": "run", "bench": "bench"}[args[0]]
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
	if strings.HasSuffix(name, "/missing_dependency") {
		var diagnostics []struct{ Code string }
		cliDecode(t, envelope["diagnostics"], &diagnostics)
		var codes []string
		for _, d := range diagnostics {
			codes = append(codes, d.Code)
		}
		want := []string{"PLAN.0020"}
		switch name {
		case "run/missing_dependency":
			want = append(want, "TOOL.0001") // The plan declares no executable.
		case "bench/missing_dependency":
			want = append(want, "BENCH.0004") // The plan declares no benchmarks.
		}
		slices.Sort(codes)
		slices.Sort(want)
		if !slices.Equal(codes, want) || evidence["failure"] != nil {
			t.Fatalf("J45, V4: missing dependency diagnostics %s, want %v; failure %s", envelope["diagnostics"], want, evidence["failure"])
		}
	}
	switch name {
	case "run/exited_zero", "run/exited_nonzero", "run/trapped", "run/abnormal", "run/timeout", "run/launch_failed":
		cliRunEvidence(t, name, evidence["run"], envelope["diagnostics"])
	case "bench/measured", "bench/allocation", "bench/checksum_mismatch", "bench/inconclusive", "bench/compared":
		cliBenchEvidence(t, name, evidence["bench"], envelope["diagnostics"])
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
		"query/absent_member_references", "query/absent_type_at", "query/absent_ir", "query/absent_std":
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
	case "query/type_at_expr", "query/type_at_binding", "query/type_at_ill_typed", "query/type_at_uncertain",
		"query/ir", "query/ir_ill_typed", "query/asm", "query/asm_cross_target", "query/std", "query/std_unpinned":
		cliLookupEvidence(t, name, evidence["rows"], end["complete"])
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
	order := strings.Fields("plan policy rule exempt target diag item product run bench row file failure time end")
	keys := map[string]string{
		"plan":    "id inputs config toolchain rules format selectors view",
		"policy":  "identity expected baseline rule_result report exemptions",
		"rule":    "rule target outcome subjects uncertain violations exempted",
		"exempt":  "rule target witness spans because",
		"target":  "target product build runner check emit link exec",
		"diag":    "code sev targets at span msg related rule fact subject witness rule_span because repair exempt path advice fixes id",
		"item":    "id kind selected_by target outcome reason entered trap deadline_ms stdout stderr occurrences diagnostics",
		"product": "target product path digest abi external_symbols native_libraries compiler_helpers",
		"run":     "attempted launched exit trap signal timeout stdout stderr",
		"bench":   "id target build unit units batch warmup checksum samples_ns stats allocation compare host",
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
	for _, pair := range strings.Fields("item:items product:products run:run bench:bench file:files row:rows failure:failure") {
		tag, jsonKey, _ := strings.Cut(pair, ":")
		var rows []map[string]json.RawMessage
		if value := evidence[jsonKey]; value != nil {
			if tag == "failure" || tag == "run" {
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
			if tag == "bench" {
				textRecord, err := json.Marshal(records[tag][i])
				if err != nil {
					t.Fatal(err)
				}
				cliBenchRecord(t, textRecord)
			}
			for key, value := range row {
				if tag == "bench" && (key == "samples_ns" || key == "stats" || key == "compare") {
					continue // Each encoding measures a new invocation.
				}
				cliSameValue(t, tag+" "+key, records[tag][i][key], value)
			}
		}
	}
}

func cliLookupEvidence(t *testing.T, name string, raw, complete json.RawMessage) {
	t.Helper()
	var rows []struct {
		Kind, Scope string
		ID, Span    json.RawMessage
		Data        map[string]json.RawMessage
	}
	cliDecode(t, raw, &rows)
	if len(rows) != 1 || !strings.HasPrefix(rows[0].Scope, "sha256:") {
		t.Fatalf("D20, V24 query row: %s", raw)
	}
	row := rows[0]
	data := row.Data
	switch name {
	case "query/type_at_expr", "query/type_at_binding":
		if row.Kind != "type-at" {
			t.Errorf("V24 row kind: %s", raw)
		}
		cliEqual(t, "type", data["type"], "u32")
	case "query/type_at_ill_typed":
		cliEqual(t, "type", data["type"], map[string]any{"unavailable": "not_observable"})
		cliEqual(t, "end.complete", complete, false)
	case "query/type_at_uncertain":
		cliEqual(t, "type", data["type"], "bool")
		cliEqual(t, "uncertainty", data["uncertainty"], "ill_typed_region")
		cliEqual(t, "end.complete", complete, false)
	case "query/ir":
		cliEqual(t, "stage", data["stage"], "pre_optimization")
		cliEqual(t, "id", row.ID, "app::sample::sample")
		var fn struct {
			Result string
			Params []struct{ Type string }
			Blocks []struct {
				Ops        []struct{ Op string }
				Terminator struct{ Op string }
			}
		}
		cliDecode(t, data["ir"], &fn)
		if fn.Result != "u32" || len(fn.Params) != 1 || fn.Params[0].Type != "u32" || len(fn.Blocks) != 1 ||
			len(fn.Blocks[0].Ops) != 2 || fn.Blocks[0].Ops[0].Op != "const" || fn.Blocks[0].Ops[1].Op != "add" ||
			fn.Blocks[0].Terminator.Op != "return" || !strings.HasSuffix(row.Scope, " "+cliMac+" release") {
			t.Errorf("C15 typed function IR: %s", raw)
		}
	case "query/ir_ill_typed":
		cliEqual(t, "reason", data["reason"], "check_failed")
	case "query/asm":
		cliEqual(t, "stage", data["stage"], "object_disassembly")
		cliEqual(t, "symbol", data["symbol"], "_app::sample::sample")
		var assembly string
		var ranges [][2]uint64
		cliDecode(t, data["assembly"], &assembly)
		cliDecode(t, data["instruction_ranges"], &ranges)
		if !strings.Contains(assembly, "ret") || len(ranges) == 0 || ranges[0][1] <= ranges[0][0] ||
			!strings.HasSuffix(row.Scope, " "+cliMac+" release") {
			t.Errorf("C15 addressed disassembly: %s", raw)
		}
	case "query/asm_cross_target":
		cliEqual(t, "reason", data["reason"], "unsupported_target")
	case "query/std":
		cliEqual(t, "id", row.ID, "thread::join")
		cliEqual(t, "documentation", data["documentation"], "Wait for and consume a scoped task.")
		for _, key := range []string{"declarations", "signatures", "contracts", "examples"} {
			if len(data[key]) == 0 {
				t.Errorf("D16 std row is missing %s: %s", key, raw)
			}
		}
	case "query/std_unpinned":
		cliEqual(t, "id", row.ID, map[string]any{"unavailable": "not_observable"})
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

func cliRunEvidence(t *testing.T, name string, raw, diagnostics json.RawMessage) {
	t.Helper()
	var run map[string]json.RawMessage
	cliDecode(t, raw, &run)
	cliEqual(t, "run.attempted", run["attempted"], true)
	cliEqual(t, "run.launched", run["launched"], name != "run/launch_failed")
	cliEqual(t, "run.timeout", run["timeout"], name == "run/timeout")
	unavailable := map[string]string{"unavailable": "not_observable"}
	want := map[string]any{"exit": unavailable, "trap": unavailable, "signal": unavailable}
	switch name {
	case "run/exited_zero":
		want["exit"] = 0
	case "run/exited_nonzero":
		want["exit"] = 7
	case "run/trapped":
		var trap struct {
			Kind string
			Span []json.RawMessage
		}
		cliDecode(t, run["trap"], &trap)
		if trap.Kind != "assert_failed" || len(trap.Span) != 3 {
			t.Errorf("X24 trap evidence: %s", run["trap"])
		}
		delete(want, "trap")
	case "run/abnormal":
		var signal string
		cliDecode(t, run["signal"], &signal)
		if signal == "" {
			t.Error("X24 abnormal termination lacks a signal")
		}
		delete(want, "signal")
	}
	for key, expected := range want {
		cliEqual(t, "run."+key, run[key], expected)
	}
	for _, key := range []string{"stdout", "stderr"} {
		if name == "run/launch_failed" {
			cliEqual(t, "run."+key, run[key], unavailable)
			continue
		}
		var stream struct {
			Digest string
			Bytes  int
		}
		cliDecode(t, run[key], &stream)
		if !strings.HasPrefix(stream.Digest, "sha256:") || len(stream.Digest) != 71 ||
			(key == "stderr" && name == "run/trapped" && stream.Bytes == 0) {
			t.Errorf("X15 run.%s: %s", key, run[key])
		}
	}
	code := map[string]string{"run/exited_nonzero": "TOOL.0005", "run/trapped": "TOOL.0006",
		"run/abnormal": "TOOL.0007", "run/timeout": "TOOL.0008", "run/launch_failed": "TEST.0004"}[name]
	if code != "" {
		cliRuntimeDiagnostic(t, diagnostics, code, []string{"run"})
	}
}

func cliBenchEvidence(t *testing.T, name string, raw, diagnostics json.RawMessage) {
	t.Helper()
	var records []json.RawMessage
	cliDecode(t, raw, &records)
	if len(records) != 1 {
		t.Fatalf("V19 benchmark records: %s", raw)
	}
	cliBenchRecord(t, records[0])
	var b map[string]json.RawMessage
	cliDecode(t, records[0], &b)
	switch name {
	case "bench/checksum_mismatch":
		cliEqual(t, "bench.samples_ns", b["samples_ns"], []int{})
		cliRuntimeDiagnostic(t, diagnostics, "BENCH.0003", []string{"bench", "bytes"})
	case "bench/measured":
		cliEqual(t, "bench.compare", b["compare"], map[string]string{"unavailable": "not_requested"})
		cliEqual(t, "bench.allocation", b["allocation"], map[string]string{"unavailable": "not_measured"})
	case "bench/allocation":
		cliEqual(t, "bench.allocation", b["allocation"], map[string]int{
			"attempts": 0, "successes": 0, "requested_bytes": 0, "granted_bytes": 0,
		})
	case "bench/compared", "bench/inconclusive":
		var comparison map[string]json.RawMessage
		cliDecode(t, b["compare"], &comparison)
		cliEqual(t, "bench.compare.seed", comparison["seed"], "17")
		var other string
		cliDecode(t, comparison["against"], &other)
		if len(other) != 71 || !strings.HasPrefix(other, "sha256:") || string(b["build"]) == string(comparison["against"]) {
			t.Errorf("C20 requires both build identities: %s", records[0])
		}
		var samples []int64
		cliDecode(t, comparison["samples_b_ns"], &samples)
		if len(samples) != 3 {
			t.Errorf("C30 paired samples: %s", comparison["samples_b_ns"])
		}
		var interval [2]float64
		cliDecode(t, comparison["interval"], &interval)
		if interval[0] > interval[1] {
			t.Errorf("C30 interval: %v", interval)
		}
		if name == "bench/compared" {
			cliEqual(t, "bench.compare.verdict", comparison["verdict"], "equivalent")
		} else {
			cliEqual(t, "bench.compare.verdict", comparison["verdict"], "inconclusive")
			cliEqual(t, "bench.compare.margin", comparison["margin"], map[string]string{"unavailable": "not_requested"})
			cliRuntimeDiagnostic(t, diagnostics, "BENCH.0005", []string{"bench", "bytes"})
		}
	}
}

func cliBenchRecord(t *testing.T, raw json.RawMessage) {
	t.Helper()
	var b map[string]json.RawMessage
	cliDecode(t, raw, &b)
	cliEqual(t, "bench.id", b["id"], "bytes")
	cliEqual(t, "bench.target", b["target"], cliMac)
	cliEqual(t, "bench.unit", b["unit"], "byte")
	cliEqual(t, "bench.units", b["units"], 3)
	cliEqual(t, "bench.warmup", b["warmup"], 1)
	cliEqual(t, "bench.batch", b["batch"], 2048)
	var samples []int64
	if len(b["samples_ns"]) != 0 {
		cliDecode(t, b["samples_ns"], &samples)
	}
	if len(samples) == 0 {
		cliEqual(t, "bench.stats", b["stats"], map[string]string{"unavailable": "not_measured"})
		return
	}
	if len(samples) != 3 {
		t.Fatalf("V22 samples: %s", b["samples_ns"])
	}
	slices.Sort(samples)
	cliEqual(t, "bench.stats", b["stats"], map[string]int64{"min": samples[0], "median": samples[1], "max": samples[2]})
}

func cliRuntimeDiagnostic(t *testing.T, raw json.RawMessage, code string, fact []string) {
	t.Helper()
	var records []struct {
		Code string
		Fact []string
	}
	cliDecode(t, raw, &records)
	matches := 0
	for _, d := range records {
		if d.Code == code && slices.Equal(d.Fact, fact) {
			matches++
		}
	}
	if matches != 1 {
		t.Errorf("V30 occurrences of %s for %v = %d, want 1", code, fact, matches)
	}
}
