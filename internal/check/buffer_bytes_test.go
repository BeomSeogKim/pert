package check

import (
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

// O40, D6: diagnose each place used as a value and retain independent Y9 errors.
func TestBufferBytesValueContexts(t *testing.T) {
	tests := []struct {
		name, src string
		want      []string
	}{
		{"conditional arms", `fn f(b: read Buffer, c: read Buffer, k: bool) -> usize { let v = if k { b.bytes } else { c.bytes }; return len(v); }`, []string{"TYPE.0001 at b.bytes", "TYPE.0001 at c.bytes"}},
		{"array element", `fn f(b: read Buffer) { let v = [b.bytes]; }`, []string{"TYPE.0001 at b.bytes"}},
		{"view argument", `fn v(x: View<Bytes>) -> usize { return len(x); } fn f(b: read Buffer) -> usize { return v(b.bytes); }`, []string{"TYPE.0001 at b.bytes"}},
		{"struct field", `struct W { v: View<Bytes> } fn f(b: read Buffer) { let w = W(v: b.bytes); }`, []string{"TYPE.0001 at b.bytes"}},
		{"annotated let", `fn f(b: read Buffer) { let v: View<Bytes> = b.bytes; }`, []string{"TYPE.0001 at b.bytes"}},
		{"grouped return", `fn f(b: read Buffer) -> View<Bytes> from b { return (b.bytes); }`, []string{"TYPE.0001 at b.bytes"}},
		{"match result", `fn f(b: read Buffer, k: bool) { let v = match k { true => b.bytes, false => b.bytes }; }`, []string{"TYPE.0001 at b.bytes", "TYPE.0001 at b.bytes"}},
		{"array repetition", `fn f(b: read Buffer) { let v = [b.bytes; 1usize]; }`, []string{"TYPE.0001 at b.bytes"}},
		{"variant payload", `fn f(b: read Buffer) { let v = Some(b.bytes); }`, []string{"TYPE.0001 at b.bytes"}},
		{"intrinsic value argument", `fn f(b: read Buffer) { drop(b.bytes); }`, []string{"TYPE.0001 at b.bytes"}},
		{"misplaced parameter origin", `fn v(x: View<Bytes> from x) -> usize { return len(x); } fn f(b: read Buffer) -> usize { return v(b.bytes); }`, []string{"LOAN.0005 at from x", "TYPE.0001 at b.bytes"}},
		{"misplaced field origin", `struct W { v: View<Bytes> from static } fn f(b: read Buffer) { let w = W(v: b.bytes); }`, []string{"LOAN.0005 at from static", "TYPE.0001 at b.bytes"}},
		{"misplaced local origin", `fn f(b: read Buffer) { let v: View<Bytes> from b = b.bytes; }`, []string{"LOAN.0005 at from b", "TYPE.0001 at b.bytes"}},
		{"borrow and projection", `
fn size(xs: read Bytes) -> usize { return len(xs); }
fn f(b: read Buffer, c: read Buffer, k: bool) -> u8 {
	_ = len(b.bytes);
	_ = checked_slice(b.bytes, 0usize, 1usize);
	_ = size(b.bytes);
	_ = size(if k { b.bytes } else { c.bytes });
	_ = len(if k { b.bytes } else { c.bytes });
	_ = checked_slice(if k { b.bytes } else { c.bytes }, 0usize, 1usize);
	return b.bytes[0usize];
}`, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p, ds, arms := targetProgram(t, test.src, macTarget)
			ds = append(ds, arms...)
			p.RecordCheckFailures(ds)
			ds = append(ds, OwnershipTarget(p, macTarget)...)
			ds = append(ds, LoansTarget(p, macTarget)...)
			var got []string
			for _, d := range Cascades(ds) {
				if d.Sev == diag.Error {
					sp := d.Span.(diag.Span)
					got = append(got, d.Code+" at "+test.src[sp.Start:sp.End])
					if d.Code == "TYPE.0001" && !strings.HasPrefix(d.Msg, "a Buffer's bytes are a place") {
						t.Errorf("expected the O40 diagnostic, got %q", d.Msg)
					}
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, test.want) {
				t.Fatalf("diagnostics %q, want %q", got, test.want)
			}
		})
	}
}
