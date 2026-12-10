package plan

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/source"
)

// kind is the JSON type of a node.
type kind int

const (
	kNull kind = iota
	kBool
	kNum
	kStr
	kArr
	kObj
)

func (k kind) String() string {
	return [...]string{"null", "boolean", "number", "string", "array", "object"}[k]
}

// node is one JSON value with its byte range [start, end) in the file.
type node struct {
	kind       kind
	start, end int
	s          string // kStr: the decoded text; kNum: the source text
	elems      []*node
	mems       []member
}

// member is one key and value of an object. A repeated key (J1) is
// reported when it is read and is not kept.
type member struct {
	key    string
	ks, ke int // the key, quotes included
	val    *node
}

var errMalformed = errors.New("malformed JSON")

const maxDepth = 512

type jparser struct {
	f     *source.File
	b     []byte
	i     int
	depth int
	dups  []diag.Occurrence // PLAN.0002 and PLAN.0005 (null), met while reading
}

// parseJSON reads one RFC 8259 value that spans the whole input (J1) and
// returns the duplicate-key diagnostics met on the way.
func parseJSON(f *source.File) (*node, []diag.Occurrence, error) {
	p := &jparser{f: f, b: f.Bytes}
	n, err := p.value()
	if err != nil {
		return nil, nil, err
	}
	p.ws()
	if p.i != len(p.b) {
		return nil, nil, errMalformed
	}
	return n, p.dups, nil
}

func (p *jparser) ws() {
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jparser) value() (*node, error) {
	p.ws()
	if p.i >= len(p.b) {
		return nil, errMalformed
	}
	start := p.i
	switch c := p.b[p.i]; {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		return &node{kind: kStr, start: start, end: p.i, s: s}, nil
	case c == '-' || (c >= '0' && c <= '9'):
		if err := p.number(); err != nil {
			return nil, err
		}
		return &node{kind: kNum, start: start, end: p.i, s: string(p.b[start:p.i])}, nil
	case p.lit("true"):
		return &node{kind: kBool, start: start, end: p.i}, nil
	case p.lit("false"):
		return &node{kind: kBool, start: start, end: p.i}, nil
	case p.lit("null"):
		// null is an error wherever it stands, also in a place that the
		// schema does not read (J1).
		p.dups = append(p.dups, diag.At("PLAN.0005", diag.Error,
			source.Span{File: p.f, Start: start, End: p.i}, "null is not permitted"))
		return &node{kind: kNull, start: start, end: p.i}, nil
	}
	return nil, errMalformed
}

func (p *jparser) lit(w string) bool {
	if bytes.HasPrefix(p.b[p.i:], []byte(w)) {
		p.i += len(w)
		return true
	}
	return false
}

func (p *jparser) digits() bool {
	s := p.i
	for p.i < len(p.b) && p.b[p.i] >= '0' && p.b[p.i] <= '9' {
		p.i++
	}
	return p.i > s
}

func (p *jparser) number() error {
	if p.b[p.i] == '-' {
		p.i++
	}
	if p.i >= len(p.b) {
		return errMalformed
	}
	if p.b[p.i] == '0' {
		p.i++
	} else if !p.digits() {
		return errMalformed
	}
	if p.i < len(p.b) && p.b[p.i] == '.' {
		p.i++
		if !p.digits() {
			return errMalformed
		}
	}
	if p.i < len(p.b) && (p.b[p.i] == 'e' || p.b[p.i] == 'E') {
		p.i++
		if p.i < len(p.b) && (p.b[p.i] == '+' || p.b[p.i] == '-') {
			p.i++
		}
		if !p.digits() {
			return errMalformed
		}
	}
	return nil
}

func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}

// str reads a string whose opening quote is at p.i and returns its
// decoded text. The input is valid UTF-8 (checked by Parse).
func (p *jparser) str() (string, error) {
	p.i++
	var sb strings.Builder
	for {
		if p.i >= len(p.b) {
			return "", errMalformed
		}
		c := p.b[p.i]
		switch {
		case c == '"':
			p.i++
			return sb.String(), nil
		case c < 0x20:
			return "", errMalformed
		case c == '\\':
			p.i++
			if p.i >= len(p.b) {
				return "", errMalformed
			}
			e := p.b[p.i]
			p.i++
			switch e {
			case '"', '\\', '/':
				sb.WriteByte(e)
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case 'u':
				r, ok := hex4(p.b[p.i:])
				if !ok {
					return "", errMalformed
				}
				p.i += 4
				if utf16.IsSurrogate(r) {
					// A pair is combined; a lone surrogate reads as U+FFFD.
					if r < 0xDC00 && p.i+6 <= len(p.b) && p.b[p.i] == '\\' && p.b[p.i+1] == 'u' {
						if r2, ok := hex4(p.b[p.i+2:]); ok && r2 >= 0xDC00 && r2 < 0xE000 {
							r = utf16.DecodeRune(r, r2)
							p.i += 6
						}
					}
				}
				sb.WriteRune(r) // WriteRune writes U+FFFD for a lone surrogate
			default:
				return "", errMalformed
			}
		default:
			_, size := utf8.DecodeRune(p.b[p.i:])
			sb.Write(p.b[p.i : p.i+size])
			p.i += size
		}
	}
}

func (p *jparser) array() (*node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, errMalformed
	}
	n := &node{kind: kArr, start: p.i}
	p.i++
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == ']' {
		p.i++
		n.end = p.i
		return n, nil
	}
	for {
		e, err := p.value()
		if err != nil {
			return nil, err
		}
		n.elems = append(n.elems, e)
		p.ws()
		if p.i >= len(p.b) {
			return nil, errMalformed
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			n.end = p.i
			return n, nil
		default:
			return nil, errMalformed
		}
	}
}

func (p *jparser) object() (*node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, errMalformed
	}
	n := &node{kind: kObj, start: p.i}
	p.i++
	p.ws()
	if p.i < len(p.b) && p.b[p.i] == '}' {
		p.i++
		n.end = p.i
		return n, nil
	}
	seen := map[string]bool{}
	for {
		p.ws()
		if p.i >= len(p.b) || p.b[p.i] != '"' {
			return nil, errMalformed
		}
		ks := p.i
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		ke := p.i
		p.ws()
		if p.i >= len(p.b) || p.b[p.i] != ':' {
			return nil, errMalformed
		}
		p.i++
		val, err := p.value()
		if err != nil {
			return nil, err
		}
		if seen[key] {
			p.dups = append(p.dups, diag.At("PLAN.0002", diag.Error,
				source.Span{File: p.f, Start: ks, End: ke}, "the key "+quote(key)+" repeats in this object"))
		} else {
			seen[key] = true
			n.mems = append(n.mems, member{key: key, ks: ks, ke: ke, val: val})
		}
		p.ws()
		if p.i >= len(p.b) {
			return nil, errMalformed
		}
		switch p.b[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			n.end = p.i
			return n, nil
		default:
			return nil, errMalformed
		}
	}
}

func quote(s string) string {
	return `"` + s + `"`
}
