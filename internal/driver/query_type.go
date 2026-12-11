package driver

import (
	"reflect"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/types"
)

// D18, D20, D21: choose the innermost typed node at the selected byte.
// Declarations and name uses also have types when the checker recorded one.
func (q *queryRun) typeAt(findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	m := q.module()
	point := diag.Span{Path: m.Src.Path, Start: q.sel.offset, End: q.sel.offset + 1}
	prog := q.c.program
	if len(prog.TargetFindings([]diag.Occurrence{{Span: point}}, q.target)) == 0 {
		return q.unavailable("stage_not_reached", findings)
	}

	var span source.Span
	var typ types.Type
	var id any = unavailable("not_observable")
	consider := func(at source.Span, t types.Type, identity any) {
		if at.File != m.Src || point.Start < at.Start || point.Start >= at.End {
			return
		}
		if span.File == nil || at.End-at.Start < span.End-span.Start ||
			at.End-at.Start == span.End-span.Start && at.Start > span.Start {
			span, typ, id = at, t, identity
		}
	}

	info := prog.Info
	for expr, t := range info.Types {
		consider(typedNodeSpan(expr), t, unavailable("not_observable"))
	}
	for node, t := range info.TypeOf {
		consider(typedNodeSpan(node), t, unavailable("not_observable"))
	}
	ident, obj := q.identAt()
	if ident != nil {
		t := queryObjectType(obj)
		if t != nil {
			var identity any = unavailable("not_observable")
			if name, ok := objectID(obj); ok {
				identity = name
			}
			// The precise expression/type annotation wins over its object's
			// declared type, which may have a different view origin.
			if span == ident.Sp {
				id = identity
			} else {
				consider(ident.Sp, t, identity)
			}
		}
	}
	at := point
	if span.File != nil {
		at = diag.FromSource(span)
	}
	uncertain := false
	for _, d := range findings {
		site, ok := d.Span.(diag.Span)
		if d.Sev == diag.Error && (d.Target == "" || d.Target == q.target) &&
			ok && site.Path == at.Path && site.Start < at.End && at.Start < site.End {
			uncertain = true
			break
		}
	}
	if span.File == nil && !uncertain {
		return "absent", []queryRow{}, true, findings
	}
	if typ == nil || typ == types.Typ[types.Invalid] {
		return "unavailable", []queryRow{q.row(id, at, map[string]any{
			"type": unavailable("not_observable"), "reason": "type_not_established",
		})}, false, findings
	}
	data := map[string]any{"type": typ.String()}
	if uncertain {
		data["uncertainty"] = "ill_typed_region"
	}
	return "answered", []queryRow{q.row(id, at, data)}, !uncertain, findings
}

// The Expr and Type syntax nodes both store their source span in Sp.
func typedNodeSpan(node any) source.Span {
	return reflect.ValueOf(node).Elem().FieldByName("Sp").Interface().(source.Span)
}

func queryObjectType(obj check.Object) types.Type {
	switch o := obj.(type) {
	case *check.Local:
		return o.Type
	case *check.Param:
		return o.Type
	case *check.Const:
		return o.Type
	case *check.TypeObj:
		if o.Named != nil {
			return o.Named
		}
	case *check.Func:
		if o.Type != nil {
			return o.Type
		}
	case *check.TargetConst:
		if o.Type != nil {
			return o.Type
		}
	}
	return nil
}
