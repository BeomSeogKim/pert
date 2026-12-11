package llvm

import (
	"os/exec"
	"strings"
	"testing"

	"pert/internal/ir"
	"pert/internal/types"
)

var (
	bytePtr  = &types.RawPtr{Elem: u8}
	byteView = &types.View{Seq: &types.Slice{Elem: u8}}
)

func intrinsicExport(name string, result types.Type, params ...types.Type) (*fb, *ir.Block) {
	b := &fb{f: &ir.Func{Name: "app::t::" + name, Exported: name, CABI: true, Result: result}}
	entry := b.block(params...)
	b.f.Params = entry.Params
	return b, entry
}

func intrinsicCall(b *fb, block *ir.Block, name string, result types.Type, args ...*ir.Value) *ir.Value {
	return b.op(block, &ir.Op{Kind: ir.Intrinsic, Callee: name, Args: args}, result)
}

func runIntrinsicHarness(t *testing.T, harness string, funcs ...*ir.Func) {
	t.Helper()
	exe := compileHarness(t, emitForTest(t, &ir.Module{Funcs: funcs}), harness)
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("harness: %v\n%s", err, out)
	}
}

func TestIntrinsicLoadBE(t *testing.T) {
	boundsError := &types.Named{Obj: &types.TypeName{Name: "BoundsError", Kind: types.EnumType,
		Variants: []*types.Variant{{Name: "InsufficientRange"}}}}
	load := func(name string, word types.Type) *ir.Func {
		b, entry := intrinsicExport(name, usize, bytePtr, usize, usize)
		p := entry.Params
		view := intrinsicCall(b, entry, "raw_read_bytes", byteView, p[0], p[1])
		value := b.op(entry, &ir.Op{Kind: ir.Intrinsic, Callee: "load_be",
			TypeArgs: []types.Type{word}, Args: []*ir.Value{view, p[2]}}, &types.Result{Ok: word, Err: boundsError})
		tag := b.op(entry, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{value}}, usize)
		ok, failed := b.block(), b.block()
		entry.Term = &ir.Switch{Value: tag, Values: []uint64{0, 1}, Cases: []*ir.Block{ok, failed}}
		got := b.op(ok, &ir.Op{Kind: ir.VariantPayload, Variant: 0, Args: []*ir.Value{value}}, word)
		extended := b.op(ok, &ir.Op{Kind: ir.Convert, Args: []*ir.Value{got}}, usize)
		ok.Term = &ir.Return{Value: extended}
		err := b.op(failed, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{value}}, boundsError)
		code := b.op(failed, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{err}}, usize)
		failed.Term = &ir.Return{Value: code}
		return b.f
	}
	runIntrinsicHarness(t, `#include <stddef.h>
#include <stdint.h>
extern size_t pert_load32(const uint8_t *, size_t, size_t);
extern size_t pert_load8(const uint8_t *, size_t, size_t);
int main(void) {
    _Alignas(4) const uint8_t p[] = {0, 0x89, 0xab, 0xcd, 0xef};
    if (pert_load32(p, sizeof p, 1) != 0x89abcdef) return 1;
    if (pert_load32(p, sizeof p, 2) != 0) return 2;
    if (pert_load32(p, 3, 0) != 0) return 3;
    if (pert_load32(p, sizeof p, SIZE_MAX) != 0) return 4;
    if (pert_load32(NULL, 0, 0) != 0) return 5;
    if (pert_load8(p, sizeof p, 4) != 0xef) return 6;
    if (pert_load8(p, sizeof p, 5) != 0) return 7;
    return 0;
}
`, load("pert_load32", u32), load("pert_load8", u8))
}

func TestIntrinsicConvert(t *testing.T) {
	convert := func(name string, from, to types.Type) *ir.Func {
		b, entry := intrinsicExport(name, to, from)
		value := b.op(entry, &ir.Op{Kind: ir.Intrinsic, Callee: "convert",
			TypeArgs: []types.Type{to}, Args: entry.Params}, to)
		entry.Term = &ir.Return{Value: value}
		return b.f
	}
	runIntrinsicHarness(t, `#include <stddef.h>
#include <stdint.h>
extern size_t pert_widen_unsigned(uint32_t);
extern int32_t pert_widen_signed(int8_t);
extern size_t pert_keep_width(uint64_t);
int main(void) {
    if (pert_widen_unsigned(UINT32_MAX) != UINT32_MAX) return 1;
    if (pert_widen_signed(-42) != -42) return 2;
    if (pert_keep_width(UINT64_MAX) != UINT64_MAX) return 3;
    return 0;
}
`, convert("pert_widen_unsigned", u32, usize),
		convert("pert_widen_signed", types.Typ[types.I8], types.Typ[types.I32]),
		convert("pert_keep_width", types.Typ[types.U64], usize))
}

