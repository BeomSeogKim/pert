package policy

import "pert/internal/syntax"

// P4, P6 and the Q-D predicate grammar.
func (p *parser) pred() Pred {
	return p.binaryPred("or", p.andPred)
}

func (p *parser) andPred() Pred {
	return p.binaryPred("and", p.notPred)
}

func (p *parser) binaryPred(op string, operand func() Pred) Pred {
	start := p.token(0)
	x := operand()
	for p.eat(op) {
		y := operand()
		if p.failed {
			return nil
		}
		x = &BinaryPred{Op: op, X: x, Y: y, Sp: p.span(start)}
	}
	return x
}

func (p *parser) notPred() Pred {
	start, next := p.token(0), p.token(1)
	if start.Text == "not" && (isWord(next) || next.Text == "(") &&
		(next.Text != "in" || p.token(2).Text != "{") && p.eat("not") {
		x := p.notPred()
		return &NotPred{X: x, Sp: p.span(start)}
	}
	return p.atom()
}

func (p *parser) atom() Pred {
	if p.failed {
		return nil
	}
	start, next := p.token(0), p.token(1)
	if p.eat("(") {
		x := p.pred()
		p.expect(")")
		return &ParenPred{X: x, Sp: p.span(start)}
	}
	if start.Text == "true" && next.Text != "==" && next.Text != "in" {
		p.pos++
		return &TruePred{Sp: start.Span}
	}
	if next.Text == "(" {
		switch start.Text {
		case "under":
			p.pos += 2
			n := &UnderPred{}
			if p.token(1).Text == "," {
				n.Field = p.ident()
				p.expect(",")
			}
			n.Path = p.path()
			p.expect(")")
			n.Sp = p.span(start)
			return n
		case "in_selector":
			p.pos += 2
			id := p.ident()
			p.expect(")")
			return &InSelectorPred{ID: id, Sp: p.span(start)}
		case "exists":
			p.pos += 2
			edge := p.ident()
			p.expect(",")
			x := p.pred()
			p.expect(")")
			return &ExistsPred{Edge: edge, P: x, Sp: p.span(start)}
		}
	}
	return p.fieldPred()
}

func (p *parser) fieldPred() Pred {
	start := p.token(0)
	field := p.ident()
	if field == nil {
		return nil
	}
	switch {
	case p.eat("=="):
		value := p.path()
		return &EqPred{Field: field, Value: value, Sp: p.span(start)}
	case p.eat("in"):
		p.expect("{")
		n := &InPred{Field: field, Values: []*syntax.Path{p.path()}}
		for p.eat(",") && p.token(0).Text != "}" {
			n.Values = append(n.Values, p.path())
		}
		p.expect("}")
		n.Sp = p.span(start)
		return n
	default:
		return &FieldPred{Field: field, Sp: field.Sp}
	}
}
