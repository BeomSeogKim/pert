package check

import (
	"slices"

	"pert/internal/syntax"
)

// S24: declaration traversal starts with the complete module scope.
func (r *resolver) decl(decl syntax.Decl, scope *Scope) {
	switch d := decl.(type) {
	case *syntax.FnDecl:
		params := r.signature(d.Params, d.Result, scope, true)
		r.block(d.Body, params)
	case *syntax.ExternDecl:
		r.signature(d.Params, d.Result, scope, false)
	case *syntax.StructDecl:
		for _, field := range d.Fields {
			r.typ(field.Type, scope)
		}
	case *syntax.EnumDecl:
		for _, variant := range d.Variants {
			for _, payload := range variant.Payload {
				r.typ(payload, scope)
			}
			r.expr(variant.Discr, scope)
		}
	case *syntax.ConstDecl:
		r.typ(d.Type, scope)
		r.expr(d.Value, scope)
	}
}

func (r *resolver) signature(params []*syntax.Param, result syntax.Type, outer *Scope, hasBody bool) *Scope {
	scope := NewScope(outer)
	for _, param := range params {
		r.bind(scope, param.Name, &Param{Ident: param.Name, Mode: param.Mode}, hasBody)
	}
	for _, param := range params {
		r.typ(param.Type, scope)
	}
	r.typ(result, scope)
	return scope
}

func (r *resolver) typ(t syntax.Type, scope *Scope) {
	var origin *syntax.Origin
	switch t := t.(type) {
	case *syntax.NamedType:
		r.path(scope, t.Path)
		for _, arg := range t.Args {
			r.typ(arg, scope)
		}
		origin = t.From
	case *syntax.UnitType:
		origin = t.From
	case *syntax.ArrayType:
		if r.function != nil {
			fn := r.function.Sp
			r.info.requiredArrays[fn] = append(r.info.requiredArrays[fn], t)
		}
		r.typ(t.Elem, scope)
		arrayLength := r.arrayLength
		r.arrayLength = true
		r.expr(t.Len, scope)
		r.arrayLength = arrayLength
		origin = t.From
	case *syntax.FnType:
		params := NewScope(scope)
		for _, param := range t.Params {
			r.bind(params, param.Name, &Param{Ident: param.Name, Mode: param.Mode}, false)
		}
		for _, param := range t.Params {
			r.typ(param.Type, params)
		}
		r.typ(t.Result, params)
	}
	// Y9: a non-static origin refers to a binding.
	if origin != nil && origin.Name != nil {
		r.ident(scope, origin.Name)
	}
}

// S25: statements enter the scope of their block in source order.
func (r *resolver) block(block *syntax.Block, parent *Scope) {
	if block == nil {
		return
	}
	scope := NewScope(parent)
	for _, stmt := range block.Stmts {
		r.stmt(stmt, scope)
	}
}

func (r *resolver) stmt(stmt syntax.Stmt, scope *Scope) {
	switch s := stmt.(type) {
	case *syntax.Block:
		r.block(s, scope)
	case *syntax.LetStmt:
		r.typ(s.Type, scope)
		r.expr(s.Value, scope)
		r.local(scope, s.Name, s.Var)
	case *syntax.ReturnStmt:
		r.expr(s.Value, scope)
	case *syntax.IfStmt:
		r.expr(s.Cond, scope)
		r.boolValueArm(s.Cond, true, func() { r.block(s.Then, scope) })
		r.boolValueArm(s.Cond, false, func() { r.stmt(s.Else, scope) })
	case *syntax.WhileStmt:
		r.expr(s.Cond, scope)
		r.boolValueArm(s.Cond, true, func() { r.block(s.Body, scope) })
	case *syntax.ForStmt:
		r.expr(s.Iter, scope)
		r.expr(s.End, scope)
		body := NewScope(scope)
		r.local(body, s.Binding, false)
		r.block(s.Body, body)
	case *syntax.MatchStmt:
		r.expr(s.Subject, scope)
		pats := func(i int) []syntax.Pattern { return s.Arms[i].Pats }
		for i, arm := range s.Arms {
			armScope := r.armScope(arm.Pats, scope)
			r.valueArm(func(info *Info) bool { return ArmUnselected(info, s.Subject, i, pats) },
				func() { r.block(arm.Body, armScope) })
		}
	case *syntax.SplitStmt:
		r.expr(s.Place, scope)
		r.expr(s.Index, scope)
		body := NewScope(scope)
		for _, id := range []*syntax.Ident{s.A, s.B} {
			r.bind(body, id, &Local{Ident: id, Split: true}, true)
		}
		r.block(s.Body, body)
		r.block(s.Else, scope)
	case *syntax.SpawnStmt:
		r.expr(s.Scope, scope)
		r.path(scope, s.Fn)
		r.args(s.Args, scope)
		body := NewScope(scope)
		r.local(body, s.Handle, false)
		r.block(s.Body, body)
		failure := NewScope(scope)
		r.local(failure, s.ErrBind, false)
		r.block(s.Else, failure)
	case *syntax.DiscardStmt:
		r.expr(s.Value, scope)
	case *syntax.ExprStmt:
		r.expr(s.X, scope)
	case *syntax.AssignStmt:
		r.expr(s.Target, scope)
		r.expr(s.Value, scope)
	}
}

