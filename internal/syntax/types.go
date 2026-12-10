package syntax

import (
	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
)

// ParseType parses one type and requires the end of the input.
func ParseType(f *source.File, toks []lex.Token) (Type, []diag.Occurrence) {
	p := newParser(f, toks)
	t := p.typ()
	p.requireEOF()
	return t, p.diags
}

// Y8–Y11: construct the type and bind an origin to its preceding data type.
func (p *parser) typ() Type {
	start := p.token(0).Span
	switch p.token(0).Text {
	case "fn", "@", "extern":
		return p.functionType()
	case "(":
		p.next()
		if !p.expect(")") {
			return nil
		}
		from := p.origin()
		return &UnitType{From: from, Sp: p.span(start)}
	case "[":
		p.next()
		elem := p.typ()
		if !p.expect(";") {
			return nil
		}
		length := p.expr()
		if !p.expect("]") {
			return nil
		}
		from := p.origin()
		return &ArrayType{Elem: elem, Len: length, From: from, Sp: p.span(start)}
	}

	path := p.path()
	if path == nil {
		return nil
	}
	named := &NamedType{Path: path, Sp: path.Sp}
	if p.eat("<") {
		args, close, ok := p.typeArgs()
		if !ok {
			return nil
		}
		named.Args = args
		named.Sp = through(start, close)
	}
	if named.From = p.origin(); named.From != nil {
		named.Sp = through(start, named.From.Sp)
	}
	return named
}

// Y9
func (p *parser) origin() *Origin {
	start := p.token(0).Span
	if !p.eat("from") {
		return nil
	}
	if p.eat("static") {
		return &Origin{Static: true, Sp: p.span(start)}
	}
	name := p.ident()
	if name == nil {
		return nil
	}
	return &Origin{Name: name, Sp: p.span(start)}
}

func (p *parser) typeArgs() ([]Type, source.Span, bool) {
	args, ok := readList(p, ">", false, p.typ)
	if !ok {
		return args, source.Span{}, false
	}
	return args, p.typeCloser(), true
}

func isTypeCloser(text string) bool {
	switch text {
	case ">", ">>", ">=", ">>=":
		return true
	}
	return false
}

// Y17: the remainder is itself one punctuation token at its original offset.
func (p *parser) typeCloser() source.Span {
	tok := p.token(0)
	if tok.Text == ">" {
		return p.next().Span
	}
	remainder := &p.toks[p.pos]
	remainder.Text = tok.Text[1:]
	remainder.Span.Start++
	tok.Span.End = remainder.Span.Start
	return tok.Span
}

// Y10, Y11, Y20
func (p *parser) functionType() Type {
	start := p.token(0).Span
	kind := PlainFn
	switch {
	case p.eat("@"):
		kind = NoallocFn
		if !p.expect("noalloc") {
			return nil
		}
	case p.eat("extern"):
		kind = ExternCFn
		if !p.expect("(") || !p.expect("C") || !p.expect(")") {
			return nil
		}
	}

	if !p.expect("fn") || !p.expect("(") {
		return nil
	}
	params, ok := readList(p, ")", true, p.typeParam)
	if !ok {
		return nil
	}
	p.next() // ")"
	fn := &FnType{Kind: kind, Params: params, Sp: p.span(start)}
	if p.eat("->") {
		fn.Result = p.typ()
		if fn.Result != nil {
			fn.Sp = through(start, typeSpan(fn.Result))
		}
	}
	return fn
}

func (p *parser) typeParam() *TypeParam {
	start := p.token(0).Span
	var name *Ident
	if p.token(0).Kind == lex.Ident && p.token(1).Text == ":" {
		name = p.ident()
		p.next()
	}
	mode := NoMode
	switch {
	case p.eat("read"):
		mode = Read
	case p.eat("write"):
		mode = Write
	}
	typ := p.typ()
	if typ == nil {
		return nil
	}
	return &TypeParam{Name: name, Mode: mode, Type: typ, Sp: through(start, typeSpan(typ))}
}

func typeSpan(typ Type) source.Span {
	switch typ := typ.(type) {
	case *NamedType:
		return typ.Sp
	case *UnitType:
		return typ.Sp
	case *ArrayType:
		return typ.Sp
	case *FnType:
		return typ.Sp
	}
	panic("unexpected type node")
}
