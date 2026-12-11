package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/result"
)

func TestPinnedExternSignatures(t *testing.T) {
	tc := fixtureToolchain(t)
	const source = `@unsafe_call("the caller supplies a valid size")
@authority(none)
extern(C, "fixture_size") fn get_size(n: usize) -> u64;
`
	const assume = "@assume_abi(\"the C fixture owns this symbol\")\n"
	const catalog = `{"schema":"1.0","targets":{"aarch64-apple-darwin":[
  {"symbol":"fixture_size","calling_convention":"darwin-arm64","params":["u64"],"result":"u64"}
]}}`
	for _, tt := range []struct {
		name, src, binding, outcome, code string
	}{
		{"normalized match", source, catalog, "satisfied", ""},
		{"type mismatch", source, strings.Replace(catalog, `["u64"]`, `["i64"]`, 1), "violated", "ABI.0003"},
		{"convention mismatch with assumption", assume + source, strings.Replace(catalog, "darwin-arm64", "sysv-x86_64", 1), "violated", "ABI.0003"},
		{"deployment unavailable", source, strings.Replace(catalog, `"result":"u64"`, `"result":"u64","min_os":"14.0"`, 1), "violated", "TARGET.0001"},
		{"missing signature", source, "", "violated", "ABI.0004"},
		{"project assumption", assume + source, "", "satisfied", ""},
		{"malformed catalog", assume + source, `{"schema":"1.0","targets":null}`, "missing_prerequisite", "TARGET.0003"},
		{"platform signature", strings.Replace(strings.Replace(source, "fixture_size", "abort", 1), "(n: usize) -> u64", "()", 1), "", "satisfied", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			bindings := ""
			if tt.binding != "" {
				bindings = `,"bindings":["fixture.bindings.json"]`
				writeFile(t, filepath.Join(dir, "fixture.bindings.json"), tt.binding)
			}
			writeFile(t, filepath.Join(dir, "build.plan.json"),
				`{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"test"`+bindings+`}`)
			if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "src", "api.pert"), tt.src)
			writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
			r := Check(dir)
			if r.Outcome != tt.outcome {
				t.Fatalf("outcome %s, want %s: %+v", r.Outcome, tt.outcome, r.Diagnostics)
			}
			if tt.code != "" && (len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != tt.code ||
				r.Diagnostics[0].Target != darwinARM64) {
				t.Fatalf("expected %s on %s: %+v", tt.code, darwinARM64, r.Diagnostics)
			}
		})
	}
}

func TestMissingPlatformSignaturesIsTargetScoped(t *testing.T) {
	tc := fixtureToolchain(t)
	tc.Root = t.TempDir()
	if err := os.CopyFS(tc.Root, os.DirFS(os.Getenv("PERT_TOOLCHAIN_ROOT"))); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", tc.Root)
	const linux, windows = "x86_64-unknown-linux-gnu", "x86_64-pc-windows-msvc"
	if err := os.Remove(filepath.Join(tc.Root, "targets", linux, "bindings.json")); err != nil {
		t.Fatal(err)
	}
	dir := packageCopy(t, "ok", func(name, text string) string {
		if name == "build.plan.json" {
			return strings.Replace(text, `"targets": [`, `"targets": [{"id":"`+linux+`"},{"id":"`+windows+`"},`, 1)
		}
		return text
	})
	// Pin the incomplete tree itself so the failure comes from G13.
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	r := Check(dir)
	if r.Outcome != "missing_prerequisite" || r.End.Complete || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "TARGET.0003" || r.Diagnostics[0].Target != linux {
		t.Fatalf("outcome %s, diagnostics %+v", r.Outcome, r.Diagnostics)
	}
	if len(r.Targets) != 3 {
		t.Fatalf("expected all three targets, got %d", len(r.Targets))
	}
	for _, item := range r.Targets {
		target := item.(result.Target)
		stage := target.Stages.Check
		if target.Target == linux && stage.Reason != "missing_prerequisite" ||
			target.Target != linux && stage.Outcome != "ok" {
			t.Errorf("%s: %+v", target.Target, stage)
		}
	}
}

// G13, J17: an invalid section of a package catalog makes only its own
// target's signature evidence unavailable; a target whose section is valid
// is still checked.
func TestInvalidCatalogSectionIsTargetScoped(t *testing.T) {
	tc := fixtureToolchain(t)
	const linux = "x86_64-unknown-linux-gnu"
	const linuxEntry = `{"symbol":"fixture_size","calling_convention":"sysv-x86_64","params":["u64"],"result":"u64"}`
	catalog := `{"schema":"1.0","targets":{"aarch64-apple-darwin":[
  {"symbol":"fixture_size","calling_convention":"darwin-arm64","params":["u64"],"result":"u64"}
],"` + linux + `":[` + linuxEntry + `,` + linuxEntry + `]}}`
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "fixture.bindings.json"), catalog)
	writeFile(t, filepath.Join(dir, "build.plan.json"),
		`{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin"},{"id":"`+linux+`"}],"toolchain":"test","bindings":["fixture.bindings.json"]}`)
	if err := os.Mkdir(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "src", "api.pert"), `@unsafe_call("the caller supplies a valid size")
@authority(none)
extern(C, "fixture_size") fn get_size(n: usize) -> u64;
`)
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	r := Check(dir)
	if r.Outcome != "missing_prerequisite" || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "TARGET.0003" || r.Diagnostics[0].Target != linux {
		t.Fatalf("outcome %s, diagnostics %+v", r.Outcome, r.Diagnostics)
	}
	for _, item := range r.Targets {
		target := item.(result.Target)
		stage := target.Stages.Check
		if target.Target == linux && stage.Reason != "missing_prerequisite" ||
			target.Target != linux && stage.Outcome != "ok" {
			t.Errorf("%s: %+v", target.Target, stage)
		}
	}
}
