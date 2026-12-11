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
	p := newBodyPatterns(subject)
	allEnd := len(e.Arms) != 0
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, arm.Sp, i == len(e.Arms)-1)
		if !c.block(arm.Body) {
			allEnd = false
		}
	}
	c.coverage(p, e.Sp)
	return subject == bodyNever || allEnd
}

func (c *bodyChecker) matchExpr(e *syntax.MatchExpr, want types.Type) types.Type {
	subject := c.expr(e.Subject, nil)
	p := newBodyPatterns(subject)
	arms := make([]syntax.Expr, 0, len(e.Arms))
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, arm.Sp, i == len(e.Arms)-1)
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

func (c *bodyChecker) pattern(p *bodyPatterns, pats []syntax.Pattern, sp source.Span, last bool) {
	if len(pats) != 1 {
		// Y15, S17: every alternative of a shared arm is a variant pattern.
		// A shared arm of variants (Y14) is not supported in stage 0.
		variants := true
		for _, pat := range pats {
			var at source.Span
			switch pat := pat.(type) {
			case *syntax.VariantPat:
				continue
			case *syntax.WildPat:
				at = pat.Sp
			case *syntax.LitPat:
				at = pat.Sp
			case *syntax.UnitPat:
				at = pat.Sp
			}
			c.report("TYPE.0026", at, "shared-arm alternative is not a variant pattern")
			variants = false
		}
		if variants {
			c.unsupported(sp, "shared match arm")
		}
		p.bad = true
		for _, pat := range pats {
			if v, ok := pat.(*syntax.VariantPat); ok {
				for _, id := range v.Bindings {
					c.setLocal(id, invalid)
				}
			}
		}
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
		// S16: a head that resolves to no variant (a constant, a type, a
		// function) is TYPE.0023; one without a binding is NAME.0001.
		obj := c.use(pat.Head)
		v, _ := obj.(*VariantObj)
		if obj != nil && v == nil {
			c.report("TYPE.0023", pat.Sp, "pattern head names no variant")
		} else if v != nil && multiPayload(v) {
			c.unsupported(pat.Sp, "pattern with multiple payloads")
		} else if p.subject != invalid && p.subject != bodyNever && v != nil {
			payload, same := variantPayload(v, p.subject)
			if !same || len(pat.Bindings) != variantArity(v) {
				c.report("TYPE.0023", pat.Sp, "variant does not match the subject type or payload arity")
			} else {
				key = v.Name()
				for _, id := range pat.Bindings {
					c.setLocal(id, payload)
					if o, ok := c.info.Defs[id].(*Local); ok && !o.Used {
						message := fmt.Sprintf("named payload binding %q is unused", id.Name)
						if newBodyPatterns(payload).isEnum() {
							message += "; a payload position does not take a variant"
						}
						c.report("TYPE.0025", id.Sp, message)
					}
				}
			}
		}
		if key == "" {
			for _, id := range pat.Bindings {
				c.setLocal(id, invalid)
			}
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