func TestIntrinsicCheckedAdd(t *testing.T) {
	add := func(name string, elem types.Type) *ir.Func {
		b, entry := intrinsicExport(name, elem, elem, elem)
		option := intrinsicCall(b, entry, "checked_add", &types.Option{Elem: elem}, entry.Params...)
		tag := b.op(entry, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{option}}, usize)
		none, some := b.block(), b.block()
		entry.Term = &ir.Switch{Value: tag, Values: []uint64{0, 1}, Cases: []*ir.Block{none, some}}
		payload := b.op(some, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{option}}, elem)
		some.Term = &ir.Return{Value: payload}
		fallback := b.op(none, &ir.Op{Kind: ir.Const, Lit: "17"}, elem)
		none.Term = &ir.Return{Value: fallback}
		return b.f
	}
	runIntrinsicHarness(t, `#include <stdint.h>
extern uint32_t pert_add_unsigned(uint32_t, uint32_t);
extern int32_t pert_add_signed(int32_t, int32_t);
int main(void) {
    if (pert_add_unsigned(UINT32_MAX - 1, 1) != UINT32_MAX) return 1;
    if (pert_add_unsigned(UINT32_MAX, 1) != 17) return 2;
    if (pert_add_signed(-40, -2) != -42) return 3;
    if (pert_add_signed(INT32_MAX, 1) != 17) return 4;
    if (pert_add_signed(INT32_MIN, -1) != 17) return 5;
    return 0;
}
`, add("pert_add_unsigned", u32), add("pert_add_signed", types.Typ[types.I32]))
}

func TestIntrinsicCheckedSlice(t *testing.T) {
	b, entry := intrinsicExport("pert_slice", usize, bytePtr, usize, usize, usize, &types.RawPtr{Elem: bytePtr})
	p := entry.Params
	view := intrinsicCall(b, entry, "raw_read_bytes", byteView, p[0], p[1])
	option := intrinsicCall(b, entry, "checked_slice", &types.Option{Elem: byteView}, view, p[2], p[3])
	tag := b.op(entry, &ir.Op{Kind: ir.VariantTag, Args: []*ir.Value{option}}, usize)
	none, some := b.block(), b.block()
	entry.Term = &ir.Switch{Value: tag, Values: []uint64{0, 1}, Cases: []*ir.Block{none, some}}
	slice := b.op(some, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{option}}, byteView)
	data := intrinsicCall(b, some, "raw_data", bytePtr, slice)
	intrinsicCall(b, some, "raw_store", nil, p[4], data)
	size := intrinsicCall(b, some, "len", usize, slice)
	some.Term = &ir.Return{Value: size}
	fallback := b.op(none, &ir.Op{Kind: ir.Const, Lit: "18446744073709551615"}, usize)
	none.Term = &ir.Return{Value: fallback}

	u16 := types.Typ[types.U16]
	array := &types.Array{Elem: u16, Len: 2}
	arrayView := &types.View{Seq: array}
	sliceView := &types.View{Seq: &types.Slice{Elem: u16}}
	wide, body := intrinsicExport("pert_slice_words", u16)
	slot := &ir.Slot{ID: 1, Type: array}
	wide.f.Slots = []*ir.Slot{slot}
	first := wide.op(body, &ir.Op{Kind: ir.Const, Lit: "1000"}, u16)
	second := wide.op(body, &ir.Op{Kind: ir.Const, Lit: "2000"}, u16)
	words := wide.op(body, &ir.Op{Kind: ir.MakeArray, Args: []*ir.Value{first, second}}, array)
	wide.op(body, &ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{words}}, nil)
	all := wide.op(body, &ir.Op{Kind: ir.SlotView, Slot: slot}, arrayView)
	zero := wide.op(body, &ir.Op{Kind: ir.Const, Lit: "0"}, usize)
	one := wide.op(body, &ir.Op{Kind: ir.Const, Lit: "1"}, usize)
	two := wide.op(body, &ir.Op{Kind: ir.Const, Lit: "2"}, usize)
	tail := intrinsicCall(wide, body, "checked_slice", &types.Option{Elem: sliceView}, all, one, two)
	// The constant interval is within the two-element array.
	tailView := wide.op(body, &ir.Op{Kind: ir.VariantPayload, Variant: 1, Args: []*ir.Value{tail}}, sliceView)
	word := wide.op(body, &ir.Op{Kind: ir.ViewIndex, Args: []*ir.Value{tailView, zero}}, u16)
	body.Term = &ir.Return{Value: word}

	runIntrinsicHarness(t, `#include <stddef.h>
#include <stdint.h>
extern size_t pert_slice(const uint8_t *, size_t, size_t, size_t, const uint8_t **);
extern uint16_t pert_slice_words(void);
int main(void) {
    const uint8_t p[] = {1, 2, 3, 4};
    const uint8_t *out = NULL;
    if (pert_slice(p, 4, 1, 4, &out) != 3 || out != p + 1) return 1;
    if (pert_slice(p, 4, 4, 4, &out) != 0 || out != p + 4) return 2;
    if (pert_slice(NULL, 0, 0, 0, &out) != 0 || out != NULL) return 3;
    if (pert_slice(p, 4, 3, 2, &out) != SIZE_MAX || out != NULL) return 4;
    if (pert_slice(p, 4, 1, 5, &out) != SIZE_MAX || out != NULL) return 5;
    if (pert_slice(p, 4, SIZE_MAX, SIZE_MAX, &out) != SIZE_MAX) return 6;
    if (pert_slice_words() != 2000) return 7;
    return 0;
}
`, b.f, wide.f)
}

