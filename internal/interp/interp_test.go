package interp

import (
	"strings"
	"testing"

	"pert/internal/ir"
)

// I20: a reachable unsupported opcode makes the run unavailable. Executing
// another edge still returns its specified typed value.
func TestUnavailableOnlyOnExecutedPath(t *testing.T) {
	cond := &ir.Value{ID: 0, Type: boolType}
	x := &ir.Value{ID: 1, Type: u8}
	y := &ir.Value{ID: 2, Type: u8}
	unsupported := &ir.Block{ID: 1, Ops: []*ir.Op{{Kind: ir.BitAnd, Args: []*ir.Value{x, x}, Result: y}},
		Term: &ir.Return{Value: y}}
	returned := &ir.Block{ID: 2, Term: &ir.Return{Value: x}}
	entry := &ir.Block{Params: []*ir.Value{cond, x}, Term: &ir.Branch{Cond: cond, Then: unsupported, Else: returned}}
	fn := &ir.Func{Name: "choose", Params: entry.Params, Result: u8, Blocks: []*ir.Block{entry, unsupported, returned}}
	module := &ir.Module{Target: "aarch64-apple-darwin", Funcs: []*ir.Func{fn}}

	args := []Value{{Type: boolType}, {Type: u8, Bits: 42}}
	got := Run(module, fn.Name, args, nil)
	if got.Trap != nil || got.Unavailable != "" || got.Value.Type != u8 || got.Value.Bits != 42 {
		t.Fatalf("reachable return: %+v", got)
	}
	args[0].Bits = 1
	got = Run(module, fn.Name, args, nil)
	if got.Trap != nil || got.Value.Type != nil || !strings.Contains(got.Unavailable, "unsupported IR operation") {
		t.Fatalf("reachable unsupported opcode: %+v", got)
	}
}

// E16-E17: small unsigned operands cannot borrow bits from a wider type.
func TestUnsignedArithmeticWidth(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want uint64
		trap string
	}{
		{"trap", 0, "integer_overflow"},
		{"wrapping", 255, ""},
		{"saturating", 0, ""},
	} {
		args := []Value{{Type: u8}, {Type: u8, Bits: 1}}
		bits, trap, err := arithmetic(ir.Sub, args, tc.mode)
		if err != nil || trap != tc.trap || bits != tc.want {
			t.Errorf("%s: (%d, %q, %v), want (%d, %q, nil)", tc.mode, bits, trap, err, tc.want, tc.trap)
		}
	}
}

// I24-I25: a reached thread reservation is unavailable, while an
// observation produced before that operation remains in the result.
func TestScopedThreadUnavailableKeepsObservations(t *testing.T) {
	entry := &ir.Func{Name: "entry", Result: unit, Blocks: []*ir.Block{{
		Ops: []*ir.Op{
			{Kind: ir.Call, Callee: "observe"},
			{Kind: ir.ThreadReserve, Callee: "worker"},
			{Kind: ir.Call, Callee: "observe"},
		},
		Term: &ir.Return{},
	}}}
	observe := &ir.Func{Name: "observe", Extern: true, Result: unit}
	module := &ir.Module{Target: "aarch64-apple-darwin", Funcs: []*ir.Func{entry, observe}}
	got := Run(module, entry.Name, nil, map[string]Double{
		observe.Name: func([]Value) (Value, []Observation) {
			return Value{Type: unit}, []Observation{{Kind: "trace", Detail: "before reservation"}}
		},
	})
	if !strings.Contains(got.Unavailable, "scoped thread") || got.Trap != nil || len(got.Observations) != 1 ||
		got.Observations[0].Detail != "before reservation" {
		t.Fatalf("unavailable result and observation: %+v", got)
	}
}
