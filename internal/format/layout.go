package format

import (
	"sort"
	"strings"
	"unicode/utf8"

	"pert/internal/lex"
	"pert/internal/source"
)

type gap struct {
	space    bool
	lines    int
	group    int // -1 for a fixed gap
	comments []comment
	after    int // M23 separation after the final comment
}

type group struct {
	start, end int // inclusive
	flat       bool
}

func (p *layout) group(start, end int) int {
	i := len(p.groups)
	p.groups = append(p.groups, group{start: start, end: end})
	return i
}

func (p *layout) soft(group, at int, space bool) {
	p.gaps[at].group = group
	p.gaps[at].space = space
}

func (p *layout) nest(start, end int) {
	p.indent[start]++
	p.indent[end]--
}

func (p *layout) continuation(start, end, at int) {
	p.soft(p.group(start, end), at, true)
	p.nest(at, end+1)
}

// M8, M9, M12, M20: use the flat syntax gap unless juxtaposing the two
// spellings would change lexing. The contextual join of type closers is M2.
func (p *layout) spacing() {
	left := -1
	for i, right := range p.tokens {
		if right.erase {
			continue
		}
		if left >= 0 && right.Kind != lex.EOF {
			a, g := p.tokens[left], &p.gaps[i]
			if g.group < 0 {
				g.space = flatSpace(a, right)
			}
			if !g.space && g.lines == 0 && len(g.comments) == 0 && a.Span.End != right.Span.Start && !(typeClose(a) && typeClose(right)) {
				tokens, comments, ds := lex.Scan(&source.File{Bytes: []byte(a.Text + right.Text)})
				g.space = len(ds) != 0 || len(comments) != 0 || len(tokens) != 3 ||
					tokens[0].Text != a.Text || tokens[1].Text != right.Text
			}
		}
		left = i
	}
}

func flatSpace(a, b token) bool {
	switch {
	case a.prefix:
		return a.Text == "-" && b.prefix && b.Text == "-"
	case spacedOperator(a) || spacedOperator(b):
		return true
	case b.Text == "{" || a.Text == ":" || a.Text == ",":
		return true
	case a.Kind == lex.Keyword:
		switch a.Text {
		case "if", "while", "match", "in", "return", "read", "write", "else":
			// A word and its operand, including when that operand begins
			// with an opener, a prefix operator or a function-type attribute.
			return b.Text != ";" && b.Text != "," && b.Text != "}"
		}
	}
	return b.Kind != lex.Punct && (a.Kind != lex.Punct || a.Text == ")" || a.Text == "]" || a.Text == "}" || a.Text == "?" || typeClose(a))
}

func typeClose(t token) bool {
	return t.Text == ">" && t.pair >= 0
}

func spacedOperator(t token) bool {
	if t.prefix || t.pair >= 0 {
		return false
	}
	switch t.Text {
	case "=", "+=", "-=", "*=", "/=", "%=", "<<=", ">>=", "&=", "^=", "|=", "->", "=>":
		return true
	}
	return precedence(t.Text) != 0
}

type output struct {
	buf    strings.Builder
	column int
	lf     int
}

func (o *output) breakLine(n int) {
	if n > o.lf {
		o.buf.WriteString(strings.Repeat("\n", n-o.lf))
		o.lf, o.column = n, 0
	}
}

func (o *output) start(level int) {
	if o.column == 0 {
		o.buf.WriteString(strings.Repeat("    ", level))
		o.column = 4 * level
	}
}

func (o *output) text(s string) {
	o.buf.WriteString(s)
	o.column += utf8.RuneCountInString(s)
	o.lf = 0
}

func (p *layout) broken(g gap) bool {
	return g.lines != 0 || len(g.comments) != 0 || g.group >= 0 && !p.groups[g.group].flat
}

// M3–M6: group starts are visited outside in. Prefix sums give the flat
// width and forced breaks in a group's own span; suffix fitting examines
// only the same-line part and treats an undecided group as broken.
func (p *layout) render() []byte {
	starts := make([][]int, len(p.tokens))
	for i, g := range p.groups {
		starts[g.start] = append(starts[g.start], i)
	}
	width, forced := make([]int, len(p.tokens)+1), make([]int, len(p.tokens)+1)
	for i, t := range p.tokens {
		width[i+1], forced[i+1] = width[i], forced[i]
		if t.erase {
			continue
		}
		width[i+1] += utf8.RuneCountInString(t.Text) + spaceWidth(p.gaps[i])
		if p.gaps[i].lines != 0 || len(p.gaps[i].comments) != 0 {
			forced[i+1]++
		}
	}
	for i := 1; i < len(p.indent); i++ {
		p.indent[i] += p.indent[i-1]
	}

	var out output
	flatThrough := -1
	for i, t := range p.tokens {
		if t.erase {
			continue
		}
		p.renderGap(&out, i)
		if t.Kind == lex.EOF {
			break
		}
		if g := p.gaps[i]; len(g.comments) != 0 && g.lines == 0 && g.group < 0 && !(t.pair >= 0 && t.pair < i) {
			// M24: no syntax break is available at a fixed gap, so only a
			// comment moved the token here; it takes the indentation of its
			// innermost enclosing statement or declaration, also inside a
			// call's arguments, a struct's fields or a result type, and not
			// continuation indentation. A closer keeps the level of its
			// opener's line (M3).
			out.start(p.ownerLevel(i))
		} else {
			out.start(p.indent[i])
		}
		sort.SliceStable(starts[i], func(a, b int) bool {
			return p.groups[starts[i][a]].end > p.groups[starts[i][b]].end
		})
		for _, id := range starts[i] {
			g := &p.groups[id]
			flatWidth := width[g.end+1] - width[i] - spaceWidth(p.gaps[i])
			g.flat = i <= flatThrough || (forced[g.end+1] == forced[i+1] &&
				p.suffixFits(g.end+1, 100-out.column-flatWidth))
			if g.flat {
				flatThrough = max(flatThrough, g.end)
			}
		}
		out.text(t.Text)
	}
	// M7: even an empty file ends in a single LF.
	return []byte(strings.TrimRight(out.buf.String(), "\n") + "\n")
}

// ownerLevel is the indentation of the innermost statement or declaration
// whose tokens include at (M24); a declaration is at level 0.
func (p *layout) ownerLevel(at int) int {
	owner := -1
	for _, r := range p.owners {
		if r[0] <= at && at <= r[1] && r[0] > owner {
			owner = r[0]
		}
	}
	if owner < 0 {
		return 0
	}
	return p.indent[owner]
}

func spaceWidth(g gap) int {
	if g.space {
		return 1
	}
	return 0
}

func (p *layout) suffixFits(start, budget int) bool {
	for i := start; i < len(p.tokens) && budget >= 0; i++ {
		if p.tokens[i].erase {
			continue
		}
		g := p.gaps[i]
		if p.broken(g) {
			if len(g.comments) != 0 && g.comments[0].inline {
				budget -= 1 + utf8.RuneCountInString(g.comments[0].text)
			}
			break
		}
		budget -= spaceWidth(g) + utf8.RuneCountInString(p.tokens[i].Text)
	}
	return budget >= 0
}