func TestIntrinsicRawMemoryAndLen(t *testing.T) {
	read, entry := intrinsicExport("pert_raw_read", usize, bytePtr, usize)
	view := intrinsicCall(read, entry, "raw_read_bytes", byteView, entry.Params...)
	size := intrinsicCall(read, entry, "len", usize, view)
	entry.Term = &ir.Return{Value: size}
	data, entry := intrinsicExport("pert_raw_data", bytePtr, bytePtr, usize)
	view = intrinsicCall(data, entry, "raw_read_bytes", byteView, entry.Params...)
	ptr := intrinsicCall(data, entry, "raw_data", bytePtr, view)
	entry.Term = &ir.Return{Value: ptr}
	store := func(name string, elem types.Type) *ir.Func {
		b, entry := intrinsicExport(name, nil, &types.RawPtr{Elem: elem}, elem)
		intrinsicCall(b, entry, "raw_store", nil, entry.Params...)
		entry.Term = &ir.Return{}
		return b.f
	}
	runIntrinsicHarness(t, `#include <stddef.h>
#include <stdint.h>
extern size_t pert_raw_read(const uint8_t *, size_t);
extern const uint8_t *pert_raw_data(const uint8_t *, size_t);
extern void pert_store_word(uint32_t *, uint32_t);
extern void pert_store_ptr(const uint8_t **, const uint8_t *);
extern void pert_store_float(float *, float);
extern void pert_store_double(double *, double);
int main(void) {
    const uint8_t p[] = {1, 2, 3};
    if (pert_raw_read(p, sizeof p) != sizeof p || pert_raw_read(NULL, 0) != 0) return 1;
    if (pert_raw_data(p, sizeof p) != p || pert_raw_data(NULL, 0) != NULL) return 2;
    uint32_t word = 0;
    pert_store_word(&word, UINT32_MAX);
    if (word != UINT32_MAX) return 3;
    const uint8_t *ptr = NULL;
    pert_store_ptr(&ptr, p + 1);
    if (ptr != p + 1) return 4;
    float f = 0;
    pert_store_float(&f, 1.25f);
    if (f != 1.25f) return 5;
    double d = 0;
    pert_store_double(&d, -2.5);
    if (d != -2.5) return 6;
    return 0;
}
`, read.f, data.f, store("pert_store_word", u32), store("pert_store_ptr", bytePtr),
		store("pert_store_float", types.Typ[types.F32]), store("pert_store_double", types.Typ[types.F64]))
}

