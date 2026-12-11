package check

import (
	"pert/internal/syntax"
	"pert/internal/types"
)

// grantKind returns the A1 kind that t names as a capability type (A27),
// or "".
func grantKind(t types.Type) string {
	named, ok := t.(*types.Named)
	if !ok || !authorityKinds[named.Obj.Name] || nominalType(named.Obj.Name) != named {
		return ""
	}
	return named.Obj.Name
}

// testSignature checks a @test function's signature: X1 requires a unit
// result, and A9, A27 admit as parameters only grants declared `K`,
// `read K`, `write K` or by-value `Option<K>`, each kind at most once.
func (c *authorityChecker) testSignature(d *syntax.FnDecl) {
	if d.Result != nil {
		if t := c.info.TypeOf[d.Result]; t != types.Typ[types.Unit] && t != invalid {
			c.report("TEST.0001", authorityTypeSpan(d.Result), "a test returns unit")
		}
	}
	seen := make(map[string]bool)
	for _, p := range d.Params {
		t := c.info.TypeOf[p.Type]
		if t == nil || t == invalid {
			continue
		}
		kind := grantKind(t)
		if option, ok := t.(*types.Option); ok && p.Mode == syntax.NoMode {
			kind = grantKind(option.Elem)
		}
		switch {
		case kind == "":
			c.report("AUTH.0004", p.Sp, "a test parameter is a grant K, read K, write K or Option<K>")
		case seen[kind]:
			c.report("AUTH.0005", p.Sp, "grant "+kind+" occurs more than once in the test signature")
		}
		seen[kind] = true
	}
}
