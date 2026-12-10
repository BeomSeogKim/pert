package policy

import (
	"fmt"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// Parse reads the policy file f. It returns the tree (nil when the schema
// line is missing, malformed or unsupported) and the diagnostics in
// increasing offset order.
func Parse(f *source.File) (*File, []diag.Occurrence) {
	tokens, ds := lex.Lex(f)
	p := parser{tokens: tokens[:0], diags: ds}
	for _, tok := range tokens {
		if tok.Kind != lex.Doc {
			p.tokens = append(p.tokens, tok)
		}
	}

	var tree *File
	if schema := p.schema(); schema != nil {
		tree = &File{Schema: schema, Sp: source.Span{File: f, End: len(f.Bytes)}}
		for p.token(0).Kind != lex.EOF {
			item := p.item()
			if p.failed {
				p.recoverItem()
			} else {
				tree.Items = append(tree.Items, item)
			}
		}
	}

	sort.SliceStable(p.diags, func(i, j int) bool {
		return p.diags[i].Span.(diag.Span).Start < p.diags[j].Span.(diag.Span).Start
	})
	return tree, p.diags
}

type parser struct {
	tokens []lex.Token
	pos    int
	diags  []diag.Occurrence
	failed bool // Stop consuming tokens after the first error in an item.
	inSite bool
}

func (p *parser) token(ahead int) lex.Token {
	return p.tokens[min(p.pos+ahead, len(p.tokens)-1)]
}

func (p *parser) eat(text string) bool {
	if p.failed || p.token(0).Text != text {
		return false
	}
	p.pos++
	return true
}

func (p *parser) expect(text string) {
	if !p.eat(text) {
		p.unexpected(fmt.Sprintf("%q", text))
	}
}

func (p *parser) unexpected(want string) {
	if p.failed {
		return
	}
	p.failed = true
	tok := p.token(0)
	found := "end of file"
	if tok.Kind != lex.EOF {
		found = fmt.Sprintf("%q", tok.Text)
	}
	code := "RULE.0012"
	if p.inSite {
		code = "RULE.0010"
	}
	p.diags = append(p.diags, diag.At(code, diag.Error, tok.Span,
		fmt.Sprintf("Expected %s, found %s.", want, found)))
}

func (p *parser) recoverItem() {
	p.failed = false
	for p.token(0).Kind != lex.EOF && !p.eat(";") {
		p.pos++
	}
}

func (p *parser) span(first lex.Token) source.Span {
	sp := first.Span
	sp.End = p.tokens[p.pos-1].Span.End
	return sp
}

// P2, Y25
func (p *parser) schema() *syntax.Lit {
	p.expect("schema")
	tok := p.token(0)
	major, minor, _ := strings.Cut(tok.Text, ".")
	if tok.Kind != lex.Float || !decimalDigits(major) || !decimalDigits(minor) {
		p.unexpected("a schema version spelled MAJOR.MINOR")
		return nil
	}
	version := p.literal(lex.Float, "float")
	p.expect(";")
	if p.failed {
		return nil
	}
	if strings.TrimLeft(major, "0") != "1" || strings.TrimLeft(minor, "0") != "" {
		p.diags = append(p.diags, diag.At("RULE.0011", diag.Error, tok.Span,
			fmt.Sprintf("Unsupported policy schema %q.", tok.Text)))
		return nil
	}
	return version
}

func decimalDigits(text string) bool {
	if text == "" {
		return false
	}
	for i := range len(text) {
		if text[i] < '0' || text[i] > '9' {
			return false
		}
	}
	return true
}

// P3, P17
func (p *parser) item() Item {
	start := p.token(0)
	switch {
	case p.eat("select"):
		n := &Selector{ID: p.ident()}
		p.expect("=")
		n.Relation = p.ident()
		if p.eat("where") {
			n.Where = p.pred()
		}
		n.Optional = p.eat("optional")
		p.expect(";")
		n.Sp = p.span(start)
		return n
	case p.eat("rule"):
		n := &Rule{ID: p.ident(), Exemptible: p.eat("exemptible")}
		p.expect("every")
		n.Every = p.ident()
		p.expect("must")
		n.Must = p.pred()
		p.expect("because")
		n.Because = p.literal(lex.Text, "text")
		if p.eat("repair") {
			n.Repair = p.literal(lex.Text, "text")
		}
		p.expect(";")
		n.Sp = p.span(start)
		return n
	case p.eat("exempt"):
		n := &Exemption{Rule: p.path()}
		p.expect("at")
		if !p.failed {
			p.inSite = true
			n.Site = p.site()
			p.inSite = false
		}
		p.expect("because")
		n.Because = p.literal(lex.Text, "text")
		p.expect(";")
		n.Sp = p.span(start)
		return n
	default:
		p.unexpected(`"select", "rule" or "exempt"`)
		return nil
	}
}

// P17, J32
func (p *parser) site() *Site {
	start := p.token(0)
	n := &Site{Head: start.Text}
	switch n.Head {
	case "import", "call", "param", "trust", "contract", "decl", "module":
		p.pos++
	default:
		p.unexpected("an exemption site head")
		return nil
	}
	n.Owner = p.path()
	switch n.Head {
	case "import", "call":
		p.expect("->")
		if n.Head == "call" && p.token(1).Text != "::" && p.eat("unknown") {
			n.ToUnknown = true
		} else {
			n.To = p.path()
		}
	case "param":
		if !decimalDigits(p.token(0).Text) {
			p.unexpected("a decimal parameter index")
		}
		n.Index = p.literal(lex.Int, "int")
	case "trust":
		n.Kind = p.ident()
		if p.eat("{") {
			n.HasAuth = true
			if !p.eat("}") {
				n.Authority = append(n.Authority, p.ident())
				for p.eat(",") {
					n.Authority = append(n.Authority, p.ident())
				}
				p.expect("}")
			}
		}
	}
	n.Sp = p.span(start)
	switch p.token(0).Text {
	case "because", ";", "": // A complete site may lack the outer because clause.
	default:
		p.unexpected(`the end of the exemption site before "because"`)
	}
	return n
}

// Y25
func isWord(tok lex.Token) bool {
	return tok.Kind == lex.Ident || tok.Kind == lex.Keyword
}

func (p *parser) ident() *syntax.Ident {
	tok := p.token(0)
	if !isWord(tok) {
		p.unexpected("an identifier")
	}
	if p.failed {
		return nil
	}
	p.pos++
	return &syntax.Ident{Name: tok.Text, Sp: tok.Span}
}

func (p *parser) path() *syntax.Path {
	start := p.token(0)
	segs := []*syntax.Ident{p.ident()}
	for p.eat("::") {
		segs = append(segs, p.ident())
	}
	if p.failed {
		return nil
	}
	return &syntax.Path{Segs: segs, Sp: p.span(start)}
}

func (p *parser) literal(kind lex.Kind, name string) *syntax.Lit {
	tok := p.token(0)
	if tok.Kind != kind {
		p.unexpected("a " + name + " literal")
	}
	if p.failed {
		return nil
	}
	p.pos++
	return &syntax.Lit{Kind: name, Text: tok.Text, Sp: tok.Span}
}
