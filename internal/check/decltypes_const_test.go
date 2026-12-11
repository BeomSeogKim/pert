package check

import (
	"slices"
	"testing"

	"pert/internal/syntax"
	"pert/internal/types"
)

// T9, T21, T29, I19: an array length in a declaration type and an enum
// discriminant are evaluated by the constant evaluator.
func TestDeclConstDiagnostics(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"length operation", "const N: usize = 3;\nfn f(x: read [u8; N * 2 - 1]) {}", ""},
		{"length if", "fn f(x: read [u8; if N < 4 { 2 } else { 3 }]) {}\nconst N: usize = 3;", ""},
		// D6, R09-9: a type error in a length is typing's to report, in Bodies
		// (TestRequiredConstForms); DeclTypes defers its own failure.
		{"length unsuffixed comparison", "fn f(x: read [u8; if 1 < 2 { 2 } else { 3 }]) {}", ""},
		{"length match", "enum K { A, B }\nconst k: K = K::B;\nfn f(x: read [u8; match k { K::A => 1, K::B => 2 }]) {}", ""},
		{"length char match", "fn f(x: read [u8; match 'a' { 'a' => 1, _ => 2 }]) {}", ""},
		{"length unit match", "fn f(x: read [u8; match () { () => 1 }]) {}", ""},
		{"length in a struct", "const N: usize = 2;\nstruct S { a: [u8; N + 1] }", ""},
		{"length underflow", "fn f(x: read [u8; 2 - 3]) {}", "CONST.0003"},
		{"length type", "fn f(x: read [u8; 1 == 1]) {}", ""},
		// D6: the cycle is the constants' to report, in Bodies (TestRequiredConstForms).
		{"length cycle", "const N: usize = M;\nconst M: usize = N;\nfn f(x: read [u8; N]) {}", ""},
		{"length division", "fn f(x: read [u8; 7 / 2 + 7 % 2]) {}", ""},
		{"length bits", "fn f(x: read [u8; (1 << 3 | 1) ^ 2 & 3]) {}", ""},
		{"length shift count", "fn f(x: read [u8; 1 >> 64]) {}", "CONST.0003"},
		{"length zero divisor", "fn f(x: read [u8; 1 / (2 - 2)]) {}", "CONST.0003"},
		{"length zero remainder", "fn f(x: read [u8; 1 % 0]) {}", "CONST.0003"},
		{"length signed operations", "const M: i8 = -128;\nconst Z: i8 = M % -1;\nfn f(x: read [u8; if Z + (~M) - 127 + (M >> 7) + 1 == 0 { 1 } else { 2 }]) {}", ""},
		{"length signed division overflow", "const M: i8 = -128;\nfn f(x: read [u8; convert<usize>(M / -1)]) {}", "CONST.0003"},
		{"length negation overflow", "const M: i8 = -128;\nfn f(x: read [u8; convert<usize>(-M)]) {}", "CONST.0003"},
		{"length unsigned negation", "const M: u8 = 1;\nfn f(x: read [u8; convert<usize>(-M)]) {}", ""},
		{"length unsigned complement", "const M: u8 = 250;\nfn f(x: read [u8; convert<usize>(~M)]) {}", ""},
		{"length shift discards", "const M: u8 = 255;\nfn f(x: read [u8; convert<usize>(M << 4)]) {}", ""},
		{"length layout query", "fn f(x: read [u8; sizeof(u32)]) {}", "TOOL.0015"},
		{"length target constant", "fn f(x: read [u8; if target::os == target::Os::Linux { 1 } else { 2 }]) {}", "TOOL.0015"},
		{"length literal outside usize", "fn f(x: read [u8; 1 + 99999999999999999999999]) {}", "TYPE.0003"},
		{"discriminant constant", "const BASE: u8 = 10;\n@repr(u8)\nenum E { A = BASE, B = BASE + 1, C = (BASE) * 2 }", ""},
		{"discriminant repeats", "@repr(u8)\nenum E { A = 1 + 1, B = 2 }", "TYPE.0018"},
		{"discriminant overflow", "@repr(u8)\nenum E { A = 255 + 1 }", "CONST.0003"},
		// T36: a well-typed discriminant of another type is TYPE.0001.
		{"discriminant type", "@repr(u8)\nenum E { A = 1u16 + 1 }", "TYPE.0001"},
		{"discriminant constant type", "const W: u16 = 1;\n@repr(u8)\nenum E { A = W }", "TYPE.0001"},
		{"discriminant negative constant", "@repr(u8)\nenum E { A = -N }\nconst N: u8 = 1;", "CONST.0002"},
		{"discriminant layout query", "@repr(usize)\nenum E { A = sizeof(u64) }", "TOOL.0015"},
		{"discriminant cycle", "const X: u8 = Y;\nconst Y: u8 = X;\n@repr(u8)\nenum E { A = X }", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, got := declTypeCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

// T9, T21: the evaluated length is the array type's, and each evaluated
// discriminant is recorded for lowering (K5).
func TestDeclConstValues(t *testing.T) {
	src := `const N: usize = 3;
fn f(x: read [u8; N * 2 - 1]) {}
fn g(x: read [u8; 7 / 2 + 7 % 2]) {}
fn h(x: read [u8; ((1 << 3) | 1) ^ (2 & 3)]) {}
const M: i8 = -128;
const Z: i8 = M % -1;
fn i(x: read [u8; if Z + (~M) - 127 + (M >> 7) + 1 == 0 { 1 } else { 2 }]) {}
const S: i32 = -7;
fn j(x: read [u8; if S / 2 == -3 && S % 2 == -1 { 1 } else { 2 }]) {}
const W: u8 = 250;
const V: u8 = 255;
fn k(x: read [u8; convert<usize>(~W) + convert<usize>(V << 4)]) {}
fn l(x: read [u8; match 'b' { 'a' => 1, 'b' => 6, _ => 2 }]) {}
const BASE: u8 = 10;
@repr(u8)
enum E { A = BASE, B = BASE + 1, C = 7 }`
	prog, got := declTypeCodes(t, map[string]string{"app::a": src})
	if got != "" {
		t.Fatalf("diagnostics %q", got)
	}
	var lengths []uint64
	var discriminants []string
	for _, decl := range prog.Packages[0].Modules[0].File.Decls {
		switch d := decl.(type) {
		case *syntax.FnDecl:
			if a, ok := prog.Info.TypeOf[d.Params[0].Type].(*types.Array); ok {
				lengths = append(lengths, a.Len)
			}
		case *syntax.EnumDecl:
			for _, v := range d.Variants {
				discriminants = append(discriminants, prog.Info.Discriminants[v].String())
			}
		}
	}
	if want := []uint64{5, 4, 11, 1, 1, 245, 6}; !slices.Equal(lengths, want) {
		t.Errorf("lengths %v, want %v", lengths, want)
	}
	if want := "10 11 7"; len(discriminants) != 3 || discriminants[0]+" "+discriminants[1]+" "+discriminants[2] != want {
		t.Errorf("discriminants %v, want %s", discriminants, want)
	}
}

// T9, T29: a body sees the declaration's evaluated length.
func TestDeclConstBodies(t *testing.T) {
	src := "const N: usize = 2;\nfn f(x: [u8; N + 2]) -> [u8; 4] { let y: [u8; N * 2] = x; return y; }\nfn g() -> usize { let z: [u16; N + 1] = [0; 3]; return len(z[..]); }"
	if got := bodyCodes(t, map[string]string{"app::a": src}); got != "" {
		t.Errorf("got %q", got)
	}
}
