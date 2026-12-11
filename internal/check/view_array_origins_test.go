package check

import (
	"testing"

	"pert/internal/diag"
)

// O14, O15, O20, O21, I3: only an exact element store replaces the
// origins of that element.
func TestViewArrayElementOrigins(t *testing.T) {
	const newArray = `var v = [keep[..], keep[..]]; `
	const readFirst = `eat(move(tmp)); _ = len(v[0usize]);`
	const readSecond = `eat(move(tmp)); _ = len(v[1usize]);`
	cases := []struct{ name, body, want string }{
		{"local array", newArray + `v[0usize] = tmp[..]; v[0usize] = keep[..]; ` + readFirst, ""},
		{"struct field array", `var h = H(v: [keep[..], keep[..]]);
			h.v[0usize] = tmp[..]; h.v[0usize] = keep[..]; eat(move(tmp)); _ = len(h.v[0usize]);`, ""},
		{"half then parent overwrite", newArray + `split_write(write v[..], 1usize) as l, _ {
			l[0usize] = tmp[..];
		} else {} v[0usize] = keep[..]; ` + readFirst, ""},
		{"field half then parent overwrite", `var h = H(v: [keep[..], keep[..]]);
			split_write(write h.v[..], 1usize) as l, _ { l[0usize] = tmp[..]; } else {}
			h.v[0usize] = keep[..]; eat(move(tmp)); _ = len(h.v[0usize]);`, ""},
		{"same right half", newArray + `split_write(write v[..], 1usize) as _, r {
			r[0usize] = tmp[..]; r[0usize] = keep[..]; eat(move(tmp)); _ = len(r[0usize]);
		} else {}`, ""},
		{"right half maps to parent index", newArray + `split_write(write v[..], 1usize) as _, r {
			r[0usize] = tmp[..];
		} else {} v[1usize] = keep[..]; ` + readSecond, ""},
		{"right half leaves left origin", newArray + `v[0usize] = tmp[..]; split_write(write v[..], 1usize) as _, r {
			r[0usize] = keep[..];
		} else {} ` + readFirst, "LOAN.0007"},
		{"nested right half", `var v = [keep[..], keep[..], keep[..]];
			split_write(write v[..], 1usize) as _, r {
				split_write(write r, 1usize) as _, tail { tail[0usize] = tmp[..]; } else {}
			} else {} v[2usize] = keep[..]; eat(move(tmp)); _ = len(v[2usize]);`, ""},
		{"computed midpoint left offset", newArray + `split_write(write v[..], i) as l, _ {
			l[0usize] = tmp[..]; l[0usize] = keep[..]; eat(move(tmp)); _ = len(l[0usize]);
		} else {}`, ""},
		{"computed midpoint may leave left origin", newArray + `v[0usize] = tmp[..]; split_write(write v[..], i) as _, r {
			r[0usize] = keep[..];
		} else {} ` + readFirst, "LOAN.0007"},
		{"computed overwrite", newArray + `v[0usize] = tmp[..]; v[i] = keep[..]; ` + readFirst, "LOAN.0007"},
		{"other element retains origin", newArray + `v[0usize] = tmp[..]; v[1usize] = tmp[..]; v[0usize] = keep[..]; ` + readSecond, "LOAN.0007"},
		{"overwrite repeated origin", `var v = [tmp[..]; 1usize]; v[0usize] = keep[..]; ` + readFirst, ""},
		{"one element retains repeated origin", `var v = [tmp[..]; 2usize]; v[0usize] = keep[..]; ` + readSecond, "LOAN.0007"},
		{"overwrite possible origin", `var v = [keep[..]]; v[i] = tmp[..]; v[0usize] = keep[..]; ` + readFirst, ""},
		{"nested projection leaves sibling origin", `var h = [H(v: [tmp[..], keep[..]]), H(v: [tmp[..], keep[..]])];
			h[0usize].v[0usize] = keep[..]; eat(move(tmp)); _ = len(h[1usize].v[0usize]);`, "LOAN.0007"},
		{"branch may skip overwrite", newArray + `v[0usize] = tmp[..]; if flag { v[0usize] = keep[..]; } ` + readFirst, "LOAN.0007"},
		{"whole array overwrite", newArray + `v[0usize] = tmp[..]; v = [keep[..], keep[..]]; ` + readFirst, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := program(t, map[string]string{"app::a": `struct H { v: [View<Bytes>; 2] }
				fn eat(a: [u8; 1]) { _ = a; }
				fn f(i: usize, flag: bool) { _ = i; _ = flag; let keep = [1u8]; let tmp = [2u8]; ` + tc.body + ` }`})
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
