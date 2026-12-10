package check

import (
	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Authority reports the chapter 06 errors of the root package after Collect,
// Resolve and DeclTypes.
func Authority(prog *Program) []diag.Occurrence {
	if len(prog.Packages) == 0 {
		return nil
	}
	c := authorityChecker{info: prog.Info}
	for _, mod := range prog.Packages[0].Modules {
		for _, decl := range mod.File.Decls {
			c.decl(decl)
		}
	}
	return c.diagnostics
}

type authorityChecker struct {
	info        *Info
	diagnostics []diag.Occurrence
}

func (c *authorityChecker) report(code string, span source.Span, message string) {
	c.diagnostics = append(c.diagnostics, diag.At(code, diag.Error, span, message))
}

// A11, A16: only a trusted body can use raw primitives, and raw pointer
// types are confined to @trusted, @unsafe_call and extern declarations.
func (c *authorityChecker) decl(decl syntax.Decl) {
	switch d := decl.(type) {
	case *syntax.FnDecl:
		trusted := hasAttr(d.Attrs, "trusted")
		exported := hasAttr(d.Attrs, "export")
		c.signature(d.Params, d.Result, trusted || hasAttr(d.Attrs, "unsafe_call"), exported)
		if !trusted {
			c.block(d.Body)
		}
	case *syntax.ExternDecl:
		// A13, A14: Attributes validates the contents and multiplicity.
		if !hasAttr(d.Attrs, "unsafe_call") {
			c.report("AUTH.0009", d.Name.Sp, "foreign declaration requires @unsafe_call")
		}
		if !hasAttr(d.Attrs, "authority") {
			c.report("AUTH.0010", d.Name.Sp, "foreign declaration requires @authority")
		}
		c.signature(d.Params, d.Result, true, true)
	case *syntax.StructDecl:
		for _, f := range d.Fields {
			c.typ(f.Type, false)
		}
	case *syntax.EnumDecl:
		for _, v := range d.Variants {
			for _, t := range v.Payload {
				c.typ(t, false)
			}
			c.expr(v.Discr)
		}
	case *syntax.ConstDecl:
		c.typ(d.Type, false)
		c.expr(d.Value)
	}
}

// A19, A20: C parameters are passed by value and unit is a result only.
func (c *authorityChecker) signature(params []*syntax.Param, result syntax.Type, allowRaw, checkABI bool) {
	for _, p := range params {
		if checkABI {
			switch {
			case p.Mode != syntax.NoMode:
				c.report("ABI.0001", p.Sp, "C parameter cannot use a Pert borrow mode")
			case !isCABIType(c.info.TypeOf[p.Type], false):
				c.report("ABI.0001", p.Sp, "parameter type has no C ABI representation")
			}
		}
		c.typ(p.Type, allowRaw)
	}
	if checkABI && result != nil && !isCABIType(c.info.TypeOf[result], true) {
		c.report("ABI.0001", authorityTypeSpan(result), "result type has no C ABI representation")
	}
	c.typ(result, allowRaw)
}

func isCABIType(t types.Type, result bool) bool {
	switch t := t.(type) {
	case nil:
		return true // type unavailable after declaration checking
	case *types.Basic:
		// Invalid types already have a diagnostic from an earlier stage.
		return t.Kind == types.Invalid || types.IsInteger(t) ||
			t.Kind == types.F32 || t.Kind == types.F64 || (result && t.Kind == types.Unit)
	case *types.RawPtr:
		return true
	case *types.Named:
		if d, ok := t.Obj.Decl.(*syntax.StructDecl); ok {
			a := findAttr(d.Attrs, "repr")
			return a != nil && reprForm(a) == 'C'
		}
	}
	return false
}

func authorityTypeSpan(t syntax.Type) source.Span {
	switch t := t.(type) {
	case *syntax.NamedType:
		return t.Sp
	case *syntax.UnitType:
		return t.Sp
	case *syntax.ArrayType:
		return t.Sp
	case *syntax.FnType:
		return t.Sp
	}
	return source.Span{}
}

func (c *authorityChecker) use(path *syntax.Path) Object {
	return c.info.Uses[path.Segs[len(path.Segs)-1]]
}

func (c *authorityChecker) typ(t syntax.Type, allowRaw bool) {
	switch t := t.(type) {
	case *syntax.NamedType:
		if b, ok := c.use(t.Path).(*Builtin); !allowRaw && ok && b.Kind == BuiltinType && b.Name() == "RawPtr" {
			c.report("AUTH.0007", t.Sp, "raw pointer type requires a trusted body or a trusted or C signature")
		}
		for _, arg := range t.Args {
			c.typ(arg, allowRaw)
		}
	case *syntax.ArrayType:
		c.typ(t.Elem, allowRaw)
		c.expr(t.Len)
	case *syntax.FnType:
		for _, p := range t.Params {
			c.typ(p.Type, allowRaw)
		}
		c.typ(t.Result, allowRaw)
	}
}

// A11–A13, B9: check the resolved callee of a call outside a trusted body.
func (c *authorityChecker) call(obj Object, span source.Span) {
	switch o := obj.(type) {
	case *Builtin:
		if o.Kind == BuiltinFunc && trustedIntrinsics[o.Name()] {
			c.report("AUTH.0007", span, "raw primitive "+o.Name()+" requires a trusted body")
		}
	case *Func:
		if o.Fn == nil || hasAttr(o.Fn.Attrs, "unsafe_call") {
			c.report("AUTH.0008", span, "call to "+o.Name()+" requires a trusted body")
		}
	}
}
