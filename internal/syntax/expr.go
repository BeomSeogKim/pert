package syntax

import (
	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
)

// ParseExpr parses one expression and requires the end of the input.
func ParseExpr(f *source.File, toks []lex.Token) (Expr, []diag.Occurrence) {
	p := newParser(f, toks)
	e := p.expr()
	p.requireEOF()
	return e, p.diags
}

func (p *parser) expr() Expr {
	return p.binary(1)
}

const comparison = 3

func precedence(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "==", "!=", "<", "<=", ">", ">=":
		return comparison
	case "|":
		return 4
	case "^":
		return 5
	case "&":
		return 6
	case "<<", ">>":
		return 7
	case "+", "-":
		return 8
	case "*", "/", "%":
		return 9
	}
	return 0
}

// Y16: raising the minimum precedence for the right operand folds to the left.
func (p *parser) binary(minPrec int) Expr {
	start := p.token(0).Span
	left := p.prefix()
	compared := false
	for left != nil {
		op := p.token(0)
		prec := precedence(op.Text)
		if prec < minPrec {
			break
		}
		if prec == comparison {
			if compared {
				p.errorf("SYN.0003", op.Span, "comparison is chained without parentheses")
				p.recover()
				return left
			}
			compared = true
		}
		p.next()
		right := p.binary(prec + 1)
		if right == nil {
			return nil
		}
		left = &BinaryExpr{Op: op.Text, X: left, Y: right, Sp: p.span(start)}
	}
	return left
}

func (p *parser) prefix() Expr {
	tok := p.token(0)
	switch tok.Text {
	case "!", "~", "-":
		p.next()
		x := p.prefix()
		if x == nil {
			return nil
		}
		return &UnaryExpr{Op: tok.Text, X: x, Sp: p.span(tok.Span)}
	}
	return p.postfix()
}

// Y16
func (p *parser) postfix() Expr {
	start := p.token(0).Span
	x := p.primary()
	for x != nil {
		switch p.token(0).Text {
		case "(":
			x = p.call(start, x)
		case "[":
			p.next()
			var index Expr
			if !p.eat("..") {
				index = p.expr()
			}
			if !p.expect("]") {
				return nil
			}
			x = &IndexExpr{X: x, Index: index, Sp: p.span(start)}
		case ".":
			p.next()
			name := p.ident()
			if name == nil {
				return nil
			}
			x = &SelectExpr{X: x, Name: name, Sp: p.span(start)}
		case "?":
			p.next()
			x = &TryExpr{X: x, Sp: p.span(start)}
		default:
			return x
		}
	}
	return nil
}

func (p *parser) primary() Expr {
	tok := p.token(0)
	switch tok.Text {
	case "(":
		return p.paren()
	case "[":
		return p.array()
	case "move":
		return p.move()
	case "if":
		return p.ifExpr()
	case "match":
		return p.matchExpr()
	case "sizeof", "alignof", "offsetof":
		if p.token(1).Text == "(" {
			return p.layout()
		}
	}
	if isGenericHead(tok.Text) && p.token(1).Text == "<" {
		return p.typedCall()
	}
	if lit := literal(tok); lit != nil {
		p.next()
		return lit
	}
	if tok.Kind == lex.Ident {
		path := p.path()
		if path == nil {
			return nil
		}
		if isScopedHead(path) && p.at("(") {
			p.errorf("SYN.0008", path.Sp, "%s is a statement, not a value", Dump(path))
		}
		return &PathExpr{Path: path, Sp: path.Sp}
	}
	p.unexpected("expression")
	return nil
}

// S35, Y12: the exact heads of the split and spawn statements.
func isScopedHead(path *Path) bool {
	switch Dump(path) {
	case "split_write", "thread::spawn":
		return true
	}
	return false
}

// B4, Y18
func isGenericHead(name string) bool {
	switch name {
	case "checked_enum", "checked_int", "convert", "load_le", "load_be", "low_bits",
		"store_le", "store_be", "to_float", "trunc_int":
		return true
	}
	return false
}

func (p *parser) typedCall() Expr {
	head := p.next()
	p.next() // "<"
	types, _, ok := p.typeArgs()
	if !ok || !p.expect("(") {
		return nil
	}
	args, ok := readList(p, ")", true, p.arg)
	if !ok {
		return nil
	}
	p.next() // ")"
	return &TypedCallExpr{
		Head:  &Ident{Name: head.Text, Sp: head.Span},
		TArgs: types,
		Args:  args,
		Sp:    p.span(head.Span),
	}
}

// Y19
func (p *parser) layout() Expr {
	op := p.next()
	p.next() // "("
	typ := p.typ()
	var field *Ident
	if op.Text == "offsetof" {
		if !p.expect(",") {
			return nil
		}
		field = p.ident()
	}
	p.eat(",")
	if !p.expect(")") {
		return nil
	}
	return &LayoutExpr{Op: op.Text, Type: typ, Field: field, Sp: p.span(op.Span)}
}

