package driver

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
)

const linuxDeclarationTarget = "x86_64-unknown-linux-gnu"

const declarationLayoutSource = `
const N: usize = if target::os == target::Os::Macos { sizeof(usize) } else { alignof(u32) };
const BYTES: [u8; N] = [3u8; N];
struct Record { bytes: [u8; COUNT], padding: [u8; offsetof(Pair, word)] }
const COUNT: usize = len(Pair(prefix: [0u8; N], word: 0u8).prefix);
enum Payload { Bytes([u8; sizeof(Record)]), Empty }
struct Pair { prefix: [u8; N], word: u8 }
fn keep(bytes: [u8; alignof(usize)]) -> [u8; sizeof(usize)] { return move(bytes); }
fn target_bytes() -> [u8; N] {
    return if target::os == target::Os::Macos { [BYTES[0usize]; 8] } else { [BYTES[0usize]; 4] };
}
@export("record_length")
fn record_length() -> u32 {
    let fixed = keep([0u8; 8]);
    let record = Record(bytes: target_bytes(), padding: [fixed[0usize]; N]);
    return low_bits<u32>(len(record.bytes) * 100 + sizeof(Record)) + convert<u32>(record.bytes[0usize]);
}
`

func declarationLayoutPackage(t *testing.T) string {
	return packageWithDeclarationLayout(t, declarationLayoutSource)
}

func packageWithDeclarationLayout(t *testing.T, src string) string {
	t.Helper()
	tc := fixtureToolchain(t)
	dir := packageCopy(t, "ok", func(name, text string) string {
		switch name {
		case "build.plan.json":
			return `{"schema":"1.0","package":"app","toolchain":"test",
                "targets":[{"id":"x86_64-unknown-linux-gnu"},{"id":"aarch64-apple-darwin"}],
                "products":[{"kind":"static_library","name":"layout","entry":"app::a"}]}`
		case "src/a.pert":
			return src
		}
		return text
	})
	writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
	return dir
}

// T9, T17, T29, G9, I19: the same declaration is typed with each
// target's layout and pinned constants.
func TestDeclarationLayoutPerTarget(t *testing.T) {
	dir := declarationLayoutPackage(t)
	r := Check(dir)
	if r.Outcome != "satisfied" || !r.End.Complete || len(r.Diagnostics) != 0 || len(r.Targets) != 2 {
		t.Fatalf("check: %s, %+v, %v", r.Outcome, r.Targets, r.Diagnostics)
	}
	for _, item := range r.Targets {
		target := item.(result.Target)
		if target.Stages.Check.Outcome != "ok" {
			t.Errorf("%s: %+v", target.Target, target.Stages.Check)
		}
	}
	for _, tc := range []struct{ target, want string }{
		{darwinARM64, "[u8; 8]"},
		{linuxDeclarationTarget, "[u8; 4]"},
	} {
		offset := strings.Index(declarationLayoutSource, "[u8; offsetof(Pair, word)]")
		q := Query(dir, []string{"type-at", "--target", tc.target, "--path", "app/src/a.pert",
			"--digest", plan.FileDigest([]byte(declarationLayoutSource)), "--offset", strconv.Itoa(offset)})
		rows := q.Evidence.(queryEvidence).Rows
		if q.Outcome != "answered" || len(rows) != 1 || rows[0].Data["type"] != tc.want {
			t.Errorf("%s: want %s, got %s %v", tc.target, tc.want, q.Outcome, rows)
		}
	}
	writeFile(t, filepath.Join(dir, "src", "negative.pert"), `
fn length_is_eight(bytes: [u8; if target::os == target::Os::Macos { sizeof(usize) } else { alignof(u32) }]) -> [u8; 8] {
    return move(bytes);
}
`)
	r = Check(dir)
	if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "TYPE.0001" || r.Diagnostics[0].Target != linuxDeclarationTarget {
		t.Fatalf("expected one Linux type mismatch: %s, %v", r.Outcome, r.Diagnostics)
	}
}

