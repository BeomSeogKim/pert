package syntax

import "pert/internal/lex"

// Y14, Y15, Y24: parse alternatives, payload bindings and literal patterns.
func (p *parser) patterns() []Pattern {
	var pats []Pattern
	for {
		pat := p.pattern()
		if pat == nil {
			return nil
		}
		pats = append(pats, pat)
		if !p.eat("|") {
			return pats
		}
	}
}

func (p *parser) pattern() Pattern {
	start := p.token(0)
	switch {
	case p.eat("_"):
		return &WildPat{Sp: start.Span}
	case p.eat("("):
		if !p.expect(")") {
			return nil
		}
		return &UnitPat{Sp: p.span(start.Span)}
	}

	neg := p.eat("-")
	if lit := literal(p.token(0)); lit != nil {
		switch {
		case lit.Kind == "float" || lit.Kind == "text":
			p.errorf("SYN.0005", lit.Sp, "%s literal has no pattern form", lit.Kind)
			p.recover()
			return nil
		case neg && lit.Kind != "int":
			p.unexpected("integer pattern after '-'")
			return nil
		}
		p.next()
		return &LitPat{Neg: neg, Lit: lit, Sp: p.span(start.Span)}
	}
	if neg {
		p.unexpected("integer pattern after '-'")
		return nil
	}

	head := p.path()
	if head == nil {
		return nil
	}
	if len(head.Segs) == 1 {
		switch head.Segs[0].Name {
		case "Some", "None", "Ok", "Err":
		default:
			p.errorf("SYN.0004", head.Sp, "%q is not an unqualified variant head", head.Segs[0].Name)
			p.recover()
			return nil
		}
	}

	var bindings []*Ident
	if p.eat("(") {
		var ok bool
		bindings, ok = readList(p, ")", false, p.payloadBinding)
		if !ok {
			return nil
		}
		p.next() // ")"
	}
	return &VariantPat{Head: head, Bindings: bindings, Sp: p.span(start.Span)}
}

// SYN.0004, F4
func (p *parser) payloadBinding() *Ident {
	tok := p.token(0)
	switch {
	case p.eat("_"):
		return &Ident{Name: tok.Text, Sp: tok.Span}
	case tok.Kind == lex.Ident:
		if next := p.token(1).Text; next != "::" && next != "(" {
			return p.ident()
		}
	case tok.Text == "(" || literal(tok) != nil || tok.Text == "-" && literal(p.token(1)) != nil:
	default:
		p.unexpected("payload binding")
		return nil
	}
	p.errorf("SYN.0004", tok.Span, "expected a binding, found a payload pattern")
	p.recover()
	return nil
}
