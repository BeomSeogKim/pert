package check

import (
	"fmt"

	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// S12, S16, S17: type the patterns before checking the arm bindings.
func (c *bodyChecker) matchStmt(e *syntax.MatchStmt) bool {
	subject := c.expr(e.Subject, nil)
	c.acceptJoinedResult(e.Subject)
	p := newBodyPatterns(subject)
	allEnd := len(e.Arms) != 0
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, i == len(e.Arms)-1)
		if !c.block(arm.Body) {
			allEnd = false
		}
	}
	c.coverage(p, e.Sp)
	return subject == bodyNever || allEnd
}

func (c *bodyChecker) matchExpr(e *syntax.MatchExpr, want types.Type) types.Type {
	subject := c.expr(e.Subject, nil)
	c.acceptJoinedResult(e.Subject)
	p := newBodyPatterns(subject)
	arms := make([]syntax.Expr, 0, len(e.Arms))
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, i == len(e.Arms)-1)
		arms = append(arms, arm.Value)
	}
	c.coverage(p, e.Sp)
	got := c.common(arms, want)
	if subject == bodyNever {
		return bodyNever
	}
	if p.bad {
		return invalid
	}
	return got
}

type bodyPatterns struct {
	subject  types.Type
	variants []*types.Variant
	seen     map[string]bool
	wild     bool
	bad      bool
}

func newBodyPatterns(t types.Type) *bodyPatterns {
	p := &bodyPatterns{subject: t, seen: make(map[string]bool), bad: t == invalid || t == bodyNever}
	if n, ok := t.(*types.Named); ok && n.Obj.Kind == types.EnumType {
		p.variants = n.Obj.Variants
	}
	return p
}

func (p *bodyPatterns) isEnum() bool {
	switch t := p.subject.(type) {
	case *types.Option, *types.Result:
		return true
	case *types.Named:
		return t.Obj.Kind == types.EnumType
	}
	return false
}

func (c *bodyChecker) pattern(p *bodyPatterns, pats []syntax.Pattern, last bool) {
	if len(pats) != 1 {
		c.sharedPattern(p, pats)
		return
	}

	var key string
	var at source.Span
	switch pat := pats[0].(type) {
	case *syntax.WildPat:
		if p.isEnum() {
			c.report("TYPE.0024", pat.Sp, "enum match cannot contain a wildcard arm")
			p.bad = true
		} else if p.wild || len(p.seen) != 0 && !last {
			c.report("FLOW.0004", pat.Sp, "wildcard overlaps another match arm")
			p.bad = true
		}
		p.wild = true
		return
	case *syntax.VariantPat:
		at = pat.Sp
		var payload types.Type
		key, payload = c.variantPattern(p.subject, pat)
		for _, id := range pat.Bindings {
			c.patternBinding(id, payload)
		}
	case *syntax.LitPat:
		at = pat.Sp
		if pat.Lit.Kind != "int" && pat.Lit.Kind != "bool" {
			c.unsupported(pat.Sp, "literal pattern form")
			c.info.Types[pat.Lit] = invalid
			break
		}
		t := c.literal(pat.Lit, p.subject, pat.Neg, pat.Sp)
		c.info.Types[pat.Lit] = t
		if t != invalid && c.require(p.subject, t, pat.Sp, "TYPE.0001") {
			key = pat.Lit.Text
			if pat.Lit.Kind == "int" {
				n, _ := lit.Int(key)
				if pat.Neg {
					n.Neg(n)
				}
				key = n.String()
			}
		}
	case *syntax.UnitPat:
		c.unsupported(pat.Sp, "unit pattern")
	}
	c.recordPattern(p, key, at)
}