// Y20
func (p *parser) call(start source.Span, fun Expr) Expr {
	p.next() // "("
	call := &CallExpr{Fun: fun}
	var ok bool
	if p.token(0).Kind == lex.Ident && p.token(1).Text == ":" {
		call.Fields, ok = readList(p, ")", false, p.fieldInit)
	} else {
		call.Args, ok = readList(p, ")", true, p.arg)
	}
	if !ok {
		return nil
	}
	p.next() // ")"
	call.Sp = p.span(start)
	return call
}

func (p *parser) fieldInit() *FieldInit {
	name := p.ident()
	if name == nil || !p.expect(":") {
		return nil
	}
	value := p.expr()
	if value == nil {
		return nil
	}
	return &FieldInit{Name: name, Value: value, Sp: p.span(name.Sp)}
}

func (p *parser) arg() *Arg {
	start := p.token(0).Span
	write := p.eat("write")
	operand := p.token(0).Span
	x := p.expr()
	if x == nil {
		return nil
	}
	sp := p.span(start)
	if write && !isPlace(x) {
		p.errorf("SYN.0006", through(operand, sp), "write operand is not a place")
		p.recover()
	}
	return &Arg{Write: write, X: x, Sp: sp}
}

func (p *parser) move() Expr {
	start := p.next().Span
	if !p.expect("(") {
		return nil
	}
	operand := p.token(0).Span
	x := p.expr()
	if x != nil && !isPlace(x) {
		p.errorf("SYN.0009", p.span(operand), "move operand is not a place")
		p.recover()
	}
	p.eat(",")
	if !p.expect(")") {
		return nil
	}
	return &MoveExpr{Place: x, Sp: p.span(start)}
}

// Y23: the syntax of places permits only these bases and suffixes.
func isPlace(x Expr) bool {
	for {
		switch e := x.(type) {
		case *PathExpr:
			return true
		case *ParenExpr:
			x = e.X
		case *SelectExpr:
			x = e.X
		case *IndexExpr:
			x = e.X
		default:
			return false
		}
	}
}

// SYN.0007
func (p *parser) paren() Expr {
	start := p.next().Span
	if p.eat(")") {
		return &UnitExpr{Sp: p.span(start)}
	}
	var inner Expr
	if !p.at(",") {
		inner = p.expr()
	}
	if p.at(",") {
		p.errorf("SYN.0007", p.next().Span, "comma in a parenthesized expression")
		for {
			p.recover()
			if !p.eat(",") {
				break
			}
		}
	}
	if !p.expect(")") {
		return nil
	}
	return &ParenExpr{X: inner, Sp: p.span(start)}
}

func (p *parser) array() Expr {
	start := p.next().Span
	if p.eat("]") {
		return &ArrayExpr{Sp: p.span(start)}
	}
	if p.at(",") && p.token(1).Text == "]" {
		p.errorf("SYN.0007", p.next().Span, "comma in an empty list")
		p.next()
		return &ArrayExpr{Sp: p.span(start)}
	}
	array := &ArrayExpr{}
	first := p.expr()
	if first != nil {
		array.Elems = append(array.Elems, first)
	}
	if p.eat(";") {
		array.Repeat = p.expr()
	} else {
		for p.moreListItems("]") {
			if elem := p.expr(); elem != nil {
				array.Elems = append(array.Elems, elem)
			}
		}
		if !p.at("]") {
			return nil
		}
	}
	if !p.expect("]") {
		return nil
	}
	array.Sp = p.span(start)
	return array
}

// Y22
func (p *parser) ifExpr() Expr {
	start := p.next().Span
	cond := p.expr()
	then := p.branchValue()
	if !p.expect("else") {
		return nil
	}
	var otherwise Expr
	if p.at("if") {
		otherwise = p.ifExpr()
	} else {
		otherwise = p.branchValue()
	}
	if then == nil || otherwise == nil {
		return nil
	}
	return &IfExpr{Cond: cond, Then: then, Else: otherwise, Sp: p.span(start)}
}

func (p *parser) branchValue() Expr {
	if !p.expect("{") {
		return nil
	}
	value := p.armValue()
	if !p.expect("}") {
		return nil
	}
	return value
}

func (p *parser) matchExpr() Expr {
	start := p.next().Span
	subject := p.expr()
	if !p.expect("{") {
		return nil
	}
	arms, ok := readList(p, "}", true, p.valueArm)
	if !ok {
		return nil
	}
	p.next() // "}"
	return &MatchExpr{Subject: subject, Arms: arms, Sp: p.span(start)}
}

func (p *parser) valueArm() *ValueArm {
	start := p.token(0).Span
	pats := p.patterns()
	if pats == nil || !p.expect("=>") {
		return nil
	}
	value := p.armValue()
	if value == nil {
		return nil
	}
	return &ValueArm{Pats: pats, Value: value, Sp: p.span(start)}
}

func (p *parser) armValue() Expr {
	start := p.token(0).Span
	switch {
	case p.eat("return"):
		var value Expr
		if !p.at(",") && !p.at("}") && p.token(0).Kind != lex.EOF {
			value = p.expr()
		}
		return &ArmReturn{Value: value, Sp: p.span(start)}
	case p.eat("break"):
		return &ArmBreak{Sp: start}
	case p.eat("continue"):
		return &ArmContinue{Sp: start}
	default:
		return p.expr()
	}
}
