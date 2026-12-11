package check

import (
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/targetfile"
)

// T150 (T133 #7), G11, A19, A23, T16: every C form that A19 admits
// normalizes for the binding catalog. It matches its pinned signature and
// a different pinned signature is ABI.0003. A signature whose @repr(C)
// struct already has TYPE.0011 is a dependent failure (D6), not TOOL.0015.
func TestBindingForms(t *testing.T) {
	const structs = `@repr(C) struct Quad { a: f32, b: f32, c: f32, d: f32 }
@repr(C) struct MixF { a: f32, b: f64 }
@repr(C) struct One { a: u8 }
@repr(C) struct Pair { a: u32, b: u32 }
@repr(C) struct Wrap { p: [Pair; 2], tag: u8 }
`
	cases := []struct{ name, decl, params, result, other, otherResult string }{
		{"small integers", "(a: u8, b: i8, c: u16, d: i16) -> i16", "u8 i8 u16 i16", "i16", "u8 i8 u16 u16", "i16"},
		{"pointer-width integers", "(a: usize, b: isize) -> usize", "u64 i64", "u64", "u64 u64", "u64"},
		{"pointer to a struct", "(p: RawPtr<Pair>) -> RawPtr<Pair>", "ptr", "ptr", "u64", "ptr"},
		{"four-float HFA and mixed floats", "(q: Quad, m: MixF) -> MixF", "struct(f32,f32,f32,f32) struct(f32,f64)", "struct(f32,f64)", "struct(f32,f32,f32,f32) struct(f64,f32)", "struct(f32,f64)"},
		{"one-byte struct", "(o: One) -> One", "struct(u8)", "struct(u8)", "struct(i8)", "struct(u8)"},
		{"array of structs in a struct", "(w: Wrap) -> Wrap", "struct(array(2,struct(u32,u32)),u8)", "struct(array(2,struct(u32,u32)),u8)", "struct(array(3,struct(u32,u32)),u8)", "struct(array(2,struct(u32,u32)),u8)"},
		{"returned callback", "() -> extern(C) fn(u32) -> u32", "", "fn(u32,u32)", "", "fn(u32,u64)"},
		{"callback with context", "(cb: extern(C) fn(RawPtr<u8>, u32) -> u32, ctx: RawPtr<u8>) -> u32", "fn(u32,ptr,u32) ptr", "u32", "fn(u32,ptr) ptr", "u32"},
		{"callback of structs", "(cb: extern(C) fn(Pair, Quad) -> MixF) -> MixF", "fn(struct(f32,f64),struct(u32,u32),struct(f32,f32,f32,f32))", "struct(f32,f64)", "fn(struct(f32,f64),struct(u32,u32))", "struct(f32,f64)"},
		{"void result", "(n: u32)", "u32", "void", "u32", "u32"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := structs + `@unsafe_call("none") @authority(none) extern(C, "x") fn x` + tc.decl + ";"
			for _, pinned := range []struct{ params, result, want string }{{tc.params, tc.result, ""}, {tc.other, tc.otherResult, "ABI.0003"}} {
				if got := bindingCodes(t, src, pinned.params, pinned.result); got != pinned.want {
					t.Errorf("pinned %q: codes %q, want %q", pinned.params, got, pinned.want)
				}
			}
		})
	}
	// D6: the struct's own TYPE.0011 explains the signature.
	src := structs + "@repr(C) struct Bad { b: bool, n: u8 }\n" + `@unsafe_call("none") @authority(none) extern(C, "x") fn x(b: Bad) -> u32;`
	if got := bindingCodes(t, src, "struct(u8,u8)", "u32"); got != "TYPE.0011" {
		t.Errorf("struct with a field without C layout: codes %q, want TYPE.0011 alone", got)
	}
}

// bindingCodes runs the checks before Bindings and Bindings itself against
// one pinned signature of symbol x for aarch64-apple-darwin.
func bindingCodes(t *testing.T, src, params, result string) string {
	t.Helper()
	prog := program(t, map[string]string{"app::a": src})
	ds := append(Collect(prog), Resolve(prog)...)
	ds = append(ds, DeclTypes(prog)...)
	ds = append(ds, Authority(prog)...)
	ds = append(ds, Bodies(prog, 64)...)
	prog.RecordCheckFailures(ds)
	sig := targetfile.Signature{Symbol: "x", CallingConvention: prog.TargetDescriptor(macTarget).CallingConvention,
		Params: strings.Fields(params), Result: result}
	if sig.Params == nil {
		sig.Params = []string{}
	}
	ds = append(ds, Bindings(prog, plan.Target{ID: macTarget, MinOS: "13.0"}, map[string]targetfile.Signature{"x": sig})...)
	var codes []string
	for _, d := range ds {
		codes = append(codes, d.Code)
	}
	return strings.Join(codes, " ")
}
