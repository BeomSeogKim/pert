package check

import (
	"testing"

	"pert/internal/syntax"
	"pert/internal/types"
)

// T15, T16, T32: sizes and alignments on a 64-bit v0 target, and the
// offsets of T17.
func TestLayout(t *testing.T) {
	prog := program(t, map[string]string{"app::a": `
		@repr(C) struct S { a: u8, b: u64, c: u16 }
		struct Empty {}
		struct Cycle { c: Cycle }
		@repr(u32) enum R { A = 1 }
		enum E { A, B }
		enum P { A(u8) }
		enum M { A(u8, u32), B, C(u16, u64) }
		enum Loop { A(u8, Loop) }
	`})
	Collect(prog)
	Resolve(prog)
	DeclTypes(prog)
	named := map[string]types.Type{}
	for _, d := range prog.Packages[0].Modules[0].File.Decls {
		var id *syntax.Ident
		switch d := d.(type) {
		case *syntax.StructDecl:
			id = d.Name
		case *syntax.EnumDecl:
			id = d.Name
		}
		named[id.Name] = prog.Info.Defs[id].(*TypeObj).Named
	}
	u8, u64 := types.Typ[types.U8], types.Typ[types.U64]
	cases := []struct {
		name        string
		t           types.Type
		size, align uint64
		state       LayoutState
	}{
		{"C struct", named["S"], 24, 8, Sized},
		{"empty struct", named["Empty"], 0, 1, Sized},
		{"by-value cycle", named["Cycle"], 0, 0, Unsized},
		{"repr enum", named["R"], 4, 4, Sized},
		{"native enum", named["E"], 1, 1, Sized},
		{"payload enum", named["P"], 2, 1, Sized},
		{"several payloads", named["M"], 24, 8, Sized}, // T20: tag, u8, u32, u16, u64
		{"payload cycle", named["Loop"], 0, 0, Unsized},
		{"unit", types.Typ[types.Unit], 0, 1, Sized},
		{"never", types.Typ[types.Never], 0, 1, Sized},
		{"char", types.Typ[types.Char], 4, 4, Sized},
		{"bool", types.Typ[types.Bool], 1, 1, Sized},
		{"usize", types.Typ[types.Usize], 8, 8, Sized},
		{"text", types.Typ[types.Text], 0, 0, Unsized},
		{"bytes", &types.Slice{Elem: u8}, 0, 0, Unsized},
		{"view", &types.View{Seq: &types.Slice{Elem: u8}}, 16, 8, Sized},
		{"empty array", &types.Array{Elem: u64, Len: 0}, 0, 8, Sized},
		{"array of structs", &types.Array{Elem: named["S"], Len: 3}, 72, 8, Sized},
		{"array beyond usize", &types.Array{Elem: u64, Len: 1 << 61}, 0, 0, Unsized},
		{"option", &types.Option{Elem: types.Typ[types.U32]}, 8, 4, Sized},
		{"result", &types.Result{Ok: u8, Err: u64}, 16, 8, Sized},
		{"raw pointer", &types.RawPtr{Elem: u8}, 8, 8, Sized},
		{"C callback", &types.Func{C: true, Result: types.Typ[types.Unit]}, 8, 8, Sized},
		{"invalid", types.Typ[types.Invalid], 0, 0, Unknown},
	}
	for _, tc := range cases {
		size, align, state := Layout(tc.t, 64)
		if size != tc.size || align != tc.align || state != tc.state {
			t.Errorf("%s: got %d, %d, %d; want %d, %d, %d", tc.name, size, align, state, tc.size, tc.align, tc.state)
		}
	}
	for i, want := range []uint64{0, 8, 16} {
		if got, state := FieldOffset(named["S"].(*types.Named), i, 64); got != want || state != Sized {
			t.Errorf("offset of field %d: got %d (%d), want %d", i, got, state, want)
		}
	}
}

func TestLayoutQueryDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		// Y19, K12, Q35: layout names have no ordinary value form.
		{"grouped sizeof", "fn f() -> usize { return (sizeof)(1u8); }", "NAME.0001@sizeof"},
		{"grouped alignof", "fn f() -> usize { return (alignof)(1u8); }", "NAME.0001@alignof"},
		{"grouped offsetof", "fn f() -> usize { return (offsetof)(1u8); }", "NAME.0001@offsetof"},
		{"grouped sizeof in a discriminant", "@repr(usize) enum E { A = (sizeof)(1u8) }", "NAME.0001@sizeof"},
		// T17: an existing accessible direct field is required.
		{"missing field of built-in", "fn f() -> usize { return offsetof(Threads, missing); }", "TYPE.0012@missing"},
		{"missing field of opaque layout", "struct S { t: Threads } fn f() -> usize { return offsetof(S, missing); }", "TYPE.0012@missing"},
		{"ordinary layout queries", "struct S { n: u8 } fn f() -> usize { return sizeof(S) + alignof(S) + offsetof(S, n); }", ""},
		// T32, A27: a grant makes every aggregate containing it by value unsized.
		{"size of grant", "fn f() -> usize { return sizeof(Threads); }", "TYPE.0012@sizeof(Threads)"},
		{"alignment of grant", "fn f() -> usize { return alignof(Threads); }", "TYPE.0012@alignof(Threads)"},
		{"size of allocator grant", "fn f() -> usize { return sizeof(Allocator); }", "TYPE.0012@sizeof(Allocator)"},
		{"size of grant struct", "struct S { t: Threads } fn f() -> usize { return sizeof(S); }", "TYPE.0012@sizeof(S)"},
		{"alignment of grant enum", "enum E { Plain, Granted(Threads) } fn f() -> usize { return alignof(E); }", "TYPE.0012@alignof(E)"},
		{"size of empty grant array", "fn f() -> usize { return sizeof([Threads; 0]); }", "TYPE.0012@sizeof([Threads; 0])"},
		{"alignment of nested grant", "fn f() -> usize { return alignof(Result<u8, Option<Allocator>>); }", "TYPE.0012@alignof(Result<u8, Option<Allocator>>)"},
		{"offset of grant field", "struct S { t: Threads } fn f() -> usize { return offsetof(S, t); }", "TYPE.0012@offsetof(S, t)"},
		{"offset preceding grant field", "struct S { n: u8, t: Threads } fn f() -> usize { return offsetof(S, n); }", "TYPE.0012@offsetof(S, n)"},
		{"function taking a grant", "fn f() -> usize { return sizeof(fn(read Threads) -> u8); }", ""},
		{"view of grants", "fn f() -> usize { return sizeof(View<Slice<Threads>>); }", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// T17, T32, K12, I19: the same diagnostic applies in required constants.
func TestGrantLayoutInRequiredConstants(t *testing.T) {
	tests := []struct{ name, src, query string }{
		{"constant initializer", "const N: usize = sizeof(Threads);", "sizeof(Threads)"},
		{"declaration array length", "struct S { bytes: [u8; alignof(Allocator)] }", "alignof(Allocator)"},
		{"enum discriminant", "struct S { n: u8, t: Threads } @repr(usize) enum E { A = offsetof(S, n) }", "offsetof(S, n)"},
		{"repeat count", "fn f() { _ = [0u8; sizeof([Threads; 0])]; }", "sizeof([Threads; 0])"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			want := "TYPE.0012@" + test.query
			if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": test.src}, "aarch64-apple-darwin"); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// D6, T9, T17: an array length in a body has one diagnostic per failed query.
func TestLocalArrayLengthLayoutDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"unsized query", `fn f() { let x: [u8; sizeof(Bytes)] = [0u8]; }`, "TYPE.0012@sizeof(Bytes)"},
		{"unsized element", `fn f() { let x: [u8; sizeof([Bytes; 2])] = [0u8]; }`, "TYPE.0012@sizeof([Bytes; 2])"},
		{"independent queries", `fn f() { let x: [u8; sizeof(Bytes) + alignof(Bytes)] = [0u8]; }`, "TYPE.0012@sizeof(Bytes) TYPE.0012@alignof(Bytes)"},
		{"unselected arm", `fn f() { let x: [u8; if true { 1usize } else { sizeof(Bytes) }] = [0u8]; }`, "TYPE.0012@sizeof(Bytes)"},
		{"nested type argument", `fn f() { _ = sizeof(Option<[u8; sizeof(Bytes)]>); }`, "TYPE.0012@sizeof(Bytes)"},
		{"valid length", `fn f() { let x: [u8; sizeof(u8)] = [0u8]; }`, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": test.src}, "aarch64-apple-darwin"); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// T9, T17, T21, I19: a required layout query can size a declaration
// or provide an enum discriminant on the selected target.
func TestBuiltinEnumLayoutInDeclarations(t *testing.T) {
	const src = `
struct S { options: [Option<ThreadError>; 3], value: u32 }
@repr(usize) enum Layout { ValueOffset = offsetof(S, value) }
struct T { data: [u8; if checked_enum<Layout>(8usize) == Some(Layout::ValueOffset) && alignof(target::Os) == 1usize { 1usize } else { 1usize / 0usize }] }
`
	for _, target := range []string{"aarch64-apple-darwin", "x86_64-unknown-linux-gnu", "x86_64-pc-windows-msvc"} {
		t.Run(target, func(t *testing.T) {
			if got := requiredConstCodesOnTarget(t, map[string]string{"app::a": src}, target); got != "" {
				t.Errorf("diagnostics %q", got)
			}
		})
	}
}
