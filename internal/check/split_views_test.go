package check

import (
	"testing"

	"pert/internal/diag"
)

// O12, O13, O15, O18, O20, O21, B7: both the array place and
// the views stored in its elements remain tracked across a split.
func TestProjectedSplitViews(t *testing.T) {
	const row = `struct Row { views: [View<Bytes>; 2] }
		struct Cell { n: u8, v: View<Bytes> }
		struct Table { cells: [Cell; 2] }
		fn touch(x: write u8) -> usize { x = 2u8; return 0usize; }`
	cases := []struct{ name, body, want string }{
		{"local field", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as l, r { r[0usize] = l[0usize]; } else {}`, ""},
		{"projected field", `let long = [1u8]; let new = [2u8]; var rows = [Row(views: [long[..], long[..]])];
			split_write(write rows[0usize].views[..], 1usize) as l, r { r[0usize] = new[..]; l[0usize] = r[0usize]; } else {}
			_ = rows[0usize].views[0usize][0usize];`, ""},
		{"immutable field", `let long = [1u8]; let row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as _, _ {} else {}`, "LOAN.0002"},
		{"discard checked slice", `let long = [1u8]; var vs = [long[..]];
			split_write(write vs[..], 1usize) as l, _ { _ = checked_slice(l, 0usize, len(l)); } else {}`, ""},
		{"dangling field store", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as _, r { let short = [2u8]; r[0usize] = short[..]; } else {}
			_ = row.views[1usize][0usize];`, "LOAN.0007"},
		{"dangling nested split and fill", `let long = [1u8]; var rows = [Row(views: [long[..], long[..]])];
			split_write(write rows[..], 1usize) as outer, _ {
				split_write(write outer[0usize].views[..], 1usize) as _, r {
					let short = [2u8]; fill(write r, short[..]);
				} else {}
			} else {} _ = rows[0usize].views[1usize][0usize];`, "LOAN.0007"},
		{"checked slice retains last field origin", `let long = [1u8]; var bytes = [2u8];
			var table = Table(cells: [Cell(n: 0u8, v: long[..]), Cell(n: 0u8, v: long[..])]);
			split_write(write table.cells[..], 1usize) as _, r {
				r[0usize].v = bytes[..];
				match checked_slice(r, 0usize, len(r)) {
					Some(s) => { let v = s[0usize].v; bytes[0usize] = 3u8; _ = v[0usize]; },
					None => {},
				}
			} else {}`, "LOAN.0001"},
		{"same half overlaps derived view", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as l, _ {
				match checked_slice(l, 0usize, len(l)) {
					Some(s) => { l[0usize] = long[..]; _ = len(s); }, None => {},
				}
			} else {}`, "LOAN.0001"},
		{"sibling half remains writable", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as l, r {
				match checked_slice(l, 0usize, len(l)) {
					Some(s) => { r[0usize] = long[..]; _ = len(s); }, None => {},
				}
			} else {}`, ""},
		{"a second split of the same field overlaps", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as l, _ {
				split_write(write row.views[..], 1usize) as _, _ {} else {}
				_ = len(l);
			} else {}`, "LOAN.0008"},
		{"a split of a field overlaps a split of its array", `let long = [1u8]; var rows = [Row(views: [long[..], long[..]])];
			split_write(write rows[..], 1usize) as l, _ {
				split_write(write rows[0usize].views[..], 1usize) as _, _ {} else {}
				_ = len(l);
			} else {}`, "LOAN.0008"},
		{"checked slice is live after the success block", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			var saved: Option<View<Slice<View<Bytes>>>> = None;
			split_write(write row.views[..], 1usize) as l, _ { saved = checked_slice(l, 0usize, len(l)); } else {}
			row.views[0usize] = long[..];
			match saved { Some(s) => { _ = len(s); }, None => {} }`, "LOAN.0001"},
		{"traversal loads stored view origin", `let long = [1u8]; var bytes = [2u8];
			var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], 1usize) as _, r {
				r[0usize] = bytes[..];
				for v in r { bytes[0usize] = 3u8; _ = v[0usize]; }
			} else {}`, "LOAN.0001"},
		{"checked slice holds source across bounds", `let long = [1u8];
			var table = Table(cells: [Cell(n: 0u8, v: long[..]), Cell(n: 0u8, v: long[..])]);
			split_write(write table.cells[..], 1usize) as _, r {
				_ = checked_slice(r, touch(write r[0usize].n), len(r));
			} else {}`, "LOAN.0010"},
		{"midpoint consumes the projected source", `let long = [1u8]; var row = Row(views: [long[..], long[..]]);
			split_write(write row.views[..], consume_row(move(row))) as _, r { _ = r[0usize][0usize]; } else {}`, "OWN.0002"},
		{"midpoint consumes the plain source", `let long = [1u8]; var views = [long[..], long[..]];
			split_write(write views[..], consume_views(move(views))) as _, r { _ = r[0usize][0usize]; } else {}`, "OWN.0002"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := program(t, map[string]string{"app::a": row + `
				fn consume_row(row: Row) -> usize { drop(move(row)); return 1usize; }
				fn consume_views(views: [View<Bytes>; 2]) -> usize { drop(move(views)); return 1usize; }
				fn f() { ` + tc.body + " }"})
			var ds []diag.Occurrence
			for _, stage := range []func(*Program) []diag.Occurrence{
				Collect, Resolve, DeclTypes, func(p *Program) []diag.Occurrence { return Bodies(p, 64) }, Ownership, Loans,
			} {
				if ds = stage(p); len(ds) != 0 {
					break
				}
			}
			if tc.want == "" && len(ds) == 0 || len(ds) == 1 && ds[0].Code == tc.want {
				return
			}
			t.Fatalf("want %q, got %+v", tc.want, ds)
		})
	}
}
