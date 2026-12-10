package lower_test

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/types"
)

// G8, G27: each read of a pinned target constant, directly or through a
// constant, lowers to the value of the target being built.
const targetsSource = `const ABI: target::Abi = target::abi;

@export("p_os") fn os() -> u8 {
    if target::os == target::Os::Macos {
        return 1;
    }
    return 2;
}

@export("p_arch") fn arch() -> u8 {
    return match target::arch {
        target::Arch::Aarch64 => 1,
        target::Arch::X86_64 => 2
    };
}

@export("p_abi") fn abi() -> u8 {
    return match ABI {
        target::Abi::Darwin => 1,
        target::Abi::Gnu => 2,
        target::Abi::Msvc => 3
    };
}
`

const targetsHarness = `#include <stdint.h>
#include <stdio.h>
uint8_t p_os(void);
uint8_t p_arch(void);
uint8_t p_abi(void);
int main(void) {
    if (p_os() != 1 || p_arch() != 1 || p_abi() != 1) {
        printf("os %u arch %u abi %u\n", p_os(), p_arch(), p_abi());
        return 1;
    }
    return 0;
}
`

func TestTargetConstantsNative(t *testing.T) {
	src := &source.File{Path: "app/src/targets.pert", Bytes: []byte(targetsSource)}
	prog := checkedProgram(t, []string{"app::targets"}, []*source.File{src})
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := llvm.Emit(&ir.Module{Path: "app", Target: target, Funcs: m.Funcs}, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{"-O0", "-O2"} {
		t.Run(config, func(t *testing.T) {
			exe := buildHarness(t, ll, targetsHarness, config)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil {
				t.Fatalf("harness: %v\n%s", err, out)
			}
		})
	}
}

// G27: a check target takes its own values, and a target outside G1 has
// none to take.
func TestTargetConstantsPerTarget(t *testing.T) {
	src := &source.File{Path: "app/src/targets.pert", Bytes: []byte(targetsSource)}
	prog := checkedProgram(t, []string{"app::targets"}, []*source.File{src})
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], "x86_64-unknown-linux-gnu")
	if err != nil {
		t.Fatal(err)
	}
	var reads []string
	for _, fn := range m.Funcs {
		for _, block := range fn.Blocks {
			for _, op := range block.Ops {
				n, ok := op.Result.Type.(*types.Named)
				if op.Kind == ir.MakeVariant && ok && strings.HasPrefix(n.Obj.Name, "target::") {
					reads = append(reads, n.Obj.Name+"::"+n.Obj.Variants[op.Variant].Name)
				}
			}
		}
	}
	// Each function also builds the variant it compares against first.
	for _, want := range []string{"target::Os::Linux", "target::Arch::X86_64", "target::Abi::Gnu"} {
		if !slices.Contains(reads, want) {
			t.Errorf("no read lowered to %s: %v", want, reads)
		}
	}
	if _, err := lower.Module(prog, prog.Packages[0].Modules[0], "riscv64-unknown-none"); err == nil ||
		!strings.Contains(err.Error(), `unsupported target::os for target "riscv64-unknown-none"`) {
		t.Fatalf("unknown target: %v", err)
	}
}
