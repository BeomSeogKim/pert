package check

import (
	"slices"
	"testing"
)

// H14-H16, K16, K17 (T139): the atomic rows of chapter 09 in every
// context they appear in (B-16), in Bodies.
func TestAtomicBodies(t *testing.T) {
	const cell = "fn mk() -> AtomicU32 { return atomic_u32(0u32); } "
	cases := []struct{ name, src, want string }{
		// H14, K16: the four rows and their results.
		{"construct", "fn f() { let c = atomic_u32(1u32); _ = atomic_load(c, AtomicOrdering::SeqCst); }", ""},
		{"load result", "fn f(c: read AtomicU32) -> u32 { return atomic_load(c, AtomicOrdering::Acquire); }", ""},
		{"store", "fn f(c: read AtomicU32) { atomic_store(c, 7u32, AtomicOrdering::Release); }", ""},
		{"fetch_add result", "fn f(c: read AtomicU32) -> u32 { return atomic_fetch_add(c, 1u32, AtomicOrdering::AcqRel); }", ""},
		{"wrong initial type", "fn f() { _ = atomic_u32(true); }", "TYPE.0001"},
		{"wrong cell type", "fn f(n: u32) { _ = atomic_load(n, AtomicOrdering::SeqCst); }", "TYPE.0001"},
		{"wrong value type", "fn f(c: read AtomicU32) { atomic_store(c, 1u8, AtomicOrdering::SeqCst); }", "TYPE.0001"},
		{"wrong ordering type", "fn f(c: read AtomicU32) { atomic_store(c, 1u32, 0u8); }", "TYPE.0001"},
		{"arity", "fn f(c: read AtomicU32) { _ = atomic_load(c); }", "TYPE.0007"},
		// Places and temporaries as the cell.
		{"field cell", "struct S { c: AtomicU32 } fn f(s: read S) -> u32 { return atomic_load(s.c, AtomicOrdering::Relaxed); }", ""},
		{"element cell", "fn f(cs: read [AtomicU32; 2], i: usize) -> u32 { return atomic_fetch_add(cs[i], 1u32, AtomicOrdering::Relaxed); }", ""},
		{"slice element cell", "fn f(cs: read Slice<AtomicU32>) -> u32 { return atomic_load(cs[0usize], AtomicOrdering::Relaxed); }", ""},
		{"temporary cell", cell + "fn f() -> u32 { return atomic_fetch_add(mk(), 1u32, AtomicOrdering::Relaxed); }", ""},
		{"option holding a cell", "fn f() { let o: Option<AtomicU32> = Some(atomic_u32(0u32)); _ = o; }", ""},
		// H15, K16: an ordering is a constant from the operation's set.
		{"load release", "fn f(c: read AtomicU32) { _ = atomic_load(c, AtomicOrdering::Release); }", "THREAD.0007"},
		{"load acqrel", "fn f(c: read AtomicU32) { _ = atomic_load(c, AtomicOrdering::AcqRel); }", "THREAD.0007"},
		{"store acquire", "fn f(c: read AtomicU32) { atomic_store(c, 1u32, AtomicOrdering::Acquire); }", "THREAD.0007"},
		{"store acqrel", "fn f(c: read AtomicU32) { atomic_store(c, 1u32, AtomicOrdering::AcqRel); }", "THREAD.0007"},
		{"fetch_add any", "fn f(c: read AtomicU32) { _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Relaxed); _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Acquire); _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Release); _ = atomic_fetch_add(c, 1u32, AtomicOrdering::SeqCst); }", ""},
		{"constant ordering", "const order: AtomicOrdering = AtomicOrdering::Acquire; fn f(c: read AtomicU32) -> u32 { return atomic_load(c, order); }", ""},
		{"constant ordering not permitted", "const order: AtomicOrdering = AtomicOrdering::Release; fn f(c: read AtomicU32) -> u32 { return atomic_load(c, order); }", "THREAD.0007"},
		{"constant-folded ordering", "fn f(c: read AtomicU32) -> u32 { return atomic_load(c, if true { AtomicOrdering::Relaxed } else { AtomicOrdering::Release }); }", ""},
		{"parameter ordering", "fn f(c: read AtomicU32, o: AtomicOrdering) -> u32 { return atomic_load(c, o); }", "THREAD.0007"},
		{"local ordering", "fn f(c: read AtomicU32) -> u32 { let o = AtomicOrdering::SeqCst; return atomic_load(c, o); }", "THREAD.0007"},
		// H14, K17: no access bypasses the atomic operations.
		{"assign a cell", "fn f() { var c = atomic_u32(0u32); c = atomic_u32(1u32); _ = c; }", "THREAD.0008"},
		{"assign a field cell", "struct S { c: AtomicU32 } fn f() { var s = S(c: atomic_u32(0u32)); s.c = atomic_u32(1u32); _ = s; }", "THREAD.0008"},
		{"assign a struct holding a cell", "struct S { c: AtomicU32 } fn f() { var s = S(c: atomic_u32(0u32)); s = S(c: atomic_u32(1u32)); _ = s; }", "THREAD.0008"},
		{"write argument", "fn w(c: write AtomicU32) { _ = c; } fn f() { var c = atomic_u32(0u32); w(write c); }", "THREAD.0008"},
		{"write argument holding a cell", "struct S { c: AtomicU32 } fn w(s: write S) { _ = s; } fn f() { var s = S(c: atomic_u32(0u32)); w(write s); }", "THREAD.0008"},
		{"split_write of cells", "fn f() { var cs = [atomic_u32(0u32), atomic_u32(0u32)]; split_write(write cs[..], 1usize) as l, r { _ = len(l); _ = len(r); } else {} }", "THREAD.0008"},
		{"copy of a cell", "fn f(c: read AtomicU32) { _ = copy(c); }", "OWN.0006"}, // H14, Q2 (T162) // O2,
		// I19: atomic_u32 is not a constant operation (chapter 09, Const no).
		{"constant cell", "const C: AtomicU32 = atomic_u32(0u32);", "CONST.0002"},
		// G9: unselected code is checked too.
		{"unselected ordering", "fn f(c: read AtomicU32) -> u32 { if false { return atomic_load(c, AtomicOrdering::Release); } return 0u32; }", "THREAD.0007"},
		// The operations cost nothing (chapter 09, Cost free).
		{"no_alloc", "@no_alloc fn f(c: read AtomicU32) -> u32 { return atomic_fetch_add(c, 1u32, AtomicOrdering::Relaxed); }", ""},
		{"equality of cells", "fn f(a: read AtomicU32, b: read AtomicU32) -> bool { return a == b; }", "TYPE.0004"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": c.src}); got != c.want {
				t.Fatalf("codes %q, want %q", got, c.want)
			}
		})
	}
}

