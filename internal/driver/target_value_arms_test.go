package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const targetValueArmDeclarations = `
const N: usize = if target::os == target::Os::Macos { 4usize } else { 8usize };
struct S { a: [u8; N] }
fn value(s: S) -> usize { return len(s.a); }
`

// G10, S12, S16: use the selected arm's type throughout the surrounding
// expression. The other arm's constructor has the wrong field length for
// this target, and the two targets select different values.
func TestTargetValueArmsNative(t *testing.T) {
	const declarations = targetValueArmDeclarations + `
struct Holder { item: S }
fn truth(s: S) -> bool { return len(s.a) == 4usize; }
fn result(s: S) -> Result<usize, u8> { return Ok(len(s.a)); }
`
	for _, arm := range []struct{ name, expression string }{
		{"if", "if target::os == target::Os::Macos { MAC } else { LINUX }"},
		{"match", "match target::os { target::Os::Macos => MAC, target::Os::Linux | target::Os::Windows => LINUX }"},
	} {
		for _, row := range []struct {
			name, body, operand string
			want                int
		}{
			{"let", "let s = ARM; return len(s.a);", "ITEM", 4},
			{"let-then-binary", "let n = ARM; return n + 1usize;", "value(ITEM)", 5},
			{"binary", "return 1usize + (ARM);", "value(ITEM)", 5},
			{"argument", "return value(ARM);", "ITEM", 4},
			{"field", "let h = Holder(item: ARM); return len(h.item.a);", "ITEM", 4},
			{"array-element", "let a = [ARM]; return len(a[0usize].a);", "ITEM", 4},
			{"index", "let a = [0u8, 1u8, 2u8, 3u8, 4u8]; return convert<usize>(a[ARM]);", "value(ITEM)", 4},
			{"index-base", "return convert<usize>((ARM)[0usize]);", "ITEM.a", 4},
			{"condition", "if (ARM) { return 4usize; } return 8usize;", "truth(ITEM)", 4},
			{"match-subject", "return match (ARM) { 4 => 4usize, _ => 8usize };", "value(ITEM)", 4},
			{"range-start", "for i in (ARM)..9usize { return i; } return 0usize;", "value(ITEM)", 4},
			{"range-end", "var n = 0usize; for i in 0usize..(ARM) { n = i + 1usize; } return n;", "value(ITEM)", 4},
			{"split-index", "var a = [0u8; 8]; split_write(write a[..], ARM) as left, right { return len(left) + len(right); } else { return 0usize; }", "value(ITEM)", 8},
			{"return", "return ARM;", "value(ITEM)", 4},
			{"propagation", "return match via_result() { Ok(n) => n, Err(_) => 0usize };", "result(ITEM)", 4},
			{"assignment", "var n = 0usize; n = ARM; return n;", "value(ITEM)", 4},
			{"discard", "_ = ARM; return 4usize;", "ITEM", 4},
			{"operand-type-hint", "let n = (ARM) + 1; return convert<usize>(n);", "SUFFIXED", 5},
		} {
			t.Run(arm.name+"/"+row.name, func(t *testing.T) {
				value := strings.NewReplacer(
					"MAC", strings.NewReplacer("ITEM", "S(a: [4u8; 4])", "SUFFIXED", "4usize").Replace(row.operand),
					"LINUX", strings.NewReplacer("ITEM", "S(a: [8u8; 8])", "SUFFIXED", "8u8").Replace(row.operand),
				).Replace(arm.expression)
				src := declarations
				if row.name == "propagation" {
					src += "fn via_result() -> Result<usize, u8> { return Ok((" + value + ")?); }\n"
				}
				src += `@export("probe") fn probe() -> usize { ` + strings.ReplaceAll(row.body, "ARM", value) + " }\n"
				dir := packageWithDeclarationLayout(t, src)
				if r := Check(dir); r.Outcome != "satisfied" {
					t.Fatalf("check: %s, %v", r.Outcome, r.Diagnostics)
				}
				if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
					t.Skip("native execution requires arm64 macOS")
				}
				xcrun, _, err := nativeSDK()
				if err != nil {
					t.Skip(err)
				}
				harness := filepath.Join(dir, "harness.c")
				writeFile(t, harness, fmt.Sprintf("#include <stddef.h>\nsize_t probe(void);\nint main(void) { return probe() != %d; }\n", row.want))
				for _, config := range []string{"debug", "release"} {
					t.Run(config, func(t *testing.T) {
						if r := Build(dir, []string{"--config", config}); r.Outcome != "built" {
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
}

// G10, H2: worker argument evaluation uses the types of the selected arms.
func TestTargetValueArmsInSpawnNative(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("native execution requires arm64 macOS")
	}
	if _, _, err := nativeSDK(); err != nil {
		t.Skip(err)
	}
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	path := filepath.Join(dir, "src", "cases.pert")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(src)+targetValueArmDeclarations+`
fn worker(n: usize) -> usize { return n; }
@test fn spawn_if(t: read Threads) {
    thread::spawn(t, worker(value(if target::os == target::Os::Macos {
        S(a: [4u8; 4])
    } else { S(a: [8u8; 8]) }))) as task {
        assert_eq(thread::join(move(task)), 4usize);
    } else (_) { assert(false); }
}
@test fn spawn_match(t: read Threads) {
    thread::spawn(t, worker(value(match target::os {
        target::Os::Macos => S(a: [4u8; 4]),
        target::Os::Linux | target::Os::Windows => S(a: [8u8; 8]),
    }))) as task {
        assert_eq(thread::join(move(task)), 4usize);
    } else (_) { assert(false); }
}
`)
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			r := Test(dir, []string{"app::cases::spawn_if", "app::cases::spawn_match", "--config", config})
			if r.Outcome != "passed" {
				t.Fatalf("test: %s, %v", r.Outcome, r.Diagnostics)
			}
		})
	}
}
