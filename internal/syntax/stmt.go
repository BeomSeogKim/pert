package syntax

import "pert/internal/lex"

// S10: a block is a braced list of statements and a lexical scope.
func (p *parser) block() *Block {
	start := p.token(0).Span
	if !p.want("{") {
		return nil
	}
	b := &Block{}
	for !p.at("}") && p.token(0).Kind != lex.EOF {
		if s := p.stmt(); s != nil {
			b.Stmts = append(b.Stmts, s)
		} else {
			p.syncStmt()
		}
	}
	p.want("}")
	b.Sp = p.span(start)
	return b
}

// Skip to the next ";" (consumed) or "}" (left) at the current depth.
func (p *parser) syncStmt() {
	depth := 0
	for tok := p.token(0); tok.Kind != lex.EOF; tok = p.token(0) {
		if tok.Kind == lex.Punct {
			switch tok.Text {
			case "(", "[", "{":
				depth++
			case ")", "]":
				depth = max(depth-1, 0)
			case "}":
				if depth == 0 {
					return
				}
				depth--
			case ";":
				if depth == 0 {
					p.next()
					return
				}
			}
		}
		p.next()
	}
}

// S9: a simple statement ends with ";".
func (p *parser) semi() {
	if !p.eat(";") {
		p.mismatch("\";\"")
		p.syncStmt()
	}
}

// A block of a scoped construct; its absence is SYN.0008.
func (p *parser) scopedBlock() *Block {
	if !p.at("{") {
		p.scopedMismatch("a block")
		return nil
	}
	return p.block()
}

// SYN.0008
func (p *parser) scopedMismatch(want string) {
	tok := p.token(0)
	p.errorf("SYN.0008", tok.Span, "split or spawn statement lacks %s, found %q", want, tok.Text)
}

func (p *parser) scopedWant(text string) bool {
	if p.eat(text) {
		return true
	}
	p.scopedMismatch("\"" + text + "\"")
	return false
}

// A binding is an identifier or "_"; a reserved word is SYN.0002 and
// anything else is reported under code. F8
func (p *parser) binding(code string) *Ident {
	tok := p.token(0)
	switch tok.Kind {
	case lex.Underscore:
		p.next()
		return &Ident{Name: tok.Text, Sp: tok.Span}
	case lex.Ident, lex.Keyword:
		return p.declName()
	}
	if code == "SYN.0008" {
		p.scopedMismatch("a binding")
	} else {
		p.mismatch("a binding")
	}
	return nil
}

// S8, S9, S12, S35, Y12, Y13
func (p *parser) stmt() Stmt {
	tok := p.token(0)
	switch {
	case tok.Kind == lex.Keyword:
		switch tok.Text {
		case "let", "var":
			return p.local()
		case "return":
			return p.returnStmt()
		case "break":
			p.next()
			p.semi()
			return &BreakStmt{Sp: tok.Span}
		case "continue":
			p.next()
			p.semi()
			return &ContinueStmt{Sp: tok.Span}
		case "if":
			return p.ifStmt()
		case "while":
			return p.whileStmt()
		case "for":
			return p.forStmt()
		case "match":
			return p.matchStmt()
		}
	case tok.Kind == lex.Ident && tok.Text == "split_write" && p.token(1).Text == "(":
		return p.splitStmt()
	case tok.Kind == lex.Ident && tok.Text == "thread" && p.token(1).Text == "::" &&
		p.token(2).Text == "spawn" && p.token(3).Text == "(":
		return p.spawnStmt()
	case tok.Kind == lex.Underscore && p.token(1).Text == "=":
		return p.discard()
	}
	return p.simpleStmt()
}

func (p *parser) local() Stmt {
	start := p.token(0).Span
	s := &LetStmt{Var: p.next().Text == "var"}
	if s.Name = p.declName(); s.Name == nil {
		return nil
	}
	if p.eat(":") {
		if s.Type = p.typ(); s.Type == nil {
			return nil
		}
	}
	if !p.want("=") {
		return nil
	}
	if s.Value = p.expr(); s.Value == nil {
		return nil
	}
	p.semi()
	s.Sp = p.span(start)
	return s
}

func (p *parser) returnStmt() Stmt {
	start := p.next().Span
	s := &ReturnStmt{}
	if !p.at(";") {
		if s.Value = p.expr(); s.Value == nil {
			return nil
		}
	}
	p.semi()
	s.Sp = p.span(start)
	return s
}

func (p *parser) discard() Stmt {
	start := p.next().Span // "_"
	p.next()               // "="
	s := &DiscardStmt{Value: p.expr()}
	if s.Value == nil {
		return nil
	}
	p.semi()
	s.Sp = p.span(start)
	return s
}

func isAssignOp(op string) bool {
	switch op {
	case "=", "+=", "-=", "*=", "/=", "%=", "<<=", ">>=", "&=", "^=", "|=":
		return true
	}
	return false
}