// G8, H15, K16 (T139): an ordering that target data decides is checked
// on each declared target, and lowering takes that target's value.
func TestAtomicTargetOrdering(t *testing.T) {
	const src = "const order: AtomicOrdering = if target::os == target::Os::Macos { AtomicOrdering::Acquire } else { AtomicOrdering::Release }; " +
		"fn f(c: read AtomicU32) -> u32 { return atomic_load(c, order); } " +
		"fn g(c: read AtomicU32) { atomic_store(c, 1u32, if target::os == target::Os::Linux { AtomicOrdering::Relaxed } else { AtomicOrdering::Acquire }); }"
	targets := []string{macTarget, linuxTarget}
	prog, ds, _ := targetProgram(t, src, targets...)
	want := map[string][]string{
		macTarget:   {"THREAD.0007@" + macTarget},
		linuxTarget: {"THREAD.0007@" + linuxTarget},
	}
	for _, target := range targets {
		got := occurrenceCodes(append(prog.TargetFindings(ds, target), OwnershipTarget(prog, target)...))
		if !slices.Equal(got, want[target]) {
			t.Errorf("%s: %v, want %v", target, got, want[target])
		}
	}
	for e, site := range prog.Info.atomicSites {
		if site.op != "atomic_load" {
			continue
		}
		if got := prog.AtomicOrder(e, prog.TargetDescriptor(macTarget)); got != "Acquire" {
			t.Errorf("macOS load ordering %q, want Acquire", got)
		}
	}
}

// A19, A20 (T139): AtomicU32 has no C mapping, by value or lent.
func TestAtomicHasNoCMapping(t *testing.T) {
	for _, src := range []string{
		`@export("f") fn f(c: read AtomicU32) { _ = c; }`,
		`@export("f") fn f(c: AtomicU32) { _ = c; }`,
		`@unsafe_call("p") @authority(none) extern(C, "foreign") fn foreign(c: read AtomicU32);`,
		`@unsafe_call("p") @authority(none) extern(C, "foreign") fn foreign() -> AtomicU32;`,
	} {
		if got := authorityCodes(t, map[string]string{"app::a": src}); !slices.Equal(got, []string{"ABI.0001"}) {
			t.Errorf("%s: %v, want [ABI.0001]", src, got)
		}
	}
}
