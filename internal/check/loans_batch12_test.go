package check

import (
	"os"
	"strings"
	"testing"

	"pert/internal/diag"
)

// S14, O13, O15, O33, Q2, Q4, Q6 (VOTE12): the traversal is the
// live reborrow, including when its iteration binding copies a scalar.
func TestBatch12TraversalReborrow(t *testing.T) {
	const split = "fn f() { var a = [1u8, 2u8, 3u8]; split_write(write a[..], 1usize) as l, r { "
	tests := []struct {
		name, src, probe, access, traversal string
	}{
		{name: "write root", probe: "i02_write_root_inside_loop", access: "write s", traversal: "s.cells"},
		{name: "write element", probe: "i04_write_elem_inside_loop", access: "write s.cells[1usize]", traversal: "s.cells"},
		{name: "store through root in nested traversal", probe: "i13_nested_loop_inner_over_item", access: "s.cells[0usize].a[0usize]", traversal: "s.cells"},
		{name: "copied binder", src: "fn f(a: write [u8; 2]) { for x in a { a[0usize] = x; } }", access: "a[0usize]", traversal: "a"},
		{name: "store through split parent", src: split + "for x in r { a[1usize] = x; break; } _ = len(l); _ = len(r); } else {} }", access: "a[1usize]", traversal: "r"},
		{name: "store through split half", src: split + "for x in r { r[0usize] = x; } _ = len(l); } else {} }", access: "r[0usize]", traversal: "r"},
		{name: "exclusive argument before break", src: "fn set(a: write [u8; 2]) { a[0usize] = 1u8; } fn f(a: write [u8; 2]) { for _ in a { set(write a); break; } }", access: "write a", traversal: "a"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			src := test.src
			if test.probe != "" {
				bytes, err := os.ReadFile("testdata/oracle_probes/r09/c8/" + test.probe + ".pert")
				if err != nil {
					t.Fatal(err)
				}
				src = string(bytes)
			}
			prog := ownershipProgram(t, map[string]string{"app::a": src})
			ds := Loans(prog)
			if len(ds) != 1 {
				t.Fatalf("got %+v, want one LOAN.0008", ds)
			}
			d := ds[0]
			at := d.Span.(diag.Span)
			if d.Code != "LOAN.0008" || src[at.Start:at.End] != test.access {
				t.Errorf("got %s at %q, want LOAN.0008 at %q", d.Code, src[at.Start:at.End], test.access)
			}
			if len(d.Related) != 1 || d.Related[0].Role != "surviving_use" {
				t.Fatalf("got related %+v, want the surviving traversal", d.Related)
			}
			use := d.Related[0].Span
			start := strings.Index(src, " in "+test.traversal+" {") + len(" in ")
			if use.Path != at.Path || use.Start != start || use.End != start+len(test.traversal) {
				t.Errorf("got related %q at %v, want traversal of %q", src[use.Start:use.End], use, test.traversal)
			}
		})
	}
}
