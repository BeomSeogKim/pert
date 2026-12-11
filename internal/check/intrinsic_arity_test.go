package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// T157 (T151 F1), S26, B4: an intrinsic called with the wrong number of
// arguments is TYPE.0007 and nothing else, in every context that consumes
// its value, including the required constants that evaluate it; no stage
// panics.
func TestIntrinsicArityContexts(t *testing.T) {
	var names []string
	for name, obj := range Prelude().Names {
		if b, ok := obj.(*Builtin); ok && b.Kind == BuiltinFunc {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var calls []string
	for _, name := range names {
		typeArgs, count, ok := intrinsicArity(name)
		if !ok {
			continue
		}
		head := name
		if typeArgs != 0 {
			head += "<u8>"
		}
		for _, n := range []int{count - 1, count + 1} {
			if n < 0 {
				continue
			}
			calls = append(calls, head+"("+strings.TrimSuffix(strings.Repeat("1u8, ", n), ", ")+")")
		}
	}
	contexts := []string{
		"fn f() { match C {} }",
		"fn f() { if C {} }",
		"fn f() { _ = C + 1u8; }",
		"fn g(x: u8) { _ = x; } fn f() { g(C); }",
		"fn f(a: read [u8; 2]) { _ = a[C]; }",
		"fn f() -> u8 { return C; }",
		"fn f() { let x = C; _ = x; }",
		"fn f() { while C {} }",
		"fn f() { _ = [0u8; C]; }",
		"const K: u8 = C;",
		"struct S { a: [u8; C] }",
		"@repr(u8)\nenum E { A = C }",
	}
	for _, ctx := range contexts {
		for _, call := range calls {
			src := strings.ReplaceAll(ctx, "C", call)
			t.Run(fmt.Sprintf("%s/%s", ctx, call), func(t *testing.T) {
				prog, ds, _ := targetProgram(t, src, macTarget)
				all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
				all = append(all, LoansTarget(prog, macTarget)...)
				var got []string
				for _, d := range all {
					got = append(got, d.Code)
				}
				slices.Sort(got)
				got = slices.Compact(got)
				if !slices.Equal(got, []string{"TYPE.0007"}) {
					t.Errorf("codes %v, want [TYPE.0007]", got)
				}
			})
		}
	}
}
