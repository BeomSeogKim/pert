package format

import (
	"bytes"
	"regexp"
	"strings"

	"pert/internal/lex"
	"pert/internal/source"
)

type comment struct {
	text   string
	inline bool
	before int // required line breaks before a standalone comment
	marker bool
	doc    bool // eligible in the original source
	line   int
}

// M21–M26: map comments to the next surviving token, then recover original
// line relationships. In particular, a later inline comment in a merged
// gap becomes standalone, and docs separated in the input stay separated.
func (p *layout) trivia(comments []lex.Token, lines sourceLines) {
	lastCode, lastSurvivor := -1, -1
	next := 0
	lastLine := -1
	lastMarker := false
	for _, t := range comments {
		for p.tokens[next].Span.Start < t.Span.Start && p.tokens[next].Kind != lex.EOF {
			lastCode = next
			if !p.tokens[next].erase {
				lastSurvivor = next
			}
			next++
		}
		right := next
		for p.tokens[right].erase {
			right++
		}
		g := &p.gaps[right]
		line := lines.line(t.Span.Start)
		trailing := lastCode >= 0 && lines.line(p.tokens[lastCode].Span.End-1) == line
		c := comment{
			text:   strings.TrimRight(t.Text, " \t"),
			inline: trailing && len(g.comments) == 0,
			before: 1,
			doc:    t.Kind == lex.Doc,
			line:   line,
		}
		c.marker = !trailing && validMarker(t.Text)
		if c.marker && line != 0 && !(lastMarker && lastLine == line-1) {
			// A marker attaches to the immediately previous nonmarker
			// line, even when its content was erased or it was empty.
			codeOnLine := lastSurvivor >= 0 && lines.line(p.tokens[lastSurvivor].Span.End-1) == line-1
			if !codeOnLine && lastLine != line-1 {
				c.before = 2
			}
		}
		g.comments = append(g.comments, c)
		lastLine, lastMarker = line, c.marker
	}
	// M23: only a run directly before an attribute or declaration can
	// acquire documentation attachment as the surrounding gaps shrink.
	// The smallest target is the start of the first declaration. Every
	// other gap keeps the empty line between two detached runs.
	first := true
	for i, target := range p.docTarget {
		g := &p.gaps[i]
		switch {
		case len(g.comments) == 0:
		case target && first:
			g.separateFirst(lines.line(p.tokens[i].Span.Start))
		case target:
			g.separateDocs(lines.line(p.tokens[i].Span.Start))
		default:
			g.separateRuns()
		}
		first = first && !target
	}
}

// M23: keep an empty line of the source between two detached `///` runs
// as exactly one empty line.
func (g *gap) separateRuns() {
	for i := 1; i < len(g.comments); i++ {
		prev, c := g.comments[i-1], &g.comments[i]
		if !c.inline && prev.doc && c.doc && prev.line+1 < c.line {
			c.before = max(2, c.before)
		}
	}
}

// M23 before the first declaration: keep an empty line of the source
// between two detached `///` runs, and between the last detached run and
// the declaration with its documentation and attributes; drop every other
// empty line between detached comment runs.
func (g *gap) separateFirst(targetLine int) {
	cs := g.comments
	attached, below := len(cs), targetLine
	for attached > 0 {
		c := cs[attached-1]
		if c.inline || !c.doc || c.line+1 != below {
			break
		}
		attached, below = attached-1, c.line
	}
	for i := 1; i < len(cs); i++ {
		prev, c := cs[i-1], &cs[i]
		if !c.inline && prev.line+1 < c.line && (i == attached || prev.doc && c.doc) {
			c.before = max(2, c.before)
		}
	}
	if last := cs[len(cs)-1]; attached == len(cs) && !last.inline && last.line+1 < targetLine {
		g.after = 2
	}
}

// M23 at every later gap: keep an empty line of the source between two
// detached `///` runs as exactly one empty line, then keep the line that
// stops the last detached run from documenting the target.
func (g *gap) separateDocs(targetLine int) {
	g.separateRuns()
	i := len(g.comments) - 1
	last := g.comments[i]
	if last.inline || !strings.HasPrefix(last.text, "///") {
		return
	}
	if !last.doc || last.line+1 < targetLine {
		g.after = 2
		return
	}
	for ; i > 0; i-- {
		prev := g.comments[i-1]
		if prev.inline || !strings.HasPrefix(prev.text, "///") {
			break
		}
		c := &g.comments[i]
		if !prev.doc || prev.line+1 < c.line {
			c.before = max(2, c.before)
			break
		}
	}
}

// HasMarker reports whether f has a standalone J25/J26 marker (M30).
// Lex without parsing so a marker can protect a syntactically invalid file.
func HasMarker(f *source.File) bool {
	if !bytes.Contains(f.Bytes, []byte("//~")) {
		return false
	}
	_, comments, _ := lex.Scan(f)
	for _, comment := range comments {
		if !validMarker(comment.Text) {
			continue
		}
		prefix := f.Bytes[:comment.Span.Start]
		line := prefix[bytes.LastIndexByte(prefix, '\n')+1:]
		if len(bytes.Trim(line, " \t")) == 0 {
			return true
		}
	}
	return false
}

// M25, M26, J25–J29: recognize the marker grammar, leaving its spelling and
// locator untouched. Matching the locator to a diagnostic is fixture work.
const markerQuote = `"(?:[^"\\]|\\["\\])+"(?:#[0-9]*[1-9][0-9]*)?`

var markerSyntax = regexp.MustCompile(`^//~ [A-Z]+\.[0-9]{4}((?: (?:rule|target|as)=[A-Za-z0-9_-]+)*) (?:` +
	markerQuote + `(?:\.\.|\^)?|\^` + markerQuote + `)$`)
var markerAnchor = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func validMarker(text string) bool {
	m := markerSyntax.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	fields := strings.Fields(m[1])
	seen := make(map[string]bool)
	for _, f := range fields {
		key, value, ok := strings.Cut(f, "=")
		if !ok || seen[key] {
			return false
		}
		seen[key] = true
		switch key {
		case "rule":
			if !lex.IsIdent(value) {
				return false
			}
		case "as":
			if !markerAnchor.MatchString(value) {
				return false
			}
		case "target":
			switch value {
			case "aarch64-apple-darwin", "x86_64-unknown-linux-gnu", "x86_64-pc-windows-msvc":
			default:
				return false
			}
		}
	}
	return true
}

// M21, M24: indentation is relative to the enclosing delimiter's closer,
// even when the next token has continuation indentation.
func (p *layout) delimiterLevel(at int) int {
	if open := p.tokens[at].inside; open >= 0 {
		return p.indent[p.tokens[open].pair] + 1
	}
	return 0
}

func (p *layout) renderGap(out *output, at int) {
	g := p.gaps[at]
	if len(g.comments) == 0 {
		if p.broken(g) {
			out.breakLine(max(1, g.lines))
		} else if g.space {
			out.text(" ")
		}
		return
	}

	level := p.delimiterLevel(at)
	blankPending := g.lines == 2
	for _, c := range g.comments {
		if c.inline {
			out.text(" ")
		} else {
			before := c.before
			if blankPending && (!c.marker || before == 2) {
				before = 2
				blankPending = false
			}
			if out.buf.Len() == 0 {
				before-- // file start has no previous line to terminate
			}
			out.breakLine(before)
			out.start(level)
		}
		out.text(c.text)
	}
	after := max(1, g.after)
	if blankPending {
		after = max(after, 2)
	}
	out.breakLine(after)
}
