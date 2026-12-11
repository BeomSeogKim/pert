package driver

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/plan"
)

const targetDiscriminants = `
struct CheckTags { verify: [u8; if checked_enum<Tag>(2usize) == Some(Tag::Size)
    && checked_enum<Tag>(4usize) == Some(Tag::Align)
    && checked_enum<Tag>(OFFSET) == Some(Tag::Offset)
    && checked_enum<Tag>(SYSTEM) == Some(Tag::System) { OFFSET } else { 1usize / 0 }] }
@repr(usize)
enum Tag {
    Size = sizeof(u16),
    Align = alignof(u32),
    Offset = offsetof(Packet, marker),
    System = if target::os == target::Os::Macos { 9 } else { 11 },
}
struct Packet { prefix: [u8; WIDTH], marker: u8 }
const WIDTH: usize = if target::os == target::Os::Macos { 8 } else { 5 };
const OFFSET: usize = if target::os == target::Os::Macos { 8 } else { 5 };
const SYSTEM: usize = if target::os == target::Os::Macos { 9 } else { 11 };

@export("tag_array_length")
fn tag_array_length() -> usize {
    let table = CheckTags(verify: [0u8; OFFSET]);
    return len(table.verify);
}

@export("classify_tag")
fn classify_tag(raw: u64) -> u32 {
    return match checked_enum<Tag>(raw) {
        Some(tag) => match tag { Tag::Size => 1, Tag::Align => 2, Tag::Offset => 3, Tag::System => 4 },
        None => 0,
    };
}
`

// T17, T21, T29, T36, G9, I19, K5: forward layout and pinned constants
// determine the values for each target. CheckTags observes all four values,
// so its failing arm is uncovered under F13.
func TestTargetDiscriminants(t *testing.T) {
	dir := packageWithDeclarationLayout(t, targetDiscriminants)
	r := Check(dir)
	if r.Outcome != "satisfied" || !r.End.Complete || len(r.Diagnostics) != 2 || len(r.Targets) != 2 {
		t.Fatalf("check: %s, %v, %v", r.Outcome, r.Targets, r.Diagnostics)
	}
	for _, d := range r.Diagnostics {
		span := d.Span.(diag.Span)
		if d.Code != "TARGET.0002" || targetDiscriminants[span.Start:span.End] != "1usize / 0" {
			t.Errorf("unexpected diagnostic: %+v", d)
		}
	}
	for _, target := range []string{darwinARM64, linuxDeclarationTarget} {
		offset := strings.Index(targetDiscriminants, "if target::os")
		q := Query(dir, []string{"type-at", "--target", target, "--path", "app/src/a.pert",
			"--digest", plan.FileDigest([]byte(targetDiscriminants)), "--offset", strconv.Itoa(offset)})
		rows := q.Evidence.(queryEvidence).Rows
		if q.Outcome != "answered" || len(rows) != 1 || rows[0].Data["type"] != "usize" {
			t.Errorf("%s discriminant type: %s, %v", target, q.Outcome, rows)
		}
	}
}

// T17, T21, T29, T36, G9, G10, I19, Q5: type each checked arm with
// the backing type, then enforce uniqueness and evaluate only selected arms.
func TestTargetDiscriminantDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, src, code, target, span string
	}{
		{"type", `@repr(u8) enum E { A = sizeof(u8) }`, "TYPE.0001", "", "sizeof(u8)"},
		{"duplicate", `@repr(usize) enum E { A = if target::os == target::Os::Macos { 2 } else { 1 }, B = 1 }`, "TYPE.0018", linuxDeclarationTarget, "B = 1"},
		{"range", `@repr(u8) enum E { A = if target::os == target::Os::Macos { 255 } else { 255u8 + 1 } }`, "CONST.0003", linuxDeclarationTarget, "255u8 + 1"},
		{"literal range", `@repr(u8) enum E { A = if target::os == target::Os::Macos { 255 } else { 256 } }`, "TYPE.0003", linuxDeclarationTarget, "256"},
		{"selected arm type", `@repr(u8) enum E { A = if target::os == target::Os::Macos { 1 } else { 2u16 } }`, "TYPE.0001", linuxDeclarationTarget, "2u16"},
		{"selected match arm type", `@repr(usize) enum E { A = match target::os == target::Os::Macos { true => 1, false => 2u8 } }`, "TYPE.0001", linuxDeclarationTarget, "2u8"},
		{"skipped ordinary arm", `@repr(usize) enum E { A = if true { 1 } else { alignof(Text) } }`, "TYPE.0012", "", "alignof(Text)"},
		{"inaccessible field", `import app::shape; @repr(usize) enum E { A = offsetof(shape::Packet, hidden) }`, "NAME.0003", "", "hidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := packageWithDeclarationLayout(t, tc.src)
			if tc.name == "inaccessible field" {
				writeFile(t, filepath.Join(dir, "src", "shape.pert"), `pub struct Packet { pub visible: u8, hidden: u32 }`)
			}
			r := Check(dir)
			wantCount := 1
			if tc.target == "" {
				wantCount = 2
			}
			if r.Outcome != "violated" || !r.End.Complete || len(r.Diagnostics) != wantCount {
				t.Fatalf("check: %s, %v", r.Outcome, r.Diagnostics)
			}
			for _, d := range r.Diagnostics {
				span := d.Span.(diag.Span)
				if d.Code != tc.code || tc.target != "" && d.Target != tc.target || tc.src[span.Start:span.End] != tc.span {
					t.Errorf("diagnostic: %+v, span %q", d, tc.src[span.Start:span.End])
				}
			}
		})
	}
}

// T9, T21, I7, I19, K5: native dispatch and the forward-sized array use
// the host discriminants even when the plan lists Linux first.
func TestTargetDiscriminantsNative(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native execution requires arm64 macOS")
	}
	xcrun, _, err := nativeSDK()
	if err != nil {
		t.Skip(err)
	}
	dir := packageWithDeclarationLayout(t, targetDiscriminants)
	harness := filepath.Join(dir, "harness.c")
	writeFile(t, harness, `#include <stdint.h>
uint32_t classify_tag(uint64_t);
uintptr_t tag_array_length(void);
int main(void) {
    return classify_tag(2) != 1 || classify_tag(4) != 2 ||
           classify_tag(8) != 3 || classify_tag(9) != 4 ||
           classify_tag(5) != 0 || classify_tag(11) != 0 ||
           tag_array_length() != 8;
}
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
