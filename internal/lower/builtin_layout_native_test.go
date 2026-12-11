package lower_test

import "testing"

// T15, T17, T20, T32, K12, G27: native built-in enums use byte tags,
// including inside aggregates and constant initializers.
func TestBuiltinEnumLayoutNative(t *testing.T) {
	runStorageHarness(t, `
struct S { errors: [Result<ThreadError, BoundsError>; 2], n: u32, os: target::Os }
const OPTION: usize = sizeof(Option<ThreadError>);
@export("probe") fn probe() -> bool {
    return sizeof(AllocError) == 1usize && alignof(target::Os) == 1usize &&
        sizeof(target::Arch) == 1usize && sizeof(target::Abi) == 1usize &&
        OPTION == 2usize && alignof(S) == 4usize && sizeof(S) == 16usize &&
        offsetof(S, n) == 8usize && offsetof(S, os) == 12usize &&
        sizeof([AtomicOrdering; 3]) == 3usize;
}
`, `
#include <stdbool.h>
extern bool probe(void);
int main(void) { return !probe(); }
`, "", "")
}
