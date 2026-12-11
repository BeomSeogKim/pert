package lower_test

import (
	"fmt"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/interp"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/types"
)

// Y18, B11, G27, I20, I24: a reached typed load, conversion and qualified
// target value produce the same results natively and in the interpreter.
// I25: reaching a function address stops reference execution after prior effects.
func TestIndirectCallReference(t *testing.T) {
	const src = `
@export("p_typed_case")
fn typed_case(at: usize) -> u32 {
    let bytes = [0x12u8, 0x34u8];
    let word = match load_be<u16>(bytes[..], at) {
        Ok(value) => convert<u32>(value),
        Err(_) => 0u32,
    };
    return if target::arch == target::Arch::Aarch64 { word + 1 } else { word };
}

@unsafe_call("record an observation")
@authority(none)
extern(C, "observe") fn observe();

fn identity(x: u8) -> u8 { return x; }

@trusted("the fixture records one observation")
fn unavailable() -> u8 {
    observe();
    let cb = identity;
    return cb(7);
}
`
	prog := checkedProgram(t, []string{"app::calls"}, []*source.File{{Path: "app/src/calls.pert", Bytes: []byte(src)}})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	module, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	observation := interp.Observation{Kind: "fixture", Detail: "observe"}
	stopped := interp.Run(module, "app::calls::unavailable", nil, map[string]interp.Double{
		"app::calls::observe": func([]interp.Value) (interp.Value, []interp.Observation) {
			return interp.Value{Type: types.Typ[types.Unit]}, []interp.Observation{observation}
		},
	})
	if !strings.Contains(stopped.Unavailable, "function values and indirect calls") ||
		stopped.Trap != nil || !reflect.DeepEqual(stopped.Observations, []interp.Observation{observation}) {
		t.Fatalf("reference execution: %+v", stopped)
	}
	var expected strings.Builder
	for at, want := range []uint64{0x1235, 1} {
		arg := interp.Value{Type: types.Typ[types.Usize], Bits: uint64(at)}
		run := interp.Run(module, "app::calls::typed_case", []interp.Value{arg}, nil)
		if run.Unavailable != "" || run.Trap != nil || run.Value.Type != types.Typ[types.U32] || run.Value.Bits != want {
			t.Fatalf("at %d: %+v, want %d", at, run, want)
		}
		fmt.Fprintln(&expected, run.Value.Bits)
	}
	ll, err := llvm.Emit(module, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	const harness = `
#include <stdint.h>
#include <stdio.h>

extern uint32_t p_typed_case(size_t);
void observe(void) {}

int main(void) {
    printf("%u\n", p_typed_case(0));
    printf("%u\n", p_typed_case(1));
    return 0;
}
`
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, harness, config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != expected.String() {
				t.Fatalf("harness: %v, output %q, want %q", err, out, expected.String())
			}
		})
	}
}
