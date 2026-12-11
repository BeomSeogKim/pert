package lower_test

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// T18, T24, I1, I3, I6: evaluate the prefix in source order and stop at
// the trap, before a later initializer, assignment or call can execute.
func TestEarlyDivergenceNative(t *testing.T) {
	const declarations = `
@unsafe_call("the fixture marks evaluation order")
@authority(none)
extern(C, "mark") fn mark_raw(n: u8) -> u8;
@trusted("the fixture marks evaluation order")
fn mark(n: u8) -> u8 { return mark_raw(n); }

struct S { x: u8 }
fn stop(n: u8) -> never { _ = mark(n); unreachable(); }
fn put(before: u8, cell: write u8, after: u8) { cell = mark(before + after); }
`
	const harness = `
#include <stdint.h>
#include <unistd.h>
extern void probe(void);
uint8_t mark(uint8_t n) {
    const char digit = '0' + n;
    (void)write(1, &digit, 1);
    return n;
}
int main(void) { probe(); return 0; }
`
	for _, row := range []struct{ name, code string }{
		{"constructor", `
struct Record { skipped: u8, first: u8, second: u8 }
fn make() -> Record { return Record(first: mark(1u8), second: stop(2u8), skipped: mark(3u8)); }
@export("probe") fn probe() { _ = make(); _ = mark(4u8); }
`},
		{"slice assignment", `
fn assign(a: write Slice<S>) { a[stop(2u8)].x = stop(3u8); }
@export("probe") fn probe() {
    var a = [S(x: mark(1u8))];
    assign(write a[..]);
}
`},
		{"compound assignment", `
@export("probe") fn probe() {
    var a = [S(x: mark(1u8))];
    a[stop(2u8)].x += mark(3u8);
}
`},
		{"nested write argument", `
struct Outer { inner: S }
@export("probe") fn probe() {
    var a = [Outer(inner: S(x: 0u8))];
    put(mark(1u8), write (a[stop(2u8)].inner).x, mark(3u8));
}
`},
	} {
		t.Run(row.name, func(t *testing.T) {
			src := &source.File{Path: "app/src/early.pert", Bytes: []byte(declarations + row.code)}
			prog := checkedProgram(t, []string{"app::early"}, []*source.File{src})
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
			for _, opt := range []string{"-O0", "-O2"} {
				t.Run(opt, func(t *testing.T) {
					exe := buildHarness(t, ll, harness, opt)
					cmd := exec.Command(exe)
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					out, err := cmd.Output()
					if err == nil || string(out) != "12" || !strings.Contains(stderr.String(), `"kind":"unreachable_executed"`) {
						t.Fatalf("harness: %v, stdout %q, stderr %q", err, out, &stderr)
					}
				})
			}
		})
	}
}