func (r *resolver) armScope(patterns []syntax.Pattern, outer *Scope) *Scope {
	scope := NewScope(outer)
	for _, pattern := range patterns {
		if p, ok := pattern.(*syntax.VariantPat); ok {
			r.path(outer, p.Head)
			seen := make(map[string]bool)
			for _, binding := range p.Bindings {
				// Y14: each alternative declares the same arm-local name.
				// Keep duplicate declarations within one alternative invalid.
				if obj := scope.Names[binding.Name]; obj != nil && !seen[binding.Name] {
					r.info.Defs[binding] = obj
				} else {
					// F12: an unused payload binding is TYPE.0025 from
					// Bodies, so Resolve does not also report NAME.0009.
					r.bind(scope, binding, &Local{Ident: binding}, false)
				}
				seen[binding.Name] = true
			}
		}
	}
	return scope
}

func (r *resolver) args(args []*syntax.Arg, scope *Scope) {
	for _, arg := range args {
		r.expr(arg.X, scope)
	}
}

// S26: selections and constructor field names need types, but their operands
// are resolved here.
func (r *resolver) expr(expr syntax.Expr, scope *Scope) {
	switch e := expr.(type) {
	case *syntax.PathExpr:
		r.path(scope, e.Path)
		r.namedPremise(e.Path)
	case *syntax.BinaryExpr:
		r.expr(e.X, scope)
		switch e.Op {
		case "&&", "||":
			r.boolValueArm(e.X, e.Op == "&&", func() { r.expr(e.Y, scope) })
		default:
			r.expr(e.Y, scope)
		}
	case *syntax.UnaryExpr:
		r.expr(e.X, scope)
	case *syntax.CallExpr:
		r.expr(e.Fun, scope)
		r.args(e.Args, scope)
		for _, field := range e.Fields {
			r.expr(field.Value, scope)
		}
	case *syntax.IndexExpr:
		r.expr(e.X, scope)
		r.expr(e.Index, scope)
	case *syntax.SelectExpr:
		r.expr(e.X, scope)
	case *syntax.TryExpr:
		r.expr(e.X, scope)
	case *syntax.ParenExpr:
		r.expr(e.X, scope)
	case *syntax.ArrayExpr:
		for _, elem := range e.Elems {
			r.expr(elem, scope)
		}
		if e.Repeat != nil {
			if r.function != nil {
				fn := r.function.Sp
				r.info.requiredRepeats[fn] = append(r.info.requiredRepeats[fn], e.Repeat)
			}
			arrayLength := r.arrayLength
			r.arrayLength = true
			r.expr(e.Repeat, scope)
			r.arrayLength = arrayLength
		}
	case *syntax.TypedCallExpr:
		r.ident(scope, e.Head)
		for _, arg := range e.TArgs {
			r.typ(arg, scope)
		}
		r.args(e.Args, scope)
	case *syntax.LayoutExpr:
		r.typ(e.Type, scope)
	case *syntax.MoveExpr:
		r.expr(e.Place, scope)
	case *syntax.IfExpr:
		r.expr(e.Cond, scope)
		r.boolValueArm(e.Cond, true, func() { r.expr(e.Then, scope) })
		r.boolValueArm(e.Cond, false, func() { r.expr(e.Else, scope) })
	case *syntax.MatchExpr:
		r.expr(e.Subject, scope)
		pats := func(i int) []syntax.Pattern { return e.Arms[i].Pats }
		for i, arm := range e.Arms {
			armScope := r.armScope(arm.Pats, scope)
			r.valueArm(func(info *Info) bool { return ArmUnselected(info, e.Subject, i, pats) },
				func() { r.expr(arm.Value, armScope) })
		}
	case *syntax.ArmReturn:
		r.expr(e.Value, scope)
	}
}

// D27, C38: a named function use needs its signature independently of
// its body. A constant value has the additional I2/G30 boundary.
func (r *resolver) namedPremise(path *syntax.Path) {
	if r.function == nil {
		return
	}
	use := namedPremiseUse{span: path.Sp, object: r.info.Uses[path.Segs[len(path.Segs)-1]]}
	switch use.object.(type) {
	case *Func:
	case *Const:
		use.arrayLength = r.arrayLength
		use.valueGuards = slices.Clone(r.valueGuards)
	default:
		return
	}
	fn := r.function.Sp
	r.info.namedPremiseUses[fn] = append(r.info.namedPremiseUses[fn], use)
}

// I2, G30: keep selection predicates until Bodies has checked the condition.
func (r *resolver) valueArm(unselected func(*Info) bool, visit func()) {
	if r.function == nil {
		visit()
		return
	}
	r.valueGuards = append(r.valueGuards, unselected)
	visit()
	r.valueGuards = r.valueGuards[:len(r.valueGuards)-1]
}

func (r *resolver) boolValueArm(cond syntax.Expr, selected bool, visit func()) {
	r.valueArm(func(info *Info) bool {
		value, known := knownBool(info, cond)
		return known && value != selected
	}, visit)
}
