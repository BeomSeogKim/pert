package check

import (
	"fmt"

	"pert/internal/syntax"
	"pert/internal/types"
)

// T18, Y21, S22: a struct is constructed by name with every field given
// exactly once by name; initializers are checked in written order.
func (c *bodyChecker) structCall(o *TypeObj, e *syntax.CallExpr) types.Type {
	named := o.Named
	if named == nil || named.Obj.Kind != types.StructType || len(e.Args) != 0 {
		c.constructorForm(e)
		return invalid
	}
	given := make(map[string]bool, len(e.Fields))
	bad, diverges := false, false
	for _, init := range e.Fields {
		field := structField(named, init.Name.Name)
		var want types.Type = invalid
		switch {
		case field == nil:
			c.report("TYPE.0015", init.Name.Sp, fmt.Sprintf("struct %s has no field %s", named, init.Name.Name))
			bad = true
		case given[field.Name]:
			c.report("TYPE.0014", init.Sp, fmt.Sprintf("field %s is given twice", field.Name))
			bad = true
		default:
			want = field.Type
			if !c.fieldAccessible(o.Module, field) {
				c.report("NAME.0003", init.Name.Sp, fmt.Sprintf("field %s of %s is inaccessible", field.Name, named))
				bad = true
			}
		}
		if field != nil {
			given[field.Name] = true
		}
		got := c.expect(init.Value, want, "TYPE.0001")
		bad = bad || got == invalid
		diverges = diverges || got == bodyNever
	}
	for _, field := range named.Obj.Fields {
		if !given[field.Name] {
			c.report("TYPE.0013", e.Sp, fmt.Sprintf("construction of %s lacks field %s", named, field.Name))
			bad = true
		}
	}
	switch {
	case bad:
		return invalid
	case diverges:
		return bodyNever
	}
	return named
}

// Y21: named field initializers construct a struct only. Type every
// operand so that later passes see a complete tree.
func (c *bodyChecker) constructorForm(e *syntax.CallExpr) {
	c.report("TYPE.0015", e.Sp, "constructor form is incompatible with its declaration")
	for _, a := range e.Args {
		c.expr(a.X, invalid)
	}
	for _, init := range e.Fields {
		c.expr(init.Value, invalid)
	}
}

func structField(t types.Type, name string) *types.Field {
	named, ok := t.(*types.Named)
	if !ok || named.Obj.Kind != types.StructType {
		return nil
	}
	for _, field := range named.Obj.Fields {
		if field.Name == name {
			return field
		}
	}
	return nil
}

// S22: a field carries its own visibility relative to the struct's module.
func (c *bodyChecker) fieldAccessible(owner *Module, field *types.Field) bool {
	return owner == nil || owner == c.mod || field.Vis == syntax.Pub ||
		field.Vis == syntax.PubPackage && owner.Package == c.mod.Package
}

// T27, S22: a field of a struct value, reached through a binding, a
// projection or a temporary.
func (c *bodyChecker) selectExpr(e *syntax.SelectExpr, valueRequired bool) types.Type {
	x := c.expr(e.X, nil)
	if x == invalid || x == bodyNever {
		return x
	}
	// O18, O40, D6: Buffer exposes a place only. An invalid projection
	// supplies neither a type nor a transfer for the later checks.
	if IsBuffer(x) && e.Name.Name == "bytes" {
		if valueRequired {
			c.report("TYPE.0001", e.Sp, "a Buffer's bytes are a place, not a value; borrow them or form a view")
			return invalid
		}
		return &types.Slice{Elem: types.Typ[types.U8]}
	}
	field := structField(x, e.Name.Name)
	if field == nil {
		c.report("NAME.0001", e.Name.Sp, fmt.Sprintf("%s has no field %s", x, e.Name.Name))
		return invalid
	}
	if !c.fieldAccessible(c.structModule(x.(*types.Named)), field) {
		c.report("NAME.0003", e.Name.Sp, fmt.Sprintf("field %s of %s is inaccessible", field.Name, x))
		return invalid
	}
	return field.Type
}

func (c *bodyChecker) structModule(t *types.Named) *Module {
	if decl, ok := t.Obj.Decl.(*syntax.StructDecl); ok {
		if o, ok := c.info.Defs[decl.Name].(*TypeObj); ok {
			return o.Module
		}
	}
	return nil
}
