package driver

import (
	"path/filepath"
	"testing"
)

// E26, E27: only the active variant's payloads participate in equality,
// and each of them participates, including nested structural values.
func TestEnumEqualityNative(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	appendTestSource(t, dir, `
enum Pair { Empty, Val(u8, Option<u8>), Other(u8, Option<u8>) }

@test
fn payloads() {
    assert(Pair::Val(1, Some(2)) != Pair::Val(1, Some(3)));
    assert(Pair::Val(1, Some(2)) != Pair::Val(2, Some(2)));
    assert(Pair::Val(1, Some(2)) == Pair::Val(1, Some(2)));
    assert(Pair::Val(1, None) != Pair::Val(1, Some(2)));
    assert(Pair::Val(1, Some(2)) != Pair::Other(1, Some(2)));
    assert(Pair::Empty == Pair::Empty);
    assert(Pair::Empty != Pair::Val(1, None));
}
`)
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			r := Test(dir, []string{"--config", config, "app::cases::payloads"})
			if r.Outcome != "passed" {
				t.Fatalf("outcome %s: %v", r.Outcome, r.Diagnostics)
			}
		})
	}
}
