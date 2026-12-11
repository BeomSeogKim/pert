package check

import (
	"strings"
	"testing"

	"pert/internal/diag"
)

// batch8Codes runs the checks through Bodies and lists codes with the
// source text at each span.
func batch8Codes(t *testing.T, src string) string {
	t.Helper()
	prog := program(t, map[string]string{"app::a": src})
	ds := Collect(prog)
	ds = append(ds, Resolve(prog)...)
	ds = append(ds, DeclTypes(prog)...)
	ds = append(ds, Bodies(prog, 64)...)
	var c []string
	for _, d := range ds {
		if d.Sev != diag.Error {
			continue
		}
		sp := d.Span.(diag.Span)
		c = append(c, d.Code+"@"+string(prog.Packages[0].Modules[0].Src.Bytes[sp.Start:sp.End]))
	}
	return strings.Join(c, " ")
}

// O39, Q35 (VOTE8 J1, J3): a write parameter holding views is TYPE.0029
// at its type, in a declaration and in a function type; a path with no
// value binding in a value expression is NAME.0001.
func TestBatch8(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"write view array", "fn split(text: read Bytes, out: write [View<Bytes>; 1]) {}", "TYPE.0029@[View<Bytes>; 1]"},
		{"write view slice", "fn split(out: write Slice<View<Bytes>>) {}", "TYPE.0029@Slice<View<Bytes>>"},
		{"write option of view", "fn f(out: write Option<View<Bytes>>) {}", "TYPE.0029@Option<View<Bytes>>"},
		{"write struct of view", "struct H { v: View<Bytes> }\nfn f(out: write H) {}", "TYPE.0029@H"},
		{"write view parameter", "fn keep(v: write View<Text>, t: View<Text>) { v = t; }", "TYPE.0029@View<Text>"},
		{"write slice of views with fill", "fn keep(v: write Slice<View<Text>>, t: View<Text>) { fill(write v, t); }", "TYPE.0029@Slice<View<Text>>"},
		{"write bytes stays valid", "fn f(out: write [u8; 1]) {}", ""},
		{"read view stays valid", "fn f(out: read [View<Bytes>; 1]) -> u8 { return out[0usize][0usize]; }", ""},
		{"function type", "fn f(g: fn(out: write [View<Bytes>; 1])) {}", "TYPE.0029@[View<Bytes>; 1]"},
		{"function type in a let", "fn f() { let g: fn(out: write [View<Bytes>; 1]) = h; _ = g; }\nfn h(out: write [View<Bytes>; 1]) {}", "TYPE.0029@[View<Bytes>; 1] TYPE.0029@[View<Bytes>; 1]"},
		{"builtin as value", "fn f() { let g = len; _ = g; }", "NAME.0001@len"},
		{"type as value", "struct Point { x: u8 }\nfn f() { let g = Point; _ = g; }", "NAME.0001@Point"},
		{"module as value", "fn f() { let g = target; _ = g; }", "NAME.0001@target"},
		{"absent builtin member", "fn f() { let g = thread::len; _ = g; }", "NAME.0001@thread::len"},
		{"bare join", "fn f() { let g = thread::join; _ = g; }", "NAME.0001@thread::join"},
		{"target member stays valid", "fn f() -> bool { return target::os == target::Os::Macos; }", ""},
		{"construction stays valid", "struct Point { x: u8 }\nfn f() -> u8 { let p = Point(x: 1u8); return p.x; }", ""},
		{"function value stays valid", "fn h() -> u8 { return 1u8; }\nfn f() -> u8 { let g = h; return g(); }", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := batch8Codes(t, tc.src); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
