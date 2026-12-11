package llvm

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/types"
)

func emitForTest(t *testing.T, m *ir.Module) string {
	t.Helper()
	text, err := Emit(m, "aarch64-apple-darwin", "13.0")
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func compileHarness(t *testing.T, text, harness string) string {
	t.Helper()
	if err := exec.Command("xcrun", "--find", "clang").Run(); err != nil {
		t.Skip("xcrun clang unavailable")
	}
	dir := t.TempDir()
	ll, c, exe := filepath.Join(dir, "test.ll"), filepath.Join(dir, "test.c"), filepath.Join(dir, "test")
	if err := os.WriteFile(ll, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c, []byte(harness), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("xcrun", "clang", "-target", "arm64-apple-macosx13.0", "-O2", ll, c, "-o", exe).CombinedOutput(); err != nil {
		t.Fatalf("clang: %v\n%s\n%s", err, out, text)
	}
	return exe
}

// expectTrap runs cmd and requires the E12 termination by SIGABRT, no
// standard output and, on standard error, exactly the trap record of kind
// at span (E11, B10), with operand renderings for assert_eq (X6).
func expectTrap(t *testing.T, cmd *exec.Cmd, kind, span string, operands ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Errorf("%v: want a trap, got %v", cmd.Args, err)
		return
	}
	status := exit.Sys().(syscall.WaitStatus)
	want := `pert-trap {"kind":"` + kind + `","span":` + span
	if len(operands) == 2 {
		want += `,"operands":["` + operands[0] + `","` + operands[1] + `"]`
	}
	want += "}\n"
	if !status.Signaled() || status.Signal() != syscall.SIGABRT || stdout.Len() != 0 || stderr.String() != want {
		t.Errorf("%v: got %v, stdout %q, stderr %q; want SIGABRT and stderr %q", cmd.Args, status, stdout.String(), stderr.String(), want)
	}
}

const siteSpan = `["app/src/t.pert",1,2]`

func TestTrapEvidence(t *testing.T) {
	other := source.Span{File: &source.File{Path: `app/src/"q".pert`}, Start: 30, End: 41}
	b := &fb{f: &ir.Func{Name: "app::t::shift", Exported: "pert_shift", CABI: true, Result: u32}}
	entry := b.block(u32, u32)
	b.f.Params = entry.Params
	shifted := b.op(entry, &ir.Op{Kind: ir.Shl, Args: b.f.Params}, u32)
	entry.Term = &ir.Return{Value: shifted}
	u := &fb{f: &ir.Func{Name: "app::t::never", Exported: "pert_never", CABI: true}}
	u.block().Term = &ir.Trap{Kind: "unreachable_executed", Site: other}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f, u.f}})
	if strings.Contains(text, "llvm.trap") || strings.Count(text, "call void @pert.trap(") != 2 {
		t.Errorf("want two reporting trap paths and no llvm.trap:\n%s", text)
	}
	exe := compileHarness(t, text, `#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
extern uint32_t pert_shift(uint32_t, uint32_t);
extern void pert_never(void);
int main(int argc, char **argv) {
	if (argc < 2) pert_never();
	printf("%u\n", pert_shift(1, (uint32_t)atoi(argv[1])));
	return 0;
}
`)
	if out, err := exec.Command(exe, "31").Output(); err != nil || string(out) != "2147483648\n" {
		t.Fatalf("valid shift: %q, %v", out, err)
	}
	expectTrap(t, exec.Command(exe, "32"), "invalid_shift_count", siteSpan)
	expectTrap(t, exec.Command(exe), "unreachable_executed", `["app/src/\"q\".pert",30,41]`)
}

