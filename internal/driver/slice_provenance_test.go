package driver

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// O19, D6 (R24 1): a view read from a borrowed Slice parameter derives
// from the caller's storage. Returning it `from static` is LOAN.0006 in
// both native configurations, so the dangling view never builds; with the
// truthful `from s` contract the view reads the caller's bytes after
// another call reuses the stack.
func TestBorrowedSliceElementProvenanceNative(t *testing.T) {
	xcrun, _, err := nativeSDK()
	if err != nil {
		t.Skip(err)
	}
	const common = `fn mk(n: u8) -> [u8; 64] { return [n; 64]; }
fn clobber(n: u8) -> u64 { let big = [n; 256]; var s = 0u64; for x in big { s += convert<u64>(x); } return s; }
`
	const dangling = `fn pick(s: read Slice<View<Bytes>>) -> View<Bytes> from static { return s[0usize]; }
fn inner() -> View<Bytes> from static { let short = mk(7u8); let arr = [short[..]]; return pick(arr[..]); }
@export("probe") fn probe() -> u32 {
    let v = inner();
    let c = clobber(99u8);
    var bad = 0u32;
    for x in v { if x != 7u8 { bad += 1u32; } }
    return bad + 0u32 * low_bits<u32>(c);
}
`
	const truthful = `fn pick(s: read Slice<View<Bytes>>) -> View<Bytes> from s { return s[0usize]; }
@export("probe") fn probe() -> u32 {
    let short = mk(7u8);
    let arr = [short[..]];
    let v = pick(arr[..]);
    let c = clobber(99u8);
    var bad = 0u32;
    for x in v { if x != 7u8 { bad += 1u32; } }
    return bad + 0u32 * low_bits<u32>(c);
}
`
	const harness = `#include <stdint.h>
uint32_t probe(void);
int main(void) { return probe() == 0 ? 0 : 1; }
`
	tc := fixtureToolchain(t)
	for _, row := range []struct{ name, src string }{{"dangling", dangling}, {"truthful", truthful}} {
		dir := packageCopy(t, "ok", func(name, text string) string {
			switch name {
			case "build.plan.json":
				return `{"schema":"1.0","package":"app","toolchain":"test",
"targets":[{"id":"x86_64-unknown-linux-gnu"},{"id":"aarch64-apple-darwin"}],
"products":[{"kind":"static_library","name":"pick","entry":"app::a"}]}`
			case "src/a.pert":
				return common + row.src
			}
			return text
		})
		writeFile(t, filepath.Join(dir, "build.lock.json"), string(fixtureLock(t, tc, dir)))
		writeFile(t, filepath.Join(dir, "harness.c"), harness)
		for _, config := range []string{"debug", "release"} {
			t.Run(row.name+"/"+config, func(t *testing.T) {
				r := Build(dir, []string{"--config", config})
				if row.name == "dangling" {
					// One report per declared target.
					codes := make(map[string]bool)
					for _, d := range r.Diagnostics {
						codes[d.Code] = true
					}
					if r.Outcome == "built" || len(codes) != 1 || !codes["LOAN.0006"] {
						t.Fatalf("build: %s %v, want LOAN.0006 only", r.Outcome, r.Diagnostics)
					}
					return
				}
				if r.Outcome != "built" {
					t.Fatalf("build: %s %v", r.Outcome, r.Diagnostics)
				}
				lib := filepath.Join(dir, "build", darwinARM64, config, "libpick.a")
				exe := filepath.Join(t.TempDir(), "harness")
				runBuildTestCommand(t, xcrun, "clang", filepath.Join(dir, "harness.c"), lib, "-o", exe)
				if out, err := exec.Command(exe).CombinedOutput(); err != nil {
					t.Fatalf("the view no longer reads the caller's bytes: %v %s", err, out)
				}
			})
		}
	}
}