// Y13: the expression before the operator must have the form of a place.
func (p *parser) simpleStmt() Stmt {
	start := p.token(0).Span
	x := p.expr()
	if x == nil {
		return nil
	}
	if op := p.token(0); op.Kind == lex.Punct && isAssignOp(op.Text) {
		if !isPlace(x) {
			p.errorf("SYN.0006", p.span(start), "assignment destination is not a place")
		}
		p.next()
		value := p.expr()
		if value == nil {
			return nil
		}
		p.semi()
		return &AssignStmt{Op: op.Text, Target: x, Value: value, Sp: p.span(start)}
	}
	p.semi()
	return &ExprStmt{X: x, Sp: p.span(start)}
}

// S13
func (p *parser) ifStmt() Stmt {
	start := p.next().Span
	s := &IfStmt{Cond: p.expr()}
	if s.Cond == nil {
		return nil
	}
	if s.Then = p.block(); s.Then == nil {
		return nil
	}
	if p.eat("else") {
		var other Stmt
		if p.at("if") {
			other = p.ifStmt()
		} else if b := p.block(); b != nil {
			other = b
		}
		if other == nil {
			return nil
		}
		s.Else = other
	}
	s.Sp = p.span(start)
	return s
}

func (p *parser) whileStmt() Stmt {
	start := p.next().Span
	s := &WhileStmt{Cond: p.expr()}
	if s.Cond == nil {
		return nil
	}
	if s.Body = p.block(); s.Body == nil {
		return nil
	}
	s.Sp = p.span(start)
	return s
}

func (p *parser) forStmt() Stmt {
	start := p.next().Span
	s := &ForStmt{}
	if s.Binding = p.binding("SYN.0001"); s.Binding == nil || !p.want("in") {
		return nil
	}
	if s.Iter = p.expr(); s.Iter == nil {
		return nil
	}
	if p.eat("..") {
		if s.End = p.expr(); s.End == nil {
			return nil
		}
	}
	if s.Body = p.block(); s.Body == nil {
		return nil
	}
	s.Sp = p.span(start)
	return s
}

func (p *parser) matchStmt() Stmt {
	start := p.next().Span
	s := &MatchStmt{Subject: p.expr()}
	if s.Subject == nil || !p.want("{") {
		return nil
	}
	var ok bool
	if s.Arms, ok = readList(p, "}", true, p.stmtArm); !ok {
		return nil
	}
	p.next() // "}"
	s.Sp = p.span(start)
	return s
}

func (p *parser) stmtArm() *StmtArm {
	start := p.token(0).Span
	pats := p.patterns()
	if pats == nil || !p.expect("=>") {
		return nil
	}
	body := p.block()
	if body == nil {
		return nil
	}
	return &StmtArm{Pats: pats, Body: body, Sp: p.span(start)}
}

// S35, F8
func (p *parser) splitStmt() Stmt {
	start := p.next().Span // "split_write"
	p.next()               // "("
	s := &SplitStmt{}
	if !p.want("write") {
		return nil
	}
	operand := p.token(0).Span
	if s.Place = p.expr(); s.Place == nil {
		return nil
	}
	if !isPlace(s.Place) {
		p.errorf("SYN.0006", p.span(operand), "write operand is not a place")
	}
	if !p.want(",") {
		return nil
	}
	if s.Index = p.expr(); s.Index == nil {
		return nil
	}
	p.eat(",")
	if !p.want(")") || !p.scopedWant("as") {
		return nil
	}
	if s.A = p.binding("SYN.0008"); s.A == nil || !p.scopedWant(",") {
		return nil
	}
	if s.B = p.binding("SYN.0008"); s.B == nil {
		return nil
	}
	if s.Body = p.scopedBlock(); s.Body == nil || !p.scopedWant("else") {
		return nil
	}
	if s.Else = p.scopedBlock(); s.Else == nil {
		return nil
	}
	s.Sp = p.span(start)
	return s
}

// S35, F8
func (p *parser) spawnStmt() Stmt {
	start := p.next().Span // "thread"
	p.next()               // "::"
	p.next()               // "spawn"
	p.next()               // "("
	s := &SpawnStmt{}
	if s.Scope = p.expr(); s.Scope == nil || !p.want(",") {
		return nil
	}
	if s.Fn = p.path(); s.Fn == nil || !p.want("(") {
		return nil
	}
	var ok bool
	if s.Args, ok = readList(p, ")", true, p.arg); !ok {
		return nil
	}
	p.next() // ")"
	p.eat(",")
	if !p.want(")") || !p.scopedWant("as") {
		return nil
	}
	if s.Handle = p.binding("SYN.0008"); s.Handle == nil {
		return nil
	}
	if s.Body = p.scopedBlock(); s.Body == nil || !p.scopedWant("else") || !p.scopedWant("(") {
		return nil
	}
	if s.ErrBind = p.binding("SYN.0008"); s.ErrBind == nil || !p.scopedWant(")") {
		return nil
	}
	if s.Else = p.scopedBlock(); s.Else == nil {
		return nil
	}
	s.Sp = p.span(start)
	return s
}
