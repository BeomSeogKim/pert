package syntax

import (
	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
)

// Parse parses a whole file: { declaration } EOF.
func Parse(f *source.File, toks []lex.Token) (*File, []diag.Occurrence) {
	p := newParser(f, toks)
	file := &File{}
	for p.token(0).Kind != lex.EOF {
		start := p.pos
		if d := p.decl(); d != nil {
			file.Decls = append(file.Decls, d)
			continue
		}
		if p.pos == start {
			p.next()
		}
		p.syncDecl()
	}
	eof := p.token(0).Span
	file.Sp = eof
	if first := p.toks[0]; first.Kind != lex.EOF {
		file.Sp = through(first.Span, p.toks[len(p.toks)-2].Span)
	}
	return file, p.diags
}

// Report a mismatch without skipping tokens; the caller recovers.
// SYN.0001
func (p *parser) mismatch(want string) {
	tok := p.token(0)
	if tok.Kind == lex.EOF {
		p.errorf("SYN.0001", tok.Span, "expected %s, found end of file", want)
	} else {
		p.errorf("SYN.0001", tok.Span, "expected %s, found %q", want, tok.Text)
	}
}

// Consume text or report a mismatch, without skipping tokens.
func (p *parser) want(text string) bool {
	if p.eat(text) {
		return true
	}
	p.mismatch("\"" + text + "\"")
	return false
}

// A declaration or binding name: a reserved word or a bare "_" is SYN.0002.
// S7, S8, S2
func (p *parser) declName() *Ident {
	tok := p.token(0)
	if tok.Kind == lex.Keyword || tok.Kind == lex.Underscore {
		p.errorf("SYN.0002", tok.Span, "%q cannot be used as a name", tok.Text)
		p.next()
		return &Ident{Name: tok.Text, Sp: tok.Span}
	}
	return p.ident()
}

func isDeclStart(tok lex.Token) bool {
	switch tok.Text {
	case "@", "import", "pub", "fn", "extern", "struct", "enum", "const":
		return tok.Kind == lex.Punct || tok.Kind == lex.Keyword
	}
	return false
}

// Skip to the next token that can start a declaration at brace depth 0.
func (p *parser) syncDecl() {
	depth := 0
	for tok := p.token(0); tok.Kind != lex.EOF; tok = p.token(0) {
		switch {
		case tok.Text == "{" && tok.Kind == lex.Punct:
			depth++
		case tok.Text == "}" && tok.Kind == lex.Punct:
			depth = max(depth-1, 0)
		case depth == 0 && isDeclStart(tok):
			return
		}
		p.next()
	}
}

// Y7: attributes are syntax only here; their signatures are checked later.
func (p *parser) attrs() []*Attr {
	var list []*Attr
	for p.at("@") {
		a := p.attr()
		if a == nil {
			return list
		}
		list = append(list, a)
	}
	return list
}

func (p *parser) attr() *Attr {
	start := p.next().Span // "@"
	name := p.ident()
	if name == nil {
		return nil
	}
	a := &Attr{Name: name}
	if p.eat("(") {
		a.HasArgs = true
		var ok bool
		if a.Args, ok = readList(p, ")", true, p.attrArg); !ok {
			return nil
		}
		p.next() // ")"
	}
	a.Sp = p.span(start)
	return a
}

func (p *parser) attrArg() *AttrArg {
	start := p.token(0).Span
	arg := &AttrArg{}
	if p.token(0).Kind == lex.Ident && p.token(1).Text == "=" {
		arg.Key = p.ident()
		p.next() // "="
	}
	if lit := literal(p.token(0)); lit != nil {
		p.next()
		arg.Value = lit
	} else if path := p.path(); path != nil {
		arg.Value = &PathExpr{Path: path, Sp: path.Sp}
	} else {
		return nil
	}
	arg.Sp = p.span(start)
	return arg
}

// S7: the declaration forms; a failed declaration returns nil.
func (p *parser) decl() Decl {
	start := p.token(0).Span
	before := len(p.diags)
	attrs := p.attrs()
	if len(p.diags) != before {
		return nil
	}

	if p.at("import") {
		if d := p.importDecl(start, attrs); d != nil {
			return d
		}
		return nil
	}
	vis := p.visibility()
	if vis < 0 {
		return nil
	}
	switch p.token(0).Text {
	case "fn":
		if d := p.fnDecl(start, attrs, vis); d != nil {
			return d
		}
	case "extern":
		if d := p.externDecl(start, attrs, vis); d != nil {
			return d
		}
	case "struct":
		if d := p.structDecl(start, attrs, vis); d != nil {
			return d
		}
	case "enum":
		if d := p.enumDecl(start, attrs, vis); d != nil {
			return d
		}
	case "const":
		if d := p.constDecl(start, attrs, vis); d != nil {
			return d
		}
	default:
		p.mismatch("a declaration")
	}
	return nil
}

// visibility returns -1 after a mismatch.
func (p *parser) visibility() Vis {
	if !p.eat("pub") {
		return Private
	}
	if !p.eat("(") {
		return Pub
	}
	if !p.want("package") || !p.want(")") {
		return -1
	}
	return PubPackage
}

