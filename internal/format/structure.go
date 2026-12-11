package format

import (
	"reflect"

	"pert/internal/source"
	"pert/internal/syntax"
)

// Collect the layouts that depend on the parsed role of a token. Walking the
// AST fields keeps token-preserving forms (such as a path or a literal) out
// of the layout logic, just as the syntax dump walks the same tree.
func walk(node, parent any, visit func(any, any)) {
	v := reflect.ValueOf(node)
	if v.IsNil() {
		return
	}
	visit(node, parent)
	v = v.Elem()
	for i := range v.NumField() {
		field := v.Field(i)
		switch field.Kind() {
		case reflect.Pointer, reflect.Interface:
			if !field.IsNil() {
				walk(field.Interface(), node, visit)
			}
		case reflect.Slice:
			for j := range field.Len() {
				walk(field.Index(j).Interface(), node, visit)
			}
		}
	}
}

func spanOf(node any) source.Span {
	return reflect.ValueOf(node).Elem().FieldByName("Sp").Interface().(source.Span)
}

func (p *layout) structure(tree *syntax.File, lines sourceLines) {
	// M10, M11, M23: declaration spans include attributes but exclude docs.
	for i, decl := range tree.Decls {
		start := p.start(spanOf(decl))
		p.owners = append(p.owners, [2]int{start, p.end(spanOf(decl))})
		p.docTarget[start] = true
		if i != 0 {
			_, prevImport := tree.Decls[i-1].(*syntax.ImportDecl)
			_, currImport := decl.(*syntax.ImportDecl)
			p.gaps[start].lines = 2
			if prevImport && currImport {
				p.gaps[start].lines = 1
			}
		}
	}

	flatBraces := make(map[int]bool)
	blocks := make(map[int]bool)
	walk(tree, nil, func(node, parent any) {
		switch n := node.(type) {
		case *syntax.Attr:
			next := p.end(n.Sp) + 1
			p.gaps[next].lines = 1
			p.docTarget[next] = true
		case *syntax.FnDecl:
			p.result(p.start(n.Sp), n.Attrs, n.Result)
		case *syntax.ExternDecl:
			p.result(p.start(n.Sp), n.Attrs, n.Result)
		case *syntax.FnType:
			p.result(p.start(n.Sp), nil, n.Result)
		case *syntax.NamedType:
			p.origin(n.Sp, n.From)
		case *syntax.UnitType:
			p.origin(n.Sp, n.From)
		case *syntax.ArrayType:
			p.origin(n.Sp, n.From)
		case *syntax.StructDecl:
			keepBlanks(p, lines, n.Fields)
		case *syntax.EnumDecl:
			keepBlanks(p, lines, n.Variants)
		case *syntax.Block:
			blocks[p.start(n.Sp)] = true
			keepBlanks(p, lines, n.Stmts)
			for _, stmt := range n.Stmts {
				p.owners = append(p.owners, [2]int{p.start(spanOf(stmt)), p.end(spanOf(stmt))})
			}
			for _, stmt := range n.Stmts[min(1, len(n.Stmts)):] {
				gap := &p.gaps[p.start(spanOf(stmt))]
				gap.lines = max(1, gap.lines)
			}
		case *syntax.MatchStmt:
			keepBlanks(p, lines, n.Arms)
		case *syntax.MatchExpr:
			flatBraces[p.tokens[p.end(n.Sp)].pair] = true
			keepBlanks(p, lines, n.Arms)
		case *syntax.IfExpr:
			flatBraces[p.start(spanOf(n.Then))-1] = true
			if _, chain := n.Else.(*syntax.IfExpr); !chain || p.tokens[p.start(spanOf(n.Else))-1].Text == "{" {
				flatBraces[p.start(spanOf(n.Else))-1] = true
			}
		case *syntax.StmtArm:
			p.patterns(n.Pats)
		case *syntax.ValueArm:
			p.patterns(n.Pats)
			value := p.start(spanOf(n.Value))
			p.continuation(p.start(n.Sp), p.end(n.Sp), value)
		case *syntax.UnaryExpr:
			p.tokens[p.start(n.Sp)].prefix = true
		case *syntax.LitPat:
			if n.Neg {
				p.tokens[p.start(n.Sp)].prefix = true
			}
		case *syntax.BinaryExpr:
			if outer, ok := parent.(*syntax.BinaryExpr); !ok || outer.X != n || precedence(outer.Op) != precedence(n.Op) {
				p.binary(n)
			}
		case *syntax.CallExpr, *syntax.IndexExpr, *syntax.SelectExpr, *syntax.TryExpr:
			if receiver(parent) != node {
				p.postfix(n)
			}
		case *syntax.SplitStmt:
			p.continuation(p.start(n.Sp), p.end(n.B.Sp), p.start(n.A.Sp)-1)
		case *syntax.SpawnStmt:
			p.continuation(p.start(n.Sp), p.end(n.Handle.Sp), p.start(n.Handle.Sp)-1)
		}
	})
	p.delimiters(flatBraces, blocks)
}

