package lower_test

import (
	"os/exec"
	"testing"

	"pert/internal/check"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
)

// B7, T13, O36, O37, I5: the checked view can read the fresh array
// within the same full expression, including after the call returns.
func TestCheckedSliceTemporariesNative(t *testing.T) {
	const harness = `
#include <stddef.h>
#include <stdint.h>
extern uint8_t probe(size_t, size_t);
int main(void) {
    return probe(0, 2) != 4 || probe(1, 2) != 5 || probe(2, 2) != 7 ||
           probe(2, 1) != 9 || probe(0, 3) != 9;
}
`
	for _, row := range []struct {
		name, declarations, source string
	}{
		{"literal", "", "([4u8, 5u8])"},
		{"call", "fn array(last: u8) -> [u8; 2] { return [4u8, last]; }", "array(5u8)"},
		{"field", "struct S { a: [u8; 2] } fn make() -> S { return S(a: [4u8, 5u8]); }", "(make()).a"},
	} {
		t.Run(row.name, func(t *testing.T) {
			code := row.declarations + `
@export("probe") fn probe(start: usize, end: usize) -> u8 {
    return match checked_slice(` + row.source + `, start, end) {
        Some(s) => if len(s) == 0usize { 7u8 } else { s[0usize] },
        None => 9u8
    };
}
`
			runStorageHarness(t, code, harness, "", "")
		})
	}
}

// O23, O36, O37, I1: the call makes a Buffer-owning temporary before
// evaluating the bounds, and the full expression releases it exactly once.
func TestCheckedSliceTemporaryOwnerNative(t *testing.T) {
	const code = `
@unsafe_call("the fixture marks argument order")
@authority(none)
extern(C, "bound") fn bound_raw(n: usize) -> usize;
@trusted("the fixture marks argument order")
fn bound(n: usize) -> usize { return bound_raw(n); }

struct Holder { owner: Buffer, bytes: [u8; 2] }
fn buffer(a: read Allocator, byte: u8) -> Buffer {
    return match alloc_bytes(a, 1usize, byte) { Ok(b) => move(b), Err(_) => unreachable() };
}
fn make(a: read Allocator) -> Holder { return Holder(owner: buffer(a, 65u8), bytes: [4u8, 5u8]); }
fn stop(n: usize) -> Result<usize, usize> { return Err(n); }
fn early(a: read Allocator) -> Result<usize, usize> {
    _ = checked_slice(make(a).bytes, bound(4usize), stop(bound(5usize))?);
    return Ok(bound(6usize));
}
fn conditional(a: read Allocator, take: bool) {
    if take && (match checked_slice(make(a).bytes, bound(1usize), bound(2usize)) { Some(s) => s[0usize] == 5u8, None => false }) {
        _ = bound(3usize);
    }
}
fn probe(a: read Allocator) {
    _ = checked_slice(make(a).bytes, bound(0usize), bound(2usize));
    _ = checked_slice([buffer(a, 66u8)], bound(2usize), bound(1usize));
    conditional(a, false);
    conditional(a, true);
    match early(a) { Ok(_) => { unreachable(); }, Err(n) => { assert(n == 5usize); } }
}
`
	const harness = `
#include <stddef.h>
#include <stdlib.h>
#include <unistd.h>
extern void probe(void *);
size_t bound(size_t n) {
    const char digit = '0' + n;
    if (write(1, &digit, 1) != 1) abort();
    return n;
}
static void *allocate(void *identity, size_t size) {
    if (!identity || size != 1 || write(1, "+", 1) != 1) abort();
    return malloc(size);
}
static void release(void *identity, void *data, size_t size) {
    if (!identity || size != 1 || write(1, data, 1) != 1) abort();
    free(data);
}
int main(void) {
    char identity = 'i';
    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &identity, allocate, release };
    probe(&allocator);
    return 0;
}
`
	runStorageHarness(t, code, harness, "probe", "+02A+21B+12A3+45A")
}

// O8, T13, T15, T16, E26, E27: the C ABI can supply a large struct by
// value; projected index and equality both read its array in storage.
func TestLargeArrayFieldValueParameterNative(t *testing.T) {
	const decl = `@repr(C) struct Inner { a: [u8; 8193] }
@repr(C) struct Outer { pad: u32, inner: Inner }
`
	const cDecl = `
#include <stddef.h>
#include <stdint.h>
struct Inner { uint8_t a[8193]; };
struct Outer { uint32_t pad; struct Inner inner; };
`
	t.Run("index", func(t *testing.T) {
		runStorageHarness(t, decl+`
@export("probe") fn probe(x: Outer, i: usize) -> u8 { return x.inner.a[i]; }
`, cDecl+`
extern uint8_t probe(struct Outer, size_t);
int main(void) {
    struct Outer x = { .pad = 3, .inner.a = { [0] = 23, [8192] = 71 } };
    return probe(x, 0) != 23 || probe(x, 8192) != 71;
}
`, "", "")
	})
	t.Run("equality", func(t *testing.T) {
		runStorageHarness(t, decl+`
@export("probe") fn probe(x: Outer, y: Outer) -> u8 {
    if (x.inner.a) == y.inner.a { return 0u8; }
    return if x.inner.a != y.inner.a { 1u8 } else { 2u8 };
}
`, cDecl+`
extern uint8_t probe(struct Outer, struct Outer);
int main(void) {
    struct Outer x = { .pad = 3, .inner.a = { [0] = 23, [8192] = 71 } };
    struct Outer y = x;
    y.pad = 9;
    if (probe(x, y) != 0) return 1;
    y.inner.a[8192] = 0;
    return probe(x, y) != 1;
}
`, "", "")
	})
}

func runStorageHarness(t *testing.T, code, harness, export, want string) {
	t.Helper()
	src := &source.File{Path: "app/src/storage.pert", Bytes: []byte(code)}
	prog := checkedProgram(t, []string{"app::storage"}, []*source.File{src})
	if ds := append(check.Ownership(prog), check.Loans(prog)...); len(ds) != 0 {
		t.Fatalf("ownership and loans: %v", ds)
	}
	m, err := lower.Module(prog, prog.Packages[0].Modules[0], target)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range m.Funcs {
		if export != "" && fn.Name == "app::storage::"+export {
			fn.Exported = export // bridge the fixture allocator through C
		}
	}
	ll, err := llvm.Emit(m, target, "13.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, opt := range []string{"-O0", "-O2"} {
		t.Run(opt, func(t *testing.T) {
			exe := buildHarness(t, ll, harness, opt)
			if out, err := exec.Command(exe).CombinedOutput(); err != nil || string(out) != want {
				t.Fatalf("harness: %v, output %q, want %q", err, out, want)
			}
		})
	}
}
