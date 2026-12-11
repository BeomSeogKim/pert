package driver

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"pert/internal/inputfs"
	"pert/internal/llvm"
	"pert/internal/lower"
)

// T14, B1, B2, T29, T35, G8, I19, K8: constant text views keep the UTF-8
// bytes of the selected value, including through aggregate storage.
func TestConstantTextViews(t *testing.T) {
	tests := []struct{ name, declarations, body string }{
		{"literal", `const NAME: View<Text> = "\u{e9}";`,
			`return len(NAME) == 2 && equal_text(NAME, "é");`},
		{"array", `const NAMES: [View<Text>; 2] = ["", "é"];`,
			`return len(NAMES[0]) == 0 && equal_text(NAMES[0], "") && len(NAMES[1]) == 2 && equal_text(NAMES[1], "\u{e9}");`},
		{"repeat", `const NAMES: [View<Text>; 3] = ["é"; 3];`,
			`return len(NAMES[2]) == 2 && equal_text(NAMES[0], NAMES[2]) && equal_text(NAMES[2], "é");`},
		{"struct", `struct Name { tag: u8, value: View<Text>, empty: [View<Text>; 0] }
const NAME: Name = Name(value: "a\0b", empty: ["unused"; 0], tag: 7);`,
			`return NAME.tag == 7 && len(NAME.empty) == 0 && len(NAME.value) == 3 && equal_text(NAME.value, "a\0b");`},
		{"option", `const NAME: Option<View<Text>> = Some("é");`,
			`return match NAME { Some(s) => len(s) == 2 && equal_text(s, "é"), None => false };`},
		{"if", `const NAME: View<Text> = if true { "é" } else { "bad" };
fn get_name() -> View<Text> from static { return NAME; }`,
			`return len(get_name()) == 2 && equal_text(get_name(), "é");`},
		{"match", `const NAME: View<Text> = match false { true => "bad", false => "é" };`,
			`return len(NAME) == 2 && equal_text(NAME, "é");`},
		{"target if", `const NAME: View<Text> = if target::os == target::Os::Macos { "é" } else { "linux" };`,
			`return len(NAME) == 2 && equal_text(NAME, "é");`},
		{"target match", `const NAME: View<Text> = match target::os {
    target::Os::Macos => "é", target::Os::Linux | target::Os::Windows => "linux"
};`,
			`return len(NAME) == 2 && equal_text(NAME, "é");`},
		{"descriptor table", `
struct Descriptor { tag: u8, name: View<Text> }
const SECOND: View<Text> = if target::os == target::Os::Macos { "é" } else { "linux" };
const TABLE: [Descriptor; 2] = [Descriptor(tag: 1, name: "\u{e9}"), Descriptor(tag: 2, name: SECOND)];
const FIRST: View<Text> = TABLE[0].name;
`, `
let i = convert<usize>(index);
return TABLE[i].tag == index + 1 && len(TABLE[i].name) == 2 && equal_text(TABLE[i].name, FIRST);
`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := packageWithDeclarationLayout(t, tc.declarations+`
@export("verify") fn verify(index: u8) -> u8 {
    return if verify_text(index) { 1 } else { 0 };
}
fn verify_text(index: u8) -> bool { _ = index; `+tc.body+` }
`)
			t.Run("check", func(t *testing.T) {
				r := Check(dir)
				if r.Outcome != "satisfied" || !r.End.Complete || len(r.Targets) != 2 || len(r.Diagnostics) != 0 {
					t.Fatalf("check: %s, %v", r.Outcome, r.Diagnostics)
				}
			})
			harness := filepath.Join(dir, "harness.c")
			writeFile(t, harness, `#include <stdint.h>
uint8_t verify(uint8_t);
int main(void) { return !verify(0) || !verify(1); }
`)
			for _, config := range []string{"debug", "release"} {
				t.Run(config, func(t *testing.T) {
					if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
						t.Skip("native execution requires arm64 macOS")
					}
					xcrun, _, err := nativeSDK()
					if err != nil {
						t.Skip(err)
					}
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
		})
	}
}

// B1, G8, I19: the selected UTF-8 bytes are target-specific, and equivalent
// spellings in both table fields and function code share one byte global.
func TestConstantTextViewStorage(t *testing.T) {
	dir := packageWithDeclarationLayout(t, `
const SELECTED: View<Text> = if target::os == target::Os::Macos { "é" } else { "linux" };
const TABLE: [View<Text>; 2] = [SELECTED, "\u{e9}"];
fn matches(i: usize) -> bool { return equal_text(TABLE[i], "é"); }
`)
	c := checkRun{dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64), missingPins: make(map[string]bool)}
	if outcome, findings := c.run(); outcome != "satisfied" || len(findings) != 0 {
		t.Fatalf("check: %s, %v", outcome, findings)
	}
	for _, tc := range []struct{ id, first string }{{darwinARM64, "é"}, {linuxDeclarationTarget, "linux"}} {
		t.Run(tc.id, func(t *testing.T) {
			prog := c.programFor(tc.id)
			unit, err := lower.Module(prog, moduleByPath(prog, "app::a"), tc.id)
			if err != nil {
				t.Fatal(err)
			}
			slots := unit.Funcs[0].Slots
			if len(slots) != 1 || slots[0].Name != "app::a::TABLE" || slots[0].Static == nil {
				t.Fatalf("expected one static table, got %v", slots)
			}
			elems := slots[0].Static.Elems
			if len(elems) != 2 || elems[0].Lit != strconv.Quote(tc.first) || elems[1].Lit != strconv.Quote("é") {
				t.Fatalf("unexpected text table: %+v", slots[0].Static)
			}
			if tc.id == darwinARM64 {
				ll, err := llvm.Emit(unit, tc.id, "13.0")
				if err != nil {
					t.Fatal(err)
				}
				global := `@pert.text.1 = private unnamed_addr constant [2 x i8] c"\C3\A9"`
				view := `{ ptr @pert.text.1, i64 2 }`
				if strings.Count(ll, "private unnamed_addr constant [2 x i8]") != 1 || !strings.Contains(ll, global) || strings.Count(ll, view) != 2 {
					t.Fatalf("expected one byte global and two static views of it:\n%s", ll)
				}
			}
		})
	}
}