// Y14, Y15, S17: each alternative contributes to coverage. The one payload
// that stage 0 supports has the same F1 mode in every alternative once its
// type agrees, because all alternatives inspect or own the same subject.
func (c *bodyChecker) sharedPattern(p *bodyPatterns, pats []syntax.Pattern) {
	var first *syntax.Ident
	var firstType types.Type
	valid, haveVariant := true, false
	for _, pat := range pats {
		v, ok := pat.(*syntax.VariantPat)
		if !ok {
			var at source.Span
			switch pat := pat.(type) {
			case *syntax.WildPat:
				at = pat.Sp
			case *syntax.LitPat:
				at = pat.Sp
			case *syntax.UnitPat:
				at = pat.Sp
			}
			c.report("TYPE.0026", at, "shared-arm alternative is not a variant pattern")
			valid = false
			continue
		}
		key, payload := c.variantPattern(p.subject, v)
		c.recordPattern(p, key, v.Sp)
		if key == "" {
			valid = false
			continue
		}
		var binding *syntax.Ident
		if len(v.Bindings) == 1 && v.Bindings[0].Name != "_" {
			binding = v.Bindings[0]
		}
		if !haveVariant {
			first, firstType = binding, payload
			haveVariant = true
		} else if (first == nil) != (binding == nil) || first != nil &&
			(first.Name != binding.Name || !types.Identical(firstType, payload)) {
			c.report("TYPE.0026", v.Sp, "shared-arm alternatives must bind the same names with the same types and ownership modes")
			valid = false
		}
	}
	if valid {
		if first != nil {
			c.patternBinding(first, firstType)
		}
		return
	}
	p.bad = true
	for _, pat := range pats {
		if v, ok := pat.(*syntax.VariantPat); ok {
			for _, id := range v.Bindings {
				c.setLocal(id, invalid)
			}
		}
	}
}

// S16: a head that resolves to no variant is TYPE.0023; one without a
// binding is NAME.0001 from Resolve.
func (c *bodyChecker) variantPattern(subject types.Type, pat *syntax.VariantPat) (string, types.Type) {
	obj := c.use(pat.Head)
	v, _ := obj.(*VariantObj)
	switch {
	case obj != nil && v == nil:
		c.report("TYPE.0023", pat.Sp, "pattern head names no variant")
	case v != nil && multiPayload(v):
		c.unsupported(pat.Sp, "pattern with multiple payloads")
	case subject != invalid && subject != bodyNever && v != nil:
		payload, same := variantPayload(v, subject)
		if same && len(pat.Bindings) == variantArity(v) {
			return v.Name(), payload
		}
		c.report("TYPE.0023", pat.Sp, "variant does not match the subject type or payload arity")
	}
	return "", invalid
}

// F12: the arm shares one local per name, so report an unused name once.
func (c *bodyChecker) patternBinding(id *syntax.Ident, payload types.Type) {
	c.setLocal(id, payload)
	if o, ok := c.info.Defs[id].(*Local); ok && !o.Used && payload != invalid {
		message := fmt.Sprintf("named payload binding %q is unused", id.Name)
		if newBodyPatterns(payload).isEnum() {
			message += "; a payload position does not take a variant"
		}
		c.report("TYPE.0025", id.Sp, message)
	}
}

func (c *bodyChecker) recordPattern(p *bodyPatterns, key string, at source.Span) {
	if key == "" {
		p.bad = true
		return
	}
	if p.seen[key] || p.wild {
		c.report("FLOW.0004", at, "match arms overlap")
		p.bad = true
	}
	p.seen[key] = true
}

// S16–S17: bad patterns already explain why their coverage is unreliable.
func (c *bodyChecker) coverage(p *bodyPatterns, sp source.Span) {
	if p.bad || p.wild {
		return
	}
	var missing string
	switch p.subject.(type) {
	case *types.Option:
		missing = firstAbsent(p.seen, "Some", "None")
	case *types.Result:
		missing = firstAbsent(p.seen, "Ok", "Err")
	default:
		switch {
		case p.isEnum():
			for _, v := range p.variants {
				if !p.seen[v.Name] {
					missing = v.Name
					break
				}
			}
		case p.subject == bodyBool:
			missing = firstAbsent(p.seen, "true", "false")
		default:
			missing = "_"
		}
	}
	if missing != "" {
		c.report("FLOW.0003", sp, fmt.Sprintf("match does not cover %s", missing))
		p.bad = true
	}
}

func firstAbsent(seen map[string]bool, names ...string) string {
	for _, name := range names {
		if !seen[name] {
			return name
		}
	}
	return ""
}
