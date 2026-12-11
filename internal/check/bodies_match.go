package check

import (
	"fmt"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// S12, S16, S17: type the patterns before checking the arm bindings.
// S40, F1: a named subject is inspected as a place.
func (c *bodyChecker) matchStmt(e *syntax.MatchStmt) bool {
	subject := c.expr(e.Subject, nil)
	c.noteConstantBool(e.Subject)
	c.noteConstantKey(e.Subject)
	p := newBodyPatterns(subject)
	allEnd := len(e.Arms) != 0
	key := matchKey(c.info, e.Subject)
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, i == len(e.Arms)-1)
		// S11, S12, I2: an arm that an earlier arm shadows for a known
		// subject is checked but never completes the statement.
		shadowed := matchShadowed(key, i, func(j int) []syntax.Pattern { return e.Arms[j].Pats })
		if !c.block(arm.Body) && !shadowed {
			allEnd = false
		}
	}
	c.coverage(p, e.Sp)
	return subject == bodyNever || allEnd
}

func (c *bodyChecker) matchExpr(e *syntax.MatchExpr, want types.Type, valueRequired bool) types.Type {
	subject := c.expr(e.Subject, nil) // S40, F1
	c.noteConstantBool(e.Subject)
	c.noteConstantKey(e.Subject)
	p := newBodyPatterns(subject)
	selected := -1
	if c.decl && !p.bad {
		selected = (&armWalk{c: c}).valueArm(e) // G9, G10, S16: check all patterns.
	}
	arms := make([]syntax.Expr, 0, len(e.Arms))
	for i, arm := range e.Arms {
		c.pattern(p, arm.Pats, i == len(e.Arms)-1)
		if selected < 0 || i == selected {
			arms = append(arms, arm.Value)
		}
	}
	c.coverage(p, e.Sp)
	got := c.common(arms, want, valueRequired)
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
		var payloads []types.Type
		key, payloads = c.variantPattern(p.subject, pat)
		for j, id := range pat.Bindings {
			c.patternBinding(id, payloads[j])
		}
	case *syntax.LitPat:
		// Y24: an integer, char or bool literal matches by equality.
		at = pat.Sp
		if pat.Lit.Kind != "int" && pat.Lit.Kind != "bool" && pat.Lit.Kind != "char" {
			// Guard: the parser rejects float and text patterns (Y24, SYN.0005).
			c.unsupported(pat.Sp, "literal pattern form")
			c.info.Types[pat.Lit] = invalid
			break
		}
		t := c.literal(pat.Lit, p.subject, pat.Neg, pat.Sp)
		c.info.Types[pat.Lit] = t
		if t != invalid && c.require(p.subject, t, pat.Sp, "TYPE.0001") {
			key = matchLiteralKey(pat.Lit, pat.Neg)
		}
	case *syntax.UnitPat:
		// Y24, S16: `()` matches the one unit value.
		at = pat.Sp
		if c.require(p.subject, bodyUnit, pat.Sp, "TYPE.0001") && p.subject != invalid {
			key = "()"
		}
	}
	c.recordPattern(p, key, at)
}

// Y14, Y15, S17: each alternative contributes to coverage. Every
// alternative binds the same names with the same types; a binding then has
// the same F1 mode in every alternative, because all alternatives inspect or
// own the same subject.
func (c *bodyChecker) sharedPattern(p *bodyPatterns, pats []syntax.Pattern) {
	var first []*syntax.Ident
	firstTypes := make(map[string]types.Type)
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
		// Y15: a variant-shaped alternative whose head resolves to a
		// constant or a type is no variant pattern.
		if obj := c.use(v.Head); obj != nil {
			if _, variant := obj.(*VariantObj); !variant {
				c.report("TYPE.0026", v.Sp, "shared-arm alternative is not a variant pattern")
				valid = false
				continue
			}
		}
		key, payloads := c.variantPattern(p.subject, v)
		c.recordPattern(p, key, v.Sp)
		if key == "" {
			valid = false
			continue
		}
		named := make(map[string]types.Type)
		var bindings []*syntax.Ident
		for j, id := range v.Bindings {
			if id.Name != "_" {
				named[id.Name] = payloads[j]
				bindings = append(bindings, id)
			}
		}
		if !haveVariant {
			first, firstTypes = bindings, named
			haveVariant = true
		} else if !sameBindings(firstTypes, named) {
			c.report("TYPE.0026", v.Sp, "shared-arm alternatives must bind the same names with the same types and ownership modes")
			valid = false
		}
	}
	if valid {
		for _, id := range first {
			c.patternBinding(id, firstTypes[id.Name])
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

func sameBindings(a, b map[string]types.Type) bool {
	if len(a) != len(b) {
		return false
	}
	for name, t := range a {
		if u, ok := b[name]; !ok || !types.Identical(t, u) {
			return false
		}
	}
	return true
}

// S16, F4: a head that resolves to no variant is TYPE.0023; one without a
// binding is NAME.0001 from Resolve. Each binding takes the type of its
// payload position; all are invalid when the pattern does not match.
func (c *bodyChecker) variantPattern(subject types.Type, pat *syntax.VariantPat) (string, []types.Type) {
	obj := c.use(pat.Head)
	v, _ := obj.(*VariantObj)
	switch {
	case obj != nil && v == nil:
		c.report("TYPE.0023", pat.Sp, "pattern head names no variant")
	case subject != invalid && subject != bodyNever && v != nil:
		payload, same := variantPayload(v, subject)
		if same && len(pat.Bindings) == variantArity(v) {
			payloads := make([]types.Type, len(pat.Bindings))
			for j := range payloads {
				payloads[j] = payload
				if !genericVariant(v) {
					payloads[j] = v.Variant.Payloads[j]
				}
			}
			return v.Name(), payloads
		}
		c.report("TYPE.0023", pat.Sp, "variant does not match the subject type or payload arity")
	}
	payloads := make([]types.Type, len(pat.Bindings))
	for j := range payloads {
		payloads[j] = invalid
	}
	return "", payloads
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
		case p.subject == bodyUnit:
			missing = firstAbsent(p.seen, "()")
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
