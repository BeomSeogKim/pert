package check

import (
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

type loanContract struct {
	valid, static bool
	param         int
	// owned is the declared origin when it is a by-value parameter
	// without views: admissible (T12, Y9, O19), but its storage ends with
	// the invocation, so a returned view of it is LOAN.0007 (O20, O21;
	// T162, VOTE10 probe 2). -1 otherwise.
	owned int
}

type loanContracts struct {
	info *Info
	byFn map[*types.Func]loanContract
	seen map[syntax.Type]bool
	ds   []diag.Occurrence
}

// Y9, O19, O20: consult syntax as well as the typed result. An annotation
// on an enclosing aggregate is not represented by types.View.Origin.
func (c *loanContracts) signature(f *types.Func, names []*syntax.Ident, params []syntax.Type, result syntax.Type) {
	if f == nil {
		return
	}
	for _, t := range params {
		c.annotation(t)
	}
	contract := loanContract{param: -1, owned: -1}
	var origins []*syntax.Origin
	c.typeOrigins(result, true, &origins)
	if loanContainsView(f.Result) {
		switch len(origins) {
		case 0:
			c.report(loanTypeSpan(result), "a view-bearing result requires one declared origin")
		case 1:
			origin := origins[0]
			contract.static = origin.Static
			unknown := false
			if !origin.Static {
				for i, name := range names {
					if name == nil || name.Name != origin.Name.Name {
						continue
					}
					if f.Params[i].Mode != syntax.NoMode || loanContainsView(f.Params[i].Type) {
						contract.param = i
						break
					}
					if f.Params[i].Type != nil && f.Params[i].Type != invalid && !loanHasInvalid(f.Params[i].Type, make(map[*types.TypeName]bool)) {
						contract.owned = i
						break
					}
					// D6: a parameter type left invalid by a failed premise
					// may or may not hold a view.
					unknown = unknown || loanHasInvalid(f.Params[i].Type, make(map[*types.TypeName]bool))
				}
			}
			contract.valid = contract.static || contract.param >= 0
			if !contract.valid && !unknown && contract.owned < 0 {
				c.report(origin.Sp, "the declared origin must name caller storage or static")
			}
		default:
			c.report(origins[1].Sp, "a view-bearing result requires exactly one origin annotation")
		}
	}
	c.byFn[f] = contract
}

func (c *loanContracts) report(span source.Span, msg string) {
	c.ds = append(c.ds, diag.At("LOAN.0005", diag.Error, span, msg))
}

func (c *loanContracts) annotation(t syntax.Type) {
	c.typeOrigins(t, false, nil)
}

func (c *loanContracts) typeOrigins(t syntax.Type, result bool, origins *[]*syntax.Origin) {
	if t == nil || c.seen[t] || c.info.TypeOf[t] == nil || c.info.TypeOf[t] == invalid {
		return
	}
	c.seen[t] = true
	var from *syntax.Origin
	switch t := t.(type) {
	case *syntax.NamedType:
		for _, arg := range t.Args {
			c.typeOrigins(arg, result, origins)
		}
		from = t.From
	case *syntax.ArrayType:
		c.typeOrigins(t.Elem, result, origins)
		from = t.From
	case *syntax.UnitType:
		from = t.From
	case *syntax.FnType:
		var names []*syntax.Ident
		var params []syntax.Type
		for _, p := range t.Params {
			names = append(names, p.Name)
			params = append(params, p.Type)
		}
		f, _ := c.info.TypeOf[t].(*types.Func)
		c.signature(f, names, params, t.Result)
	}
	if from != nil {
		if result && loanContainsView(c.info.TypeOf[t]) {
			*origins = append(*origins, from)
		} else {
			c.report(from.Sp, "an origin annotation requires a view-bearing function result")
		}
	}
}

func loanTypeSpan(t syntax.Type) source.Span {
	switch t := t.(type) {
	case *syntax.NamedType:
		return t.Sp
	case *syntax.ArrayType:
		return t.Sp
	case *syntax.UnitType:
		return t.Sp
	case *syntax.FnType:
		return t.Sp
	}
	return source.Span{}
}

func loanContainsView(t types.Type) bool {
	return loanHasView(t, make(map[*types.TypeName]bool))
}

func loanHasView(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.View:
		return true
	case *types.Array:
		return loanHasView(t.Elem, active)
	case *types.Option:
		return loanHasView(t.Elem, active)
	case *types.Result:
		return loanHasView(t.Ok, active) || loanHasView(t.Err, active)
	case *types.Named:
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if loanHasView(f.Type, active) {
				return true
			}
		}
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				if loanHasView(p, active) {
					return true
				}
			}
		}
	}
	return false
}

func loanHasInvalid(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Array:
		return loanHasInvalid(t.Elem, active)
	case *types.Option:
		return loanHasInvalid(t.Elem, active)
	case *types.Result:
		return loanHasInvalid(t.Ok, active) || loanHasInvalid(t.Err, active)
	case *types.Named:
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if loanHasInvalid(f.Type, active) {
				return true
			}
		}
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				if loanHasInvalid(p, active) {
					return true
				}
			}
		}
	}
	return t == invalid
}

func (c *loanContracts) decl(d syntax.Decl) {
	switch d := d.(type) {
	case *syntax.FnDecl:
		c.declSignature(d.Name, d.Params, d.Result)
	case *syntax.ExternDecl:
		c.declSignature(d.Name, d.Params, d.Result)
	case *syntax.ConstDecl:
		c.annotation(d.Type)
	case *syntax.StructDecl:
		for _, f := range d.Fields {
			c.annotation(f.Type)
		}
	case *syntax.EnumDecl:
		for _, v := range d.Variants {
			for _, t := range v.Payload {
				c.annotation(t)
			}
		}
	}
}

func (c *loanContracts) declSignature(name *syntax.Ident, params []*syntax.Param, result syntax.Type) {
	f, ok := c.info.Defs[name].(*Func)
	if !ok {
		return
	}
	var names []*syntax.Ident
	var ts []syntax.Type
	for _, p := range params {
		names = append(names, p.Name)
		ts = append(ts, p.Type)
	}
	c.signature(f.Type, names, ts, result)
}
