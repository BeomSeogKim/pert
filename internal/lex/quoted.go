package lex

import "unicode/utf8"

// quoted checks the spelling of a literal and the scalar count of a char (Y6).
func (l *lexer) quoted(quote byte) {
	start, before := l.pos, len(l.diags)
	l.pos++
	scalars := 0
	for !l.lineEnd() {
		switch {
		case l.skipSourceError(), l.skipRawControl():
			continue
		case l.text[l.pos] == quote:
			l.pos++
			if len(l.diags) == before {
				if quote == '"' {
					l.emit(Text, start)
				} else if scalars == 1 {
					l.emit(Char, start)
				} else {
					l.error("LEX.0009", start, "A character literal must contain one Unicode scalar.")
				}
			}
			return
		case l.text[l.pos] == '\\':
			l.escape(quote)
		default:
			l.pos += l.scalarWidth()
		}
		scalars++
	}
	l.error("LEX.0007", start, "This quoted literal is unterminated.")
}

func rawControl(b byte) bool {
	return b < ' ' || b == 0x7f
}

// skipRawControl is called after checking for a line ending and S1 errors (Y6).
func (l *lexer) skipRawControl() bool {
	if !rawControl(l.text[l.pos]) {
		return false
	}
	start := l.pos
	l.pos++
	l.error("LEX.0007", start, "A quoted literal contains a raw control character.")
	return true
}

// escape validates one escape, leaving line endings for literal recovery (Y6).
func (l *lexer) escape(quote byte) {
	start := l.pos
	l.pos++
	if l.lineEnd() || l.skipSourceError() || l.skipRawControl() {
		return
	}
	b := l.text[l.pos]
	l.pos += l.scalarWidth()
	switch b {
	case '\\', '\'', '"', 'n', 'r', 't', '0':
		return
	case 'u':
		if l.unicodeEscape(quote) {
			return
		}
	}
	l.error("LEX.0008", start, "This literal escape is invalid.")
}

// unicodeEscape consumes a braced escape up to its closing brace or a literal boundary (Y6).
func (l *lexer) unicodeEscape(quote byte) bool {
	if l.byteAt(l.pos) != '{' {
		return false
	}
	l.pos++
	count, value, valid := 0, 0, true
	for !l.lineEnd() {
		b := l.text[l.pos]
		if b == '}' {
			l.pos++
			return valid && 1 <= count && count <= 6 &&
				value <= utf8.MaxRune && (value < 0xd800 || value > 0xdfff)
		}
		if b == quote || b == '\\' {
			break
		}
		if l.skipSourceError() || l.skipRawControl() {
			continue
		}
		digit := digitValue(b)
		if digit < 16 && count < 6 {
			value = value*16 + digit
		} else {
			valid = false
		}
		count++
		l.pos += l.scalarWidth()
	}
	return false
}
