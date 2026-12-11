package check

import (
	"slices"
	"testing"
)

// T153: the verdicts of the forms T152 left fenced, outside the oracle:
// the owned arm's obligations still end where its value ends (E4, O37),
// a temporary cannot be lent to a worker (H9), and rebinding a split half
// takes ownership from a borrowed binding (O5, O8).
func TestLiftedFences(t *testing.T) {
	const pre = "fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() }; } " +
		"struct H { b: Buffer, r: Result<u8, u8> } fn mkh(a: read Allocator) -> H { return H(b: make(a), r: Ok(1u8)); } " +
		"fn mko(a: read Allocator) -> Option<Buffer> { return Some(make(a)); } fn first(b: read Buffer) -> u8 { return b.bytes[0usize]; } "
	cases := []struct {
		name, src string
		want      []string
	}{
		{"match subject", pre + "fn f(a: read Allocator, k: bool) -> u8 { let o = mko(a); match (if k { o } else { mko(a) }) { Some(b) => { return first(b); }, None => {} } return 0u8; }", nil},
		{"match subject abandons a pending Result", pre + "fn mkoh(a: read Allocator) -> Option<H> { return Some(mkh(a)); } fn f(a: read Allocator, k: bool, h: read Option<H>) -> u8 { match (if k { h } else { mkoh(a) }) { Some(_) => {}, None => {} } return 0u8; }", []string{"RESULT.0001"}},
		{"projection abandons a pending Result", pre + "fn f(a: read Allocator, k: bool, h: read H) -> u8 { return (if k { h } else { mkh(a) }).b.bytes[0usize]; }", []string{"RESULT.0001"}},
		{"spawned temporary", pre + "fn worker(b: read Buffer) { _ = b; } fn f(t: read Threads, a: read Allocator, k: bool) { let p = make(a); thread::spawn(t, worker(if k { p } else { make(a) })) as task { thread::join(move(task)); } else (_) {} }", []string{"THREAD.0006"}},
		{"rebound half", "fn f() -> u8 { var a = [1u8, 2u8, 3u8]; split_write(write a[..], 1usize) as l, r { let m = r; _ = len(m); _ = len(l); } else {} return a[0usize]; }", []string{"LOAN.0004", "OWN.0008"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, ds, _ := targetProgram(t, tc.src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			all = append(all, LoansTarget(prog, macTarget)...)
			var got []string
			for _, d := range all {
				if d.Code != "NAME.0009" {
					got = append(got, d.Code)
				}
			}
			slices.Sort(got)
			got = slices.Compact(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("codes %v, want %v", got, tc.want)
			}
		})
	}
}