func TestIntrinsicAssertions(t *testing.T) {
	boolFlag := func(b *fb, entry *ir.Block, flag *ir.Value) *ir.Value {
		zero := b.op(entry, &ir.Op{Kind: ir.Const, Lit: "0"}, u8)
		return b.op(entry, &ir.Op{Kind: ir.Ne, Args: []*ir.Value{flag, zero}}, boolT)
	}
	assertion, entry := intrinsicExport("pert_assert", nil, u8)
	intrinsicCall(assertion, entry, "assert", nil, boolFlag(assertion, entry, entry.Params[0]))
	entry.Term = &ir.Return{}
	booleans, entry := intrinsicExport("pert_assert_bool", nil, u8, u8)
	left := boolFlag(booleans, entry, entry.Params[0])
	right := boolFlag(booleans, entry, entry.Params[1])
	intrinsicCall(booleans, entry, "assert_eq", nil, left, right)
	entry.Term = &ir.Return{}
	integers, entry := intrinsicExport("pert_assert_int", nil, u32, u32)
	intrinsicCall(integers, entry, "assert_eq", nil, entry.Params...)
	entry.Term = &ir.Return{}

	flag := &types.Named{Obj: &types.TypeName{Name: "Flag", Kind: types.EnumType,
		Variants: []*types.Variant{{Name: "Red", Index: 0}, {Name: "Blue", Index: 1}}}}
	enum, entry := intrinsicExport("pert_assert_enum", nil, u8)
	same := boolFlag(enum, entry, entry.Params[0])
	red := enum.op(entry, &ir.Op{Kind: ir.MakeVariant, Variant: 0}, flag)
	blue := enum.op(entry, &ir.Op{Kind: ir.MakeVariant, Variant: 1}, flag)
	join := enum.block(flag)
	entry.Term = &ir.Branch{Cond: same, Then: join, ThenArgs: []*ir.Value{red},
		Else: join, ElseArgs: []*ir.Value{blue}}
	intrinsicCall(enum, join, "assert_eq", nil, red, join.Params[0])
	join.Term = &ir.Return{}

	text := emitForTest(t, &ir.Module{Funcs: []*ir.Func{assertion.f, booleans.f, integers.f, enum.f}})
	if count := strings.Count(text, "; trap assert_failed app/src/t.pert:1-2"); count != 4 {
		t.Fatalf("got %d assertion trap sites, want 4:\n%s", count, text)
	}
	exe := compileHarness(t, text, `#include <stdint.h>
extern void pert_assert(uint8_t);
extern void pert_assert_bool(uint8_t, uint8_t);
extern void pert_assert_int(uint32_t, uint32_t);
extern void pert_assert_enum(uint8_t);
int main(int argc, char **argv) {
    pert_assert(1);
    pert_assert_bool(0, 0);
    pert_assert_int(42, 42);
    pert_assert_enum(1);
    if (argc > 1) {
        switch (argv[1][0]) {
        case 'a': pert_assert(0); break;
        case 'b': pert_assert_bool(0, 1); break;
        case 'i': pert_assert_int(42, 0); break;
        case 'e': pert_assert_enum(0); break;
        }
    }
    return 0;
}
`)
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		t.Fatalf("passing assertions: %v\n%s", err, out)
	}
	for _, test := range []struct {
		mode     string
		operands []string
	}{
		{"assert", nil},
		{"bool", []string{"false", "true"}},
		{"int", []string{"42", "0"}},
		{"enum", []string{"Flag::Red", "Flag::Blue"}},
	} {
		expectTrap(t, exec.Command(exe, test.mode), "assert_failed", siteSpan, test.operands...)
	}
}

func TestIntrinsicAssertEqUnsupported(t *testing.T) {
	option := &types.Option{Elem: types.Typ[types.U8]}
	b, entry := intrinsicExport("pert_assert_option", nil, option, option)
	b.f.Exported, b.f.CABI = "", false
	intrinsicCall(b, entry, "assert_eq", nil, entry.Params...)
	entry.Term = &ir.Return{}
	_, err := Emit(&ir.Module{Funcs: []*ir.Func{b.f}}, "aarch64-apple-darwin", "13.0")
	if err == nil || !strings.Contains(err.Error(), "unsupported assert_eq operand type Option<u8>") {
		t.Fatalf("expected an assert_eq error naming Option<u8>, got %v", err)
	}
}
