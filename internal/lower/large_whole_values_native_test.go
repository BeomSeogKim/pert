package lower_test

import "testing"

// T9, T15, O1, O2, O8, T22: large whole values cross storage and call
// boundaries, with the same contents at both ends.
func TestLargeWholeValuesNative(t *testing.T) {
	const code = `
struct Packet { mark: u32, bytes: [u8; 70000] }
fn make(first: u8, last: u8) -> [u8; 70000] {
    var a = [6u8; 70000];
    a[0usize] = first;
    a[69999usize] = last;
    return move(a);
}
fn ends(a: [u8; 70000]) -> u32 {
    return convert<u32>(a[0usize]) + 100u32 * convert<u32>(a[69999usize]);
}
fn packet() -> Packet { return Packet(bytes: make(11u8, 17u8), mark: 1u32); }
fn wrapped() -> Option<[u8; 70000]> { return Some(make(13u8, 19u8)); }
fn read_ends(a: read [u8; 70000]) -> u32 {
    return convert<u32>(a[0usize]) + 100u32 * convert<u32>(a[69999usize]);
}
@export("probe") fn probe() -> u32 {
    let a = make(3u8, 5u8);
    let moved = move(a);
    if moved[0usize] != 3u8 || moved[69999usize] != 5u8 { return 1u32; }
    if ends(copy(moved)) != 503u32 { return 2u32; }
    let p = packet();
    if p.mark != 1u32 || p.bytes[0usize] != 11u8 || p.bytes[69999usize] != 17u8 { return 3u32; }
    if read_ends(if p.mark == 1u32 { make(23u8, 29u8) } else { [29u8; 70000] }) != 2923u32 { return 4u32; }
    return match wrapped() {
        Some(bytes) => if bytes[0usize] == 13u8 && bytes[69999usize] == 19u8 { 0u32 } else { 5u32 },
        None => 6u32
    };
}
`
	const harness = `
#include <stdint.h>
extern uint32_t probe(void);
int main(void) { return probe(); }
`
	runStorageHarness(t, code, harness, "", "")
}

// O4, O22, O23: transfer a Buffer-bearing large struct through both a
// return and a by-value parameter, then release the surviving owner.
func TestLargeWholeValueReleaseNative(t *testing.T) {
	const code = `
struct Frame { data: [u8; 70000], owner: Buffer }
fn make(a: read Allocator) -> Frame {
    let owner = match alloc_bytes(a, 1usize, 65u8) { Ok(b) => move(b), Err(_) => unreachable() };
    var data = [23u8; 70000];
    data[69999usize] = 29u8;
    return Frame(data: move(data), owner: move(owner));
}
fn forward(f: Frame) -> Frame {
    assert(f.data[0usize] == 23u8 && f.data[69999usize] == 29u8);
    return move(f);
}
fn wrap(f: Frame) -> Option<Frame> {
    assert(f.data[0usize] == 23u8 && f.data[69999usize] == 29u8);
    return Some(move(f));
}
fn probe(a: read Allocator) {
    drop(wrap(forward(make(a))));
}
`
	const harness = `
#include <stddef.h>
#include <stdlib.h>
#include <unistd.h>
extern void probe(void *);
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
	runStorageHarness(t, code, harness, "probe", "+A")
}

// I1, I3, I5, O2, O8: a plain argument snapshots its value before
// a later argument changes the source. An indirect call uses the
// same parameter and result representation as a direct call.
func TestLargeWholeValueCallOrderNative(t *testing.T) {
	const code = `
fn alter(a: write [u8; 70000]) -> u8 {
    a[0usize] = 2u8;
    a[69999usize] = 9u8;
    return 1u8;
}
fn forward(a: [u8; 70000], n: u8) -> [u8; 70000] {
    assert(n == 1u8);
    return move(a);
}
fn wide_call(f: fn(a: [u8; 70000], n: u8) -> [u8; 70000]) -> u8 {
    var a = [17u8; 70000];
    a[69999usize] = 29u8;
    let prior = f(copy(a), alter(write a));
    if prior[0usize] != 17u8 || prior[69999usize] != 29u8 { return 1u8; }
    if a[0usize] != 2u8 || a[69999usize] != 9u8 { return 2u8; }
    a = [23u8; 70000];
    if prior[0usize] != 17u8 || prior[69999usize] != 29u8 { return 3u8; }
    return 0u8;
}
@export("probe") fn probe() -> u8 { return wide_call(forward); }
`
	const harness = `
#include <stdint.h>
extern uint8_t probe(void);
int main(void) { return probe(); }
`
	runStorageHarness(t, code, harness, "", "")
}

// T16, A18, I17: the C export, C caller and Pert-adapted function
// value agree on the layout and lifetime of both indirect values.
func TestLargeWholeValueCABILoweringNative(t *testing.T) {
	const code = `
@repr(C) struct Wide { first: u32, bytes: [u8; 70000], last: u32 }
@export("wide") fn wide(x: Wide) -> Wide { return move(x); }
@export("probe") fn probe() -> u8 {
    let f = wide;
    let y = f(Wide(first: 43u32, bytes: [7u8; 70000], last: 47u32));
    if y.first != 43u32 || y.last != 47u32 { return 1u8; }
    if y.bytes[0usize] != 7u8 || y.bytes[69999usize] != 7u8 { return 2u8; }
    return 0u8;
}
`
	const harness = `
#include <stdint.h>
struct Wide { uint32_t first; uint8_t bytes[70000]; uint32_t last; };
extern struct Wide wide(struct Wide);
extern uint8_t probe(void);
int main(void) {
    struct Wide input = { .first = 3, .bytes = { [0] = 5, [69999] = 7 }, .last = 11 };
    struct Wide output = wide(input);
    if (output.first != 3 || output.last != 11) return 3;
    if (output.bytes[0] != 5 || output.bytes[69999] != 7) return 4;
    return probe();
}
`
	runStorageHarness(t, code, harness, "", "")
}
