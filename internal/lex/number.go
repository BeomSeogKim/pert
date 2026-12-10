package lex

func decimalDigit(b byte) bool {
	return '0' <= b && b <= '9'
}

func digitValue(b byte) int {
	switch {
	case decimalDigit(b):
		return int(b - '0')
	case 'a' <= b && b <= 'f':
		return int(b-'a') + 10
	case 'A' <= b && b <= 'F':
		return int(b-'A') + 10
	default:
		return 16
	}
}

// digits consumes a digit group and checks the separator positions (Y3).
func (l *lexer) digits(base int) bool {
	needDigit, valid := true, true
	for {
		b := l.byteAt(l.pos)
		switch {
		case digitValue(b) < base:
			needDigit = false
		case b == '_':
			valid = valid && !needDigit
			needDigit = true
		default:
			return valid && !needDigit
		}
		l.pos++
	}
}

// fraction reports whether a period can enter a numeral (Y4).
func (l *lexer) fraction() bool {
	return l.byteAt(l.pos) == '.' && decimalDigit(l.byteAt(l.pos+1))
}

// number recognizes the numeral's spelling and consumes its malformed tail (Y3, Y4).
func (l *lexer) number() {
	start := l.pos
	base := 10
	if l.text[start] == '0' {
		switch l.byteAt(start + 1) {
		case 'b':
			base = 2
		case 'o':
			base = 8
		case 'x':
			base = 16
		}
		if base != 10 {
			l.pos += 2
		}
	}
	valid := l.digits(base)
	kind := Int
	if base == 10 {
		if l.fraction() {
			kind = Float
			l.pos++
			if !l.digits(10) {
				valid = false
			}
		}
		if b := l.byteAt(l.pos); b == 'e' || b == 'E' {
			kind = Float
			l.pos++
			if sign := l.byteAt(l.pos); sign == '+' || sign == '-' {
				l.pos++
			}
			if !l.digits(10) {
				valid = false
			}
		}
	}

	suffix := l.pos
	for identContinue(l.byteAt(l.pos)) {
		l.pos++
	}
	switch l.text[suffix:l.pos] {
	case "":
	case "i8", "i16", "i32", "i64", "isize", "u8", "u16", "u32", "u64", "usize":
		valid = valid && kind == Int
	case "f32", "f64":
		valid = valid && base == 10
		kind = Float
	default:
		valid = false
	}
	for l.fraction() || identContinue(l.byteAt(l.pos)) {
		valid = false
		l.pos++
	}
	if valid {
		l.emit(kind, start)
	} else {
		l.error("LEX.0006", start, "This numeral has an invalid digit, separator, exponent, or suffix.")
	}
}