func TestVariants(t *testing.T) {
	option := &types.Option{Elem: u32}
	result := &types.Result{Ok: u32, Err: u8}
	b := &fb{f: &ir.Func{Name: "app::t::variants", Exported: "pert_variants", CABI: true, Result: u32}}
	entry := b.block(u32)
	b.f.Params = entry.Params
	input := b.f.Params[0]
	some, none := b.block(), b.block()
	optionSwitch := b.block(option)
	zero := b.op(entry, &ir.Op{Kind: ir.Const, Lit: "0"}, u32)
	isZero := b.op(entry, &ir.Op{Kind: ir.Eq, Args: []*ir.Value{input, zero}}, boolT)
	entry.Term = &ir.Branch{Cond: isZero, Then: none, Else: some}
	someValue := b.op(some, &ir.Op{Kind: ir.MakeVariant, Variant: 1, Args: []*ir.Value{input}}, option)
	noneValue := b.op(none, &ir.Op{Kind: ir.MakeVariant, Variant: 0}, option)
	some.Term = &ir.Jump{To: optionSwitch, Args: []*ir.Value{someValue}}
	none.Term = &ir.Jump{To: optionSwitch, Args: []*ir.Value{noneValue}}
	optionValue := optionSwitch.Params[0]
	optionTag := b.op(optionSwitch, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{optionValue}}, usize)
	makeOk, makeErr := b.block(), b.block()
	optionSwitch.Term = &ir.Switch{Value: optionTag, Values: []uint64{0, 1}, Cases: []*ir.Block{makeErr, makeOk}}
	resultSwitch := b.block(result)
	payload := b.op(makeOk, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{optionValue}}, u32)
	okValue := b.op(makeOk, &ir.Op{Kind: ir.MakeVariant, Variant: 0, Args: []*ir.Value{payload}}, result)
	makeOk.Term = &ir.Jump{To: resultSwitch, Args: []*ir.Value{okValue}}
	errCode := b.op(makeErr, &ir.Op{Kind: ir.Const, Lit: "7"}, u8)
	errValue := b.op(makeErr, &ir.Op{Kind: ir.MakeVariant, Variant: 1, Args: []*ir.Value{errCode}}, result)
	makeErr.Term = &ir.Jump{To: resultSwitch, Args: []*ir.Value{errValue}}
	resultValue := resultSwitch.Params[0]
	resultTag := b.op(resultSwitch, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{resultValue}}, usize)
	okBlock, errBlock, invalid := b.block(), b.block(), b.block()
	resultSwitch.Term = &ir.Switch{Value: resultTag, Values: []uint64{0, 1}, Cases: []*ir.Block{okBlock, errBlock}, Default: invalid}
	okPayload := b.op(okBlock, &ir.Op{Kind: ir.VariantPayload, Variant: 0, Args: []*ir.Value{resultValue}}, u32)
	okBlock.Term = &ir.Return{Value: okPayload}
	errPayload := b.op(errBlock, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{resultValue}}, u8)
	code := b.op(errBlock, &ir.Op{Kind: ir.Convert, Args: []*ir.Value{errPayload}}, u32)
	errBlock.Term = &ir.Return{Value: code}
	invalid.Term = &ir.Trap{Kind: "unreachable_executed", Site: site}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f}})
	for _, fragment := range []string{"phi { i8, i32 }", "phi { i8, i32, i8 }", "switch i64", "; trap unreachable_executed app/src/t.pert:1-2"} {
		if !strings.Contains(text, fragment) {
			t.Errorf("missing %q in:\n%s", fragment, text)
		}
	}
	exe := compileHarness(t, text, `#include <stdint.h>
extern uint32_t pert_variants(uint32_t);
int main(void) { return pert_variants(41) != 41 || pert_variants(0) != 7; }
`)
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}
}

func TestBranchArgumentsAfterCheck(t *testing.T) {
	b := &fb{f: &ir.Func{Name: "app::t::branch", Exported: "pert_branch", CABI: true, Result: u32}}
	entry := b.block(u32)
	b.f.Params = entry.Params
	input := b.f.Params[0]
	join := b.block(u32)
	one := b.op(entry, &ir.Op{Kind: ir.Const, Lit: "1"}, u32)
	sum := b.op(entry, &ir.Op{Kind: ir.Add, Args: []*ir.Value{input, one}}, u32)
	cond := b.op(entry, &ir.Op{Kind: ir.Eq, Args: []*ir.Value{input, one}}, boolT)
	entry.Term = &ir.Branch{Cond: cond, Then: join, Else: join, ThenArgs: []*ir.Value{sum}, ElseArgs: []*ir.Value{one}}
	join.Term = &ir.Return{Value: join.Params[0]}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f}})
	exe := compileHarness(t, text, `#include <stdint.h>
extern uint32_t pert_branch(uint32_t);
int main(void) { return pert_branch(1) != 2 || pert_branch(0) != 1; }
`)
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckedDivision(t *testing.T) {
	i32 := types.Typ[types.I32]
	b := &fb{f: &ir.Func{Name: "app::t::div", Exported: "pert_div", CABI: true, Result: i32}}
	entry := b.block(i32, i32)
	b.f.Params = entry.Params
	quotient := b.op(entry, &ir.Op{Kind: ir.Div, Args: b.f.Params}, i32)
	entry.Term = &ir.Return{Value: quotient}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f}})
	for _, kind := range []string{"zero_divisor", "integer_overflow"} {
		if !strings.Contains(text, "; trap "+kind+" app/src/t.pert:1-2") {
			t.Errorf("missing %s trap site:\n%s", kind, text)
		}
	}
	exe := compileHarness(t, text, `#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
extern int32_t pert_div(int32_t, int32_t);
int main(int argc, char **argv) {
	printf("%d\n", pert_div(atoi(argv[1]), atoi(argv[2])));
	return 0;
}
`)
	if out, err := exec.Command(exe, "-21", "3").Output(); err != nil || string(out) != "-7\n" {
		t.Fatalf("valid division: %q, %v", out, err)
	}
	expectTrap(t, exec.Command(exe, "21", "0"), "zero_divisor", siteSpan)
	expectTrap(t, exec.Command(exe, "-2147483648", "-1"), "integer_overflow", siteSpan)
}

