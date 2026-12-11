package driver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"pert/internal/interp"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/types"
)

const trySharedDir = "testdata/conformance/try-shared"

// E2, I1, I2, I5, I20, I22, I24, Y14: compare successful returns,
// propagation, ordered foreign observations and the first trap in both
// native configurations against the checked IR executed by the interpreter.
func TestConformanceTryShared(t *testing.T) {
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(trySharedDir)); err != nil {
		t.Fatal(err)
	}
	run := checkRun{dir: dir, fs: os.DirFS(dir), elapsed: make(map[string]float64), missingPins: make(map[string]bool)}
	if outcome, findings := run.run(); outcome != "satisfied" {
		t.Fatalf("check: %s: %v", outcome, findings)
	}
	target := run.plan.Targets[0]
	m, err := lower.Module(run.program, run.program.Packages[0].Modules[0], target.ID)
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "app::control::"
	doubles := map[string]interp.Double{
		prefix + "observe": func(args []interp.Value) (interp.Value, []interp.Observation) {
			return interp.Value{Type: types.Typ[types.Unit]}, []interp.Observation{
				{Kind: "effect", Detail: fmt.Sprint(args[0].Bits)},
			}
		},
	}
	var cases []referenceCase
	for _, row := range []struct {
		name, command, function string
		input, result           uint64
		typ                     types.BasicKind
		effects, trap           string
	}{
		{"success", "try", "evaluate", 0, 25, types.U32, "effect 1\neffect 2\neffect 3\neffect 4\n", ""},
		{"propagation", "try", "evaluate", 1, 104095, types.U32, "effect 1\neffect 2\n", ""},
		{"later-argument-traps", "try", "evaluate", 2, 0, types.U32, "effect 1\neffect 2\neffect 3\n", "assert_failed"},
		{"shared-ok", "shared", "shared", 0, 8, types.U8, "", ""},
		{"shared-err", "shared", "shared", 1, 10, types.U8, "", ""},
	} {
		result := interp.Run(m, prefix+row.function, []interp.Value{{Type: types.Typ[types.U8], Bits: row.input}}, doubles)
		requireReferenceResult(t, row.name, result, row.trap)
		var observed strings.Builder
		for _, event := range result.Observations {
			fmt.Fprintf(&observed, "%s %s\n", event.Kind, event.Detail)
		}
		if observed.String() != row.effects {
			t.Fatalf("%s: effects %q, want %q", row.name, observed.String(), row.effects)
		}
		if row.trap == "" {
			if result.Value.Type != types.Typ[row.typ] || result.Value.Bits != row.result {
				t.Fatalf("%s: return %+v, want %s %d", row.name, result.Value, types.Typ[row.typ], row.result)
			}
			fmt.Fprintf(&observed, "return %s %d\n", result.Value.Type, result.Value.Bits)
		}
		cases = append(cases, referenceCase{name: row.name, args: []string{row.command, fmt.Sprint(row.input)},
			want: observed.String(), trap: result.Trap})
	}

	// I24, I25: propagation over a nominal payload enum is outside the
	// reference table. Check its native results against the fixture's values.
	packet := interp.Run(m, prefix+"read_packet", []interp.Value{{Type: types.Typ[types.U8]}}, nil)
	if !strings.Contains(packet.Unavailable, "unsupported signature or argument count for "+prefix+"propagate_packet") || packet.Trap != nil {
		t.Fatalf("payload enum should make reference execution unavailable: %+v", packet)
	}
	for i, want := range []uint16{105, 114, 200, 300, 507} {
		cases = append(cases, referenceCase{name: fmt.Sprintf("packet-%d", i), args: []string{"packet", fmt.Sprint(i)},
			want: fmt.Sprintf("return u16 %d\n", want)})
	}

	t.Run("native", func(t *testing.T) {
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("native differential execution requires arm64 macOS")
		}
		xcrun, err := exec.LookPath("xcrun")
		if err != nil {
			t.Skip("xcrun not found")
		}
		ll, err := llvm.Emit(m, target.ID, target.MinOS)
		if err != nil {
			t.Fatal(err)
		}
		for _, config := range []string{"debug", "release"} {
			t.Run(config, func(t *testing.T) {
				if r := Build(dir, []string{"--config", config}); r.Outcome != "built" {
					t.Fatalf("build: %s: %v", r.Outcome, r.Diagnostics)
				}
				lib := filepath.Join(dir, "build", target.ID, config, "libtry_shared.a")
				exe := filepath.Join(t.TempDir(), "harness")
				runBuildTestCommand(t, xcrun, "clang", "-Wall", "-Werror", "-target", "arm64-apple-macosx"+target.MinOS,
					filepath.Join(dir, "harness.c"), lib, "-o", exe)
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) { tc.compareNative(t, exe, ll) })
				}
			})
		}
	})
}