// S21 imports take a qualified path.
func (p *parser) importDecl(start source.Span, attrs []*Attr) *ImportDecl {
	p.next() // "import"
	path := p.path()
	if path == nil {
		return nil
	}
	if len(path.Segs) < 2 {
		p.mismatch("\"::\"")
		return nil
	}
	d := &ImportDecl{Attrs: attrs, Path: path}
	if p.eat("as") {
		if d.Alias = p.declName(); d.Alias == nil {
			return nil
		}
	}
	if !p.want(";") {
		return nil
	}
	d.Sp = p.span(start)
	return d
}

func (p *parser) fnDecl(start source.Span, attrs []*Attr, vis Vis) *FnDecl {
	p.next() // "fn"
	d := &FnDecl{Attrs: attrs, Vis: vis}
	if d.Name = p.declName(); d.Name == nil {
		return nil
	}
	var ok bool
	if d.Params, ok = p.params(); !ok {
		return nil
	}
	if p.eat("->") {
		if d.Result = p.typ(); d.Result == nil {
			return nil
		}
	}
	if d.Body = p.block(); d.Body == nil {
		return nil
	}
	d.Sp = p.span(start)
	return d
}

// A13
func (p *parser) externDecl(start source.Span, attrs []*Attr, vis Vis) *ExternDecl {
	p.next() // "extern"
	if !p.want("(") {
		return nil
	}
	d := &ExternDecl{Attrs: attrs, Vis: vis}
	if p.token(0).Text != "C" || p.token(0).Kind != lex.Ident {
		p.mismatch("\"C\"")
		return nil
	}
	d.ABI = p.ident()
	if !p.want(",") {
		return nil
	}
	tok := p.token(0)
	if d.Lib = literal(tok); d.Lib == nil || d.Lib.Kind != "text" {
		p.mismatch("a text literal")
		return nil
	}
	p.next()
	p.eat(",")
	if !p.want(")") || !p.want("fn") {
		return nil
	}
	if d.Name = p.declName(); d.Name == nil {
		return nil
	}
	var ok bool
	if d.Params, ok = p.params(); !ok {
		return nil
	}
	if p.eat("->") {
		if d.Result = p.typ(); d.Result == nil {
			return nil
		}
	}
	if !p.want(";") {
		return nil
	}
	d.Sp = p.span(start)
	return d
}

func (p *parser) params() ([]*Param, bool) {
	if !p.want("(") {
		return nil, false
	}
	params, ok := readList(p, ")", true, p.param)
	if !ok {
		return nil, false
	}
	p.next() // ")"
	return params, true
}

func (p *parser) param() *Param {
	start := p.token(0).Span
	name := p.declName()
	if name == nil || !p.expect(":") {
		return nil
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
	return &Param{Name: name, Mode: mode, Type: typ, Sp: p.span(start)}
}

func (p *parser) structDecl(start source.Span, attrs []*Attr, vis Vis) *StructDecl {
	p.next() // "struct"
	d := &StructDecl{Attrs: attrs, Vis: vis}
	if d.Name = p.declName(); d.Name == nil || !p.want("{") {
		return nil
	}
	var ok bool
	if d.Fields, ok = readList(p, "}", true, p.field); !ok {
		return nil
	}
	p.next() // "}"
	d.Sp = p.span(start)
	return d
}

func (p *parser) field() *Field {
	start := p.token(0).Span
	vis := p.visibility()
	if vis < 0 {
		return nil
	}
	name := p.declName()
	if name == nil || !p.expect(":") {
		return nil
	}
	typ := p.typ()
	if typ == nil {
		return nil
	}
	return &Field{Vis: vis, Name: name, Type: typ, Sp: p.span(start)}
}

func (p *parser) enumDecl(start source.Span, attrs []*Attr, vis Vis) *EnumDecl {
	p.next() // "enum"
	d := &EnumDecl{Attrs: attrs, Vis: vis}
	if d.Name = p.declName(); d.Name == nil || !p.want("{") {
		return nil
	}
	var ok bool
	if d.Variants, ok = readList(p, "}", true, p.variant); !ok {
		return nil
	}
	p.next() // "}"
	d.Sp = p.span(start)
	return d
}

func (p *parser) variant() *Variant {
	start := p.token(0).Span
	v := &Variant{}
	if v.Name = p.declName(); v.Name == nil {
		return nil
	}
	switch {
	case p.eat("("):
		var ok bool
		if v.Payload, ok = readList(p, ")", false, p.typ); !ok {
			return nil
		}
		p.next() // ")"
	case p.eat("="):
		if v.Discr = p.expr(); v.Discr == nil {
			return nil
		}
	}
	v.Sp = p.span(start)
	return v
}

func (p *parser) constDecl(start source.Span, attrs []*Attr, vis Vis) *ConstDecl {
	p.next() // "const"
	d := &ConstDecl{Attrs: attrs, Vis: vis}
	if d.Name = p.declName(); d.Name == nil || !p.want(":") {
		return nil
	}
	if d.Type = p.typ(); d.Type == nil || !p.want("=") {
		return nil
	}
	if d.Value = p.expr(); d.Value == nil || !p.want(";") {
		return nil
	}
	d.Sp = p.span(start)
	return d
}
