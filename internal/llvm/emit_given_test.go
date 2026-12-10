package llvm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/source"
	"pert/internal/types"
)

var site = source.Span{File: &source.File{Path: "app/src/t.pert"}, Start: 1, End: 2}

type fb struct {
	f   *ir.Func
	ids int
}

func (b *fb) val(t types.Type) *ir.Value { b.ids++; return &ir.Value{ID: b.ids, Type: t} }
func (b *fb) block(params ...types.Type) *ir.Block {
	b.ids++
	blk := &ir.Block{ID: b.ids}
	for _, t := range params {
		blk.Params = append(blk.Params, b.val(t))
	}
	b.f.Blocks = append(b.f.Blocks, blk)
	return blk
}
func (b *fb) op(blk *ir.Block, op *ir.Op, t types.Type) *ir.Value {
	if t != nil {
		op.Result = b.val(t)
	}
	if op.Site.File == nil {
		op.Site = site
	}
	blk.Ops = append(blk.Ops, op)
	return op.Result
}

var u32, usize, u8, boolT = types.Typ[types.U32], types.Typ[types.Usize], types.Typ[types.U8], types.Typ[types.Bool]

// add(a, b) = a + b, checked, exported as pert_add.
func addModule() *ir.Module {
	b := &fb{f: &ir.Func{Name: "app::t::add", Exported: "pert_add", CABI: true, Result: u32}}
	entry := b.block(u32, u32)
	b.f.Params = entry.Params
	sum := b.op(entry, &ir.Op{Kind: ir.Add, Args: entry.Params}, u32)
	entry.Term = &ir.Return{Value: sum}
	return &ir.Module{Path: "app::t", Target: "aarch64-apple-darwin", Funcs: []*ir.Func{b.f}}
}

// sum(k) = [1, 2, 3][0] + ... + [1, 2, 3][k-1] through a loop over a view;
// k > 3 traps index_out_of_bounds. Exported as pert_sum.
func sumModule() *ir.Module {
	arr := &types.Array{Elem: usize, Len: 3}
	view := &types.View{Seq: &types.Slice{Elem: usize}}
	b := &fb{f: &ir.Func{Name: "app::t::sum", Exported: "pert_sum", CABI: true, Result: usize}}
	slot := &ir.Slot{ID: 1, Name: "a", Type: arr}
	b.f.Slots = []*ir.Slot{slot}
	entry := b.block(usize)
	b.f.Params = entry.Params
	loop := b.block(usize, usize) // i, acc
	body := b.block()
	done := b.block()
	c := func(blk *ir.Block, lit string) *ir.Value {
		return b.op(blk, &ir.Op{Kind: ir.Const, Lit: lit}, usize)
	}
	elems := []*ir.Value{c(entry, "1"), c(entry, "2"), c(entry, "3")}
	a := b.op(entry, &ir.Op{Kind: ir.MakeArray, Args: elems}, arr)
	b.op(entry, &ir.Op{Kind: ir.Store, Args: []*ir.Value{a}, Slot: slot}, nil)
	zero := c(entry, "0")
	entry.Term = &ir.Jump{To: loop, Args: []*ir.Value{zero, zero}}
	i, acc := loop.Params[0], loop.Params[1]
	more := b.op(loop, &ir.Op{Kind: ir.Lt, Args: []*ir.Value{i, entry.Params[0]}}, boolT)
	loop.Term = &ir.Branch{Cond: more, Then: body, Else: done}
	v := b.op(body, &ir.Op{Kind: ir.SlotView, Slot: slot}, view)
	x := b.op(body, &ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{v, i}}, usize)
	acc2 := b.op(body, &ir.Op{Kind: ir.Add, Args: []*ir.Value{acc, x}}, usize)
	one := c(body, "1")
	i2 := b.op(body, &ir.Op{Kind: ir.Add, Args: []*ir.Value{i, one}}, usize)
	body.Term = &ir.Jump{To: loop, Args: []*ir.Value{i2, acc2}}
	done.Term = &ir.Return{Value: acc}
	return &ir.Module{Path: "app::t", Target: "aarch64-apple-darwin", Funcs: []*ir.Func{b.f}}
}

const harness = `#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
extern uint32_t pert_add(uint32_t, uint32_t);
extern uint64_t pert_sum(uint64_t);
int main(int argc, char **argv) {
	uint64_t k = strtoull(argv[2], 0, 10);
	if (argv[1][0] == 'a') printf("%u\n", pert_add((uint32_t)k, 3u));
	else printf("%llu\n", (unsigned long long)pert_sum(k));
	return 0;
}
`

// run compiles the modules with the harness and runs it with args; it
// returns stdout and whether the process exited normally with status 0.
func run(t *testing.T, mods []*ir.Module, args ...string) (string, bool) {
	t.Helper()
	clang, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	dir := t.TempDir()
	objs := []string{}
	for i, m := range mods {
		text, err := Emit(m, "aarch64-apple-darwin", "13.0")
		if err != nil {
			t.Fatal(err)
		}
		ll := filepath.Join(dir, string(rune('a'+i))+".ll")
		os.WriteFile(ll, []byte(text), 0o644)
		obj := ll + ".o"
		if out, err := exec.Command(clang, "clang", "-target", "arm64-apple-macosx13.0", "-O2", "-c", ll, "-o", obj).CombinedOutput(); err != nil {
			t.Fatalf("clang: %v\n%s\n%s", err, out, text)
		}
		objs = append(objs, obj)
	}
	c := filepath.Join(dir, "h.c")
	os.WriteFile(c, []byte(harness), 0o644)
	exe := filepath.Join(dir, "h")
	if out, err := exec.Command(clang, append([]string{"clang", "-target", "arm64-apple-macosx13.0", c, "-o", exe}, objs...)...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	out, err := exec.Command(exe, args...).Output()
	return strings.TrimSpace(string(out)), err == nil
}

func TestGivenRun(t *testing.T) {
	mods := []*ir.Module{addModule(), sumModule()}
	cases := []struct {
		args []string
		out  string
		ok   bool
	}{
		{[]string{"a", "2"}, "5", true},
		{[]string{"a", "4294967295"}, "", false}, // u32 overflow traps
		{[]string{"s", "3"}, "6", true},
		{[]string{"s", "0"}, "0", true},
		{[]string{"s", "4"}, "", false}, // index_out_of_bounds traps
	}
	for _, c := range cases {
		out, ok := run(t, mods, c.args...)
		if ok != c.ok || (ok && out != c.out) {
			t.Errorf("%v: got %q ok=%v, want %q ok=%v", c.args, out, ok, c.out, c.ok)
		}
	}
}

func TestGivenDeterministic(t *testing.T) {
	a, err1 := Emit(sumModule(), "aarch64-apple-darwin", "13.0")
	b, err2 := Emit(sumModule(), "aarch64-apple-darwin", "13.0")
	if err1 != nil || err2 != nil || a != b {
		t.Errorf("not deterministic: %v %v", err1, err2)
	}
	if !strings.Contains(a, `target triple = "arm64-apple-macosx13.0.0"`) || !strings.Contains(a, "; trap index_out_of_bounds app/src/t.pert:1-2") {
		t.Errorf("header or trap comment missing:\n%s", a)
	}
	if _, err := Emit(sumModule(), "x86_64-unknown-linux-gnu", "5.15"); err == nil {
		t.Error("other targets are an error for now")
	}
}