func TestDirectCallsAndCABI(t *testing.T) {
	i8 := types.Typ[types.I8]
	ext := &ir.Func{Name: "app::c::c_select", Extern: true, ExternSymbol: "c_select", CABI: true, Result: i8,
		Params: []*ir.Value{{ID: 1, Type: boolT}, {ID: 2, Type: i8}}}
	helper := &fb{f: &ir.Func{Name: "app::t::helper", Result: i8}}
	entry := helper.block(boolT, i8)
	helper.f.Params = entry.Params
	selected := helper.op(entry, &ir.Op{Kind: ir.Call, Callee: ext.Name, Args: entry.Params}, i8)
	entry.Term = &ir.Return{Value: selected}
	b := &fb{f: &ir.Func{Name: "app::t::call", Exported: "pert_call", CABI: true, Result: i8}}
	entry = b.block(boolT, i8)
	b.f.Params = entry.Params
	called := b.op(entry, &ir.Op{Kind: ir.Call, Callee: helper.f.Name, Args: entry.Params}, i8)
	entry.Term = &ir.Return{Value: called}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f, helper.f, ext}})
	for _, fragment := range []string{`define internal i8 @"app::t::helper"`, `declare signext i8 @c_select(i1 zeroext, i8 signext)`, `call signext i8 @c_select`, `define signext i8 @pert_call(i1 zeroext`, `i8 signext %`} {
		if !strings.Contains(text, fragment) {
			t.Errorf("missing %q in:\n%s", fragment, text)
		}
	}
	exe := compileHarness(t, text, `#include <stdint.h>
extern int8_t pert_call(_Bool, int8_t);
int8_t c_select(_Bool pick, int8_t value) { return pick ? value : 17; }
int main(void) { return pert_call(1, -42) != -42 || pert_call(0, -42) != 17; }
`)
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}
}

// A13, A18, G11: two compatible declarations of one C symbol share one
// LLVM declaration; incompatible ones are an error, not invalid IR.
func TestExternAliasesShareDeclaration(t *testing.T) {
	i8 := types.Typ[types.I8]
	ext := func(name string, result types.Type) *ir.Func {
		return &ir.Func{Name: name, Extern: true, ExternSymbol: "c_id", CABI: true, Result: result,
			Params: []*ir.Value{{ID: 1, Type: i8}}}
	}
	first, alias := ext("app::c::c_id", i8), ext("app::c::c_id_alias", i8)
	b := &fb{f: &ir.Func{Name: "app::t::call", Exported: "pert_call", CABI: true, Result: i8}}
	entry := b.block(i8)
	b.f.Params = entry.Params
	x := b.op(entry, &ir.Op{Kind: ir.Call, Callee: first.Name, Args: entry.Params}, i8)
	y := b.op(entry, &ir.Op{Kind: ir.Call, Callee: alias.Name, Args: []*ir.Value{x}}, i8)
	entry.Term = &ir.Return{Value: y}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{b.f, first, alias}})
	if n := strings.Count(text, "declare signext i8 @c_id("); n != 1 {
		t.Errorf("%d declarations of c_id in:\n%s", n, text)
	}
	exe := compileHarness(t, text, `#include <stdint.h>
extern int8_t pert_call(int8_t);
int8_t c_id(int8_t value) { return value + 1; }
int main(void) { return pert_call(40) != 42; }
`)
	if err := exec.Command(exe).Run(); err != nil {
		t.Fatal(err)
	}

	conflict := ext("app::c::c_id_wide", types.Typ[types.I64])
	if _, err := Emit(&ir.Module{Funcs: []*ir.Func{first, conflict}}, "aarch64-apple-darwin", "13.0"); err == nil {
		t.Error("conflicting declarations of one C symbol are emitted")
	}
}
