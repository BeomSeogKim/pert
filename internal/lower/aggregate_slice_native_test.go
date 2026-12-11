package lower_test

import (
	"os/exec"
	"testing"

	"pert/internal/check"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// K8, E26–E27: slice equality checks the lengths and applies structural
// equality to every corresponding element, including nested fields.
func TestAggregateSliceEqualityNative(t *testing.T) {
	src := &source.File{Path: "app/src/rows.pert", Bytes: []byte(`
struct Element { key: u8, value: [u16; 2] }

@export("p_aggregate_slices")
fn compare(x: u16, left_len: usize, right_len: usize) -> u8 {
    let left = [Element(key: 1, value: [2, 3]), Element(key: 4, value: [5, 6])];
    let right = [Element(key: 1, value: [2, 3]), Element(key: 4, value: [5, x])];
    let same = match checked_slice(left, 0, left_len) {
        Some(a) => match checked_slice(right, 0, right_len) {
            Some(b) => equal_elements(a, b),
            None => false
        },
        None => false
    };
    return if same { 1 } else { 0 };
}
`)}
	prog := checkedProgram(t, []string{"app::rows"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const harness = `
#include <stdint.h>
extern uint8_t p_aggregate_slices(uint16_t, uint64_t, uint64_t);
int main(void) {
    if (p_aggregate_slices(6, 2, 2) != 1) return 1;
    if (p_aggregate_slices(7, 2, 2) != 0) return 2;
    if (p_aggregate_slices(7, 1, 1) != 1) return 3;
    if (p_aggregate_slices(6, 2, 1) != 0) return 4;
    if (p_aggregate_slices(6, 1, 2) != 0) return 5;
    if (p_aggregate_slices(7, 0, 0) != 1) return 6;
    return 0;
}
`
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, harness, opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}
