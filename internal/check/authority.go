package check

import (
	"fmt"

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
		if hasAttr(d.Attrs, "test") {
			c.testSignature(d)
		}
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
		c.reprC(d)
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
	case *types.Func:
		return t.C
	case *types.Named:
		// T16: an empty struct has no C layout; a struct with a field
		// without one already has TYPE.0011.
		return isReprC(t) && len(t.Obj.Fields) > 0
	}
	return false
}

// isReprC reports whether t is a @repr(C) struct (T16).
func isReprC(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok {
		return false
	}
	d, ok := n.Obj.Decl.(*syntax.StructDecl)
	if !ok {
		return false
	}
	a := findAttr(d.Attrs, "repr")
	return a != nil && reprForm(a) == 'C'
}

// T16, A19: each field of a @repr(C) struct is an A19 integer, float, data
// pointer or C callback pointer, a nested nonempty @repr(C) struct, or a
// positive-length array of these, through finite by-value layouts.
func (c *authorityChecker) reprC(d *syntax.StructDecl) {
	obj, ok := c.info.Defs[d.Name].(*TypeObj)
	if !ok || obj.Named == nil || !isReprC(obj.Named) {
		return
	}
	fields := obj.Named.Obj.Fields
	for i, f := range d.Fields {
		if i < len(fields) && !cField(fields[i].Type, map[*types.TypeName]bool{obj.Named.Obj: true}) &&
			!nestedReprC(fields[i].Type, map[*types.TypeName]bool{obj.Named.Obj: true}) {
			c.report("TYPE.0011", f.Sp, fmt.Sprintf("field %s of type %s has no C-compatible layout", f.Name.Name, fields[i].Type))
		}
	}
}

// nestedReprC reports a field type that is, through arrays, a nonempty
// @repr(C) struct whose own declaration, or one nested in it, reports a
// field without a C layout: that is the one premise (D6, Q2; T161). A
// cycle of by-value layouts is no such premise.
func nestedReprC(t types.Type, visited map[*types.TypeName]bool) bool {
	n, ok := reprCElem(t)
	if !ok || visited[n.Obj] {
		return false
	}
	visited[n.Obj] = true
	for _, f := range n.Obj.Fields {
		if _, nested := reprCElem(f.Type); nested {
			if nestedReprC(f.Type, visited) {
				return true
			}
		} else if !cField(f.Type, map[*types.TypeName]bool{}) {
			return true
		}
	}
	return false
}

// reprCElem returns the nonempty @repr(C) struct a type is, through
// arrays of positive length.
func reprCElem(t types.Type) (*types.Named, bool) {
	for {
		a, ok := t.(*types.Array)
		if !ok {
			break
		}
		if a.Len == 0 {
			return nil, false
		}
		t = a.Elem
	}
	n, ok := t.(*types.Named)
	return n, ok && isReprC(n) && len(n.Obj.Fields) > 0
}

func cField(t types.Type, enclosing map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Basic:
		return t.Kind == types.Invalid || types.IsInteger(t) || t.Kind == types.F32 || t.Kind == types.F64
	case *types.RawPtr:
		return true
	case *types.Func:
		return t.C
	case *types.Array:
		return t.Len > 0 && cField(t.Elem, enclosing)
	case *types.Named:
		if !isReprC(t) || len(t.Obj.Fields) == 0 || enclosing[t.Obj] {
			return false
		}
		enclosing[t.Obj] = true
		defer delete(enclosing, t.Obj)
		for _, f := range t.Obj.Fields {
			if !cField(f.Type, enclosing) {
				return false
			}
		}
		return true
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
		checkCallbackABI(c.info, t, c.report)
		for _, p := range t.Params {
			c.typ(p.Type, allowRaw)
		}
		c.typ(t.Result, allowRaw)
	}
}

// Y11, A19: a callback signature uses by-value C ABI types only.
func checkCallbackABI(info *Info, t *syntax.FnType, report func(string, source.Span, string)) {
	if t.Kind != syntax.ExternCFn {
		return
	}
	for _, p := range t.Params {
		switch {
		case p.Mode != syntax.NoMode:
			report("ABI.0001", p.Sp, "C callback parameter cannot use a Pert borrow mode")
		case !isCABIType(info.TypeOf[p.Type], false):
			report("ABI.0001", p.Sp, "C callback parameter type has no C ABI representation")
		}
	}
	if t.Result != nil && !isCABIType(info.TypeOf[t.Result], true) {
		report("ABI.0001", authorityTypeSpan(t.Result), "C callback result type has no C ABI representation")
	}
}

// A11–A13, B9: check the resolved callee of a call outside a trusted body.
func (c *authorityChecker) call(obj Object, span source.Span) {
	switch o := obj.(type) {
	case *Builtin:
		if _, ok := trustedIntrinsics[o.Name()]; ok && o.Kind == BuiltinFunc {
			c.report("AUTH.0007", span, "raw primitive "+o.Name()+" requires a trusted body")
		}
	case *Func:
		if o.Fn == nil || hasAttr(o.Fn.Attrs, "unsafe_call") {
			c.report("AUTH.0008", span, "call to "+o.Name()+" requires a trusted body")
		}
	}
}