// M2, M9–M12, M14, M17: ordinary pairs supply layout to their direct
// separators. Child pairs are skipped so their own groups control their gaps.
func (p *layout) delimiters(flatBraces, blocks map[int]bool) {
	for open, t := range p.tokens {
		close := t.pair
		if close <= open+1 {
			continue
		}
		if p.tokens[close-1].Text == "," {
			p.tokens[close-1].erase = true
		}
		prev := ""
		if open > 0 {
			prev = p.tokens[open-1].Text
		}
		switch {
		case t.Text == "(" && (prev == "pub" || prev == "else" || prev == "extern" && close == open+2):
			continue
		case t.Text == "[" && p.tokens[open+1].Text == "..":
			continue
		}
		p.nest(open+1, close)
		if t.Text == "{" && !flatBraces[open] {
			p.gaps[open+1].lines = 1
			p.gaps[close].lines = 1
			if blocks[open] {
				continue
			}
			for i := open + 1; i < close; i++ {
				if p.tokens[i].Text == "," && !p.tokens[i].erase {
					p.gaps[i+1].lines = max(1, p.gaps[i+1].lines)
				}
				if p.tokens[i].pair > i {
					i = p.tokens[i].pair
				}
			}
			continue
		}
		g := p.group(open, close)
		p.soft(g, open+1, t.Text == "{")
		p.soft(g, close, t.Text == "{")
		for i := open + 1; i < close; i++ {
			if (p.tokens[i].Text == "," || p.tokens[i].Text == ";") && !p.tokens[i].erase {
				p.soft(g, i+1, true)
			}
			if p.tokens[i].pair > i {
				i = p.tokens[i].pair
			}
		}
	}
}

// M10: the source contributes only the presence of an empty line between
// siblings. Record it at the next sibling's start, after its separator.
func keepBlanks[T any](p *layout, lines sourceLines, items []T) {
	for i := 1; i < len(items); i++ {
		left, right := spanOf(items[i-1]), spanOf(items[i])
		if lines.blankBetween(left.End-1, right.Start) {
			p.gaps[p.start(right)].lines = 2
		}
	}
}

// M13: the signature and the result form a group distinct from its body
// and its parameter list. Only a complete unannotated unit result is erased.
func (p *layout) result(start int, attrs []*syntax.Attr, result syntax.Type) {
	if result == nil {
		return
	}
	if len(attrs) != 0 {
		start = p.end(attrs[len(attrs)-1].Sp) + 1
	}
	sp := spanOf(result)
	arrow, end := p.start(sp)-1, p.end(sp)
	if unit, ok := result.(*syntax.UnitType); ok && unit.From == nil {
		for i := arrow; i <= end; i++ {
			p.tokens[i].erase = true
		}
		return
	}
	p.continuation(start, end, arrow)
}

func (p *layout) origin(sp source.Span, origin *syntax.Origin) {
	if origin != nil {
		p.continuation(p.start(sp), p.end(sp), p.start(origin.Sp))
	}
}

// M15, Y16: flatten the left spine only while its precedence is the same.
func (p *layout) binary(n *syntax.BinaryExpr) {
	g := p.group(p.start(n.Sp), p.end(n.Sp))
	end := p.end(n.Sp)
	first := end
	prec := precedence(n.Op)
	for n != nil && precedence(n.Op) == prec {
		first = p.end(spanOf(n.X)) + 1
		p.soft(g, first, true)
		n, _ = n.X.(*syntax.BinaryExpr)
	}
	p.nest(first, end+1)
}

func precedence(op string) int {
	switch op {
	case "||":
		return 1
	case "&&":
		return 2
	case "==", "!=", "<", "<=", ">", ">=":
		return 3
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

// M16, M17: the first call or index attaches to the primary or field. A
// retry suffix does not use up that slot and never starts a chunk.
func (p *layout) postfix(node any) {
	var suffixes []any
	for n := node; receiver(n) != nil; n = receiver(n) {
		suffixes = append(suffixes, n)
	}
	var breaks []int
	attached := false
	for i := len(suffixes) - 1; i >= 0; i-- {
		n := suffixes[i]
		start := p.end(spanOf(receiver(n))) + 1
		switch n.(type) {
		case *syntax.SelectExpr:
			breaks = append(breaks, start)
			attached = false
		case *syntax.CallExpr, *syntax.IndexExpr:
			if attached {
				breaks = append(breaks, start)
			}
			attached = true
		}
	}
	if len(breaks) != 0 {
		sp := spanOf(node)
		end := p.end(sp)
		g := p.group(p.start(sp), end)
		for _, pos := range breaks {
			p.soft(g, pos, false)
		}
		p.nest(breaks[0], end+1)
	}
}

func receiver(node any) syntax.Expr {
	switch n := node.(type) {
	case *syntax.CallExpr:
		return n.Fun
	case *syntax.IndexExpr:
		return n.X
	case *syntax.SelectExpr:
		return n.X
	case *syntax.TryExpr:
		return n.X
	}
	return nil
}

// M18: a pattern sequence fits independently of its arm value.
func (p *layout) patterns(pats []syntax.Pattern) {
	if len(pats) < 2 {
		return
	}
	end := p.end(spanOf(pats[len(pats)-1]))
	g := p.group(p.start(spanOf(pats[0])), end)
	first := p.end(spanOf(pats[0])) + 1
	for _, pat := range pats[1:] {
		p.soft(g, p.start(spanOf(pat))-1, true)
	}
	p.nest(first, end+1)
}
