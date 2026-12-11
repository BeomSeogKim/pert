package lower

import (
	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/syntax"
	"pert/internal/types"
)

// TestEntry returns a function without parameters that supplies the grants
// a @test declares and calls it (A9, A27, X4). A capability carries no data
// in stage 0, so a grant is an empty value: lent for a `read` or `write`
// parameter, transferred by value otherwise, and `Some` for an optional
// grant, since the stage-0 runner holds every A1 kind.
func TestEntry(prog *check.Program, test *syntax.FnDecl, name string) *ir.Func {
	obj := prog.Info.Defs[test.Name].(*check.Func)
	fn := &ir.Func{Name: name, Span: test.Sp, Result: types.Typ[types.Unit]}
	b := builder{info: prog.Info, fn: fn}
	b.current = b.block()
	var args []*ir.Value
	for i, p := range test.Params {
		t := obj.Type.Params[i].Type
		grant := t
		if option, ok := t.(*types.Option); ok {
			grant = option.Elem
		}
		v := b.emit(ir.Op{Kind: ir.MakeStruct}, grant, p.Sp)
		switch {
		case p.Mode == syntax.Write:
			slot := b.slot(p.Name.Name, v, p.Sp)
			v = b.emit(ir.Op{Kind: ir.SlotAddr, Slot: slot}, &types.RawPtr{Elem: grant}, p.Sp)
		case grant != t:
			v = b.emit(ir.Op{Kind: ir.MakeVariant, Variant: 1, Args: []*ir.Value{v}}, t, p.Sp) // Some (T22)
		}
		args = append(args, v)
	}
	b.emit(ir.Op{Kind: ir.Call, Callee: declID(obj), Args: args}, nil, test.Sp)
	b.end(&ir.Return{})
	return fn
}
