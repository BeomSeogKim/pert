package driver

import (
	"strings"

	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// C15, D18, D21, D23: both artifact queries select a function by its
// declaration ID. Types, modules and constants have no function artifact.
func (q *queryRun) functionArtifact(findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	last := strings.LastIndex(q.sel.id, "::")
	modulePath, name := q.sel.id[:last], q.sel.id[last+2:]
	prog := q.program()
	module := moduleByPath(prog, modulePath)
	if module == nil {
		return "absent", []queryRow{}, true, findings
	}
	var decl *syntax.FnDecl
	var span source.Span
	for _, d := range module.File.Decls {
		var ident *syntax.Ident
		var at source.Span
		switch fn := d.(type) {
		case *syntax.FnDecl:
			ident, at = fn.Name, fn.Sp
		case *syntax.ExternDecl:
			ident, at = fn.Name, fn.Sp
		}
		if ident == nil || ident.Name != name {
			continue
		}
		if span.File != nil {
			return "invalid_invocation", []queryRow{}, false, append(findings,
				inputError("TOOL.0003", "invalid_invocation", "More than one function has the selected declaration ID.")...)
		}
		span = at
		decl, _ = d.(*syntax.FnDecl)
	}
	if span.File == nil {
		return "absent", []queryRow{}, true, findings
	}
	at := diag.FromSource(span)
	unavailableArtifact := func(reason string) (string, []queryRow, bool, []diag.Occurrence) {
		return "unavailable", []queryRow{q.row(q.sel.id, at, map[string]any{"reason": reason})}, false, findings
	}
	if decl == nil {
		return unavailableArtifact("external_definition")
	}
	for _, attr := range decl.Attrs {
		if attr.Name.Name == "test" {
			return unavailableArtifact("test_only_definition")
		}
	}
	// The same prerequisite as a build: the lowering API consumes a
	// successfully checked program for the selected target.
	if q.c.failed[q.target] {
		return unavailableArtifact("check_failed")
	}
	if q.kind == "asm" {
		return q.assembly(module, at, findings)
	}

	// Lower the selected function itself. Lowering a whole module here
	// would make its IR depend on backend support for unrelated bodies.
	selected := *module
	tree := *module.File
	tree.Decls = []syntax.Decl{decl}
	selected.File = &tree
	unit, err := lower.Module(prog, &selected, q.target)
	if err != nil || len(unit.Funcs) != 1 {
		return unavailableArtifact("lowering_unavailable")
	}
	row := q.row(q.sel.id, at, map[string]any{
		"stage": "pre_optimization", "ir": queryIR(unit.Funcs[0]),
		"instruction_ranges": unavailable("stage_not_reached"), "inline_origins": []any{},
	})
	return "answered", []queryRow{row}, true, findings
}

// I7, I20: render the typed IR directly, using SSA and block IDs for
// references and logical source spans for provenance.
func queryIR(fn *ir.Func) map[string]any {
	slots := make([]map[string]any, 0, len(fn.Slots))
	for _, s := range fn.Slots {
		slot := map[string]any{"id": s.ID, "name": s.Name, "type": s.Type.String()}
		if s.Ref != nil {
			slot["ref"] = s.Ref.ID
		}
		slots = append(slots, slot)
	}
	blocks := make([]map[string]any, 0, len(fn.Blocks))
	for _, b := range fn.Blocks {
		ops := make([]map[string]any, 0, len(b.Ops))
		for _, op := range b.Ops {
			ops = append(ops, queryIROp(op))
		}
		blocks = append(blocks, map[string]any{
			"id": b.ID, "params": irValues(b.Params), "ops": ops, "terminator": queryIRTerm(b.Term),
		})
	}
	return map[string]any{
		"params": irValues(fn.Params), "result": fn.Result.String(), "slots": slots, "blocks": blocks,
	}
}

func irValues(values []*ir.Value) []map[string]any {
	out := make([]map[string]any, 0, len(values))
	for _, v := range values {
		out = append(out, irValue(v))
	}
	return out
}

func irValue(v *ir.Value) map[string]any {
	return map[string]any{"id": v.ID, "type": v.Type.String()}
}

var irOpNames = [...]string{
	ir.Const: "const", ir.Add: "add", ir.Sub: "sub", ir.Mul: "mul", ir.Div: "div",
	ir.Rem: "rem", ir.Neg: "neg", ir.BitAnd: "bit_and", ir.BitOr: "bit_or", ir.BitXor: "bit_xor",
	ir.Shl: "shl", ir.Shr: "shr", ir.Not: "not", ir.Eq: "eq", ir.Ne: "ne", ir.Lt: "lt",
	ir.Le: "le", ir.Gt: "gt", ir.Ge: "ge", ir.Convert: "convert", ir.Call: "call",
	ir.Intrinsic: "intrinsic", ir.MakeVariant: "make_variant", ir.VariantTag: "variant_tag",
	ir.VariantPayload: "variant_payload", ir.MakeArray: "make_array", ir.Load: "load",
	ir.Store: "store", ir.SlotView: "slot_view", ir.ViewLen: "view_len", ir.ViewIndex: "view_index",
	ir.MakeStruct: "make_struct", ir.Field: "field", ir.StoreField: "store_field",
	ir.CallIndirect: "call_indirect", ir.SlotAddr: "slot_addr", ir.FieldAddr: "field_addr",
	ir.ElemAddr: "elem_addr", ir.FuncAddr: "func_addr", ir.SplitLen: "split_len", ir.SplitPart: "split_part",
	ir.ThreadReserve: "thread_reserve", ir.ThreadReady: "thread_ready", ir.ThreadStart: "thread_start",
	ir.ThreadJoin: "thread_join", ir.LoadAddr: "load_addr", ir.StoreAddr: "store_addr", ir.Release: "release",
}

func queryIROp(op *ir.Op) map[string]any {
	data := map[string]any{"op": irOpNames[op.Kind], "args": irValues(op.Args)}
	if op.Result != nil {
		data["result"] = irValue(op.Result)
	}
	if op.Site.File != nil {
		data["span"] = diag.FromSource(op.Site)
	}
	if op.Kind == ir.Const {
		data["literal"] = op.Lit
	}
	if op.Callee != "" {
		data["callee"] = op.Callee
	}
	if len(op.TypeArgs) != 0 {
		args := make([]string, 0, len(op.TypeArgs))
		for _, t := range op.TypeArgs {
			args = append(args, t.String())
		}
		data["type_args"] = args
	}
	if op.Slot != nil {
		data["slot"] = op.Slot.ID
	}
	if len(op.Fields) != 0 {
		data["fields"] = op.Fields
	}
	if op.Kind == ir.MakeVariant || op.Kind == ir.VariantPayload {
		data["variant"] = op.Variant
	}
	return data
}

func queryIRTerm(term ir.Term) map[string]any {
	switch t := term.(type) {
	case *ir.Jump:
		return map[string]any{"op": "jump", "to": t.To.ID, "args": irValues(t.Args)}
	case *ir.Branch:
		return map[string]any{
			"op": "branch", "condition": t.Cond.ID, "then": t.Then.ID, "else": t.Else.ID,
			"then_args": irValues(t.ThenArgs), "else_args": irValues(t.ElseArgs),
		}
	case *ir.Switch:
		cases := make([]map[string]any, 0, len(t.Cases))
		for i, target := range t.Cases {
			cases = append(cases, map[string]any{"value": t.Values[i], "to": target.ID})
		}
		data := map[string]any{"op": "switch", "value": t.Value.ID, "cases": cases}
		if t.Default != nil {
			data["default"] = t.Default.ID
		}
		return data
	case *ir.Return:
		data := map[string]any{"op": "return"}
		if t.Value != nil {
			data["value"] = t.Value.ID
		}
		return data
	case *ir.Trap:
		data := map[string]any{"op": "trap", "kind": t.Kind}
		if t.Site.File != nil {
			data["span"] = diag.FromSource(t.Site)
		}
		return data
	default:
		return map[string]any{"op": unavailable("not_observable")}
	}
}