func TestDeclarationLayoutSelectedLengthFailure(t *testing.T) {
	dir := declarationLayoutPackage(t)
	writeFile(t, filepath.Join(dir, "src", "negative.pert"), `
fn f(bytes: read [u8; if [target::os] == [target::Os::Macos] { sizeof(usize) } else { sizeof(Bytes) }]) -> usize {
    return len(bytes);
}
`)
	r := Check(dir)
	if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "TYPE.0012" || r.Diagnostics[0].Target != linuxDeclarationTarget {
		t.Fatalf("expected one Linux layout error: %s, %v", r.Outcome, r.Diagnostics)
	}
}

// Q32: a required operation that fails on one target is reported at its
// defining constant once, even when a declaration length depends on it.
func TestDeclarationLayoutConstantFailure(t *testing.T) {
	dir := declarationLayoutPackage(t)
	writeFile(t, filepath.Join(dir, "src", "negative.pert"), `
const LENGTH: usize = if target::os == target::Os::Macos { sizeof(usize) / 0 } else { 8 };
struct Failure { bytes: [u8; LENGTH] }
`)
	r := Check(dir)
	if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != 1 ||
		r.Diagnostics[0].Code != "CONST.0003" || r.Diagnostics[0].Target != darwinARM64 {
		t.Fatalf("expected one Darwin constant failure: %s, %v", r.Outcome, r.Diagnostics)
	}
}

func TestDeclarationLayoutCycle(t *testing.T) {
	dir := declarationLayoutPackage(t)
	writeFile(t, filepath.Join(dir, "src", "negative.pert"), `
const LENGTH: usize = sizeof(Cycle);
struct Cycle { bytes: [u8; LENGTH] }
`)
	r := Check(dir)
	if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != 2 ||
		r.Diagnostics[0].Code != "CONST.0001" || r.Diagnostics[1].Code != "CONST.0001" ||
		r.Diagnostics[0].Target == r.Diagnostics[1].Target {
		t.Fatalf("expected one layout cycle per target: %s, %v", r.Outcome, r.Diagnostics)
	}
}

// T9, T17, T29, D6: the two lengths share one layout cycle per target;
// an independent invalid layout query still has its own diagnostic.
func TestMutualDeclarationLayoutCycle(t *testing.T) {
	dir := declarationLayoutPackage(t)
	writeFile(t, filepath.Join(dir, "src", "negative.pert"), `
struct A { b: [u8; sizeof(B)] }
struct B { a: [u8; sizeof(A)] }
struct Unsized { bytes: [u8; sizeof(Text)] }
`)
	r := Check(dir)
	if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != 4 {
		t.Fatalf("expected one cycle and one unsized layout per target: %s, %v", r.Outcome, r.Diagnostics)
	}
	counts := make(map[[2]string]int)
	for _, d := range r.Diagnostics {
		counts[[2]string{d.Target, d.Code}]++
	}
	for _, target := range []string{darwinARM64, linuxDeclarationTarget} {
		for _, code := range []string{"CONST.0001", "TYPE.0012"} {
			if counts[[2]string{target, code}] != 1 {
				t.Errorf("expected one %s on %s: %v", code, target, r.Diagnostics)
			}
		}
	}
}

// I7, X12: native lowering uses the host's evaluated array types and
// aggregate constant even though the plan lists Linux first.
func TestDeclarationLayoutNative(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native execution requires arm64 macOS")
	}
	xcrun, _, err := nativeSDK()
	if err != nil {
		t.Skip(err)
	}
	dir := declarationLayoutPackage(t)
	harness := filepath.Join(dir, "harness.c")
	writeFile(t, harness, `#include <stdint.h>
uint32_t record_length(void);
int main(void) { return record_length() != 819; }
`)
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			r := Build(dir, []string{"--config", config})
			if r.Outcome != "built" {
				t.Fatalf("build: %s, %v", r.Outcome, r.Diagnostics)
			}
			lib := filepath.Join(dir, "build", darwinARM64, config, "liblayout.a")
			exe := filepath.Join(t.TempDir(), "harness")
			runBuildTestCommand(t, xcrun, "clang", harness, lib, "-o", exe)
			runBuildTestCommand(t, exe)
		})
	}
}
