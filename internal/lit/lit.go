// Package lit decodes the value of a literal token that the lexer accepted
// (Y5, Y6). Inputs are well-formed; malformed input may panic.
package lit

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Int splits an Int token's text into its exact value and its suffix
// ("" when unsuffixed). Separators "_" and the base prefix are honored.
func Int(text string) (value *big.Int, suffix string) {
	base := 10
	if len(text) > 1 && text[0] == '0' {
		switch text[1] {
		case 'b':
			base = 2
		case 'o':
			base = 8
		case 'x':
			base = 16
		}
		if base != 10 {
			text = text[2:]
		}
	}
	// No digit of any base contains "i" or "u", so the suffix starts at the
	// first of them (Y1, Y2).
	if i := strings.IndexAny(text, "iu"); i >= 0 {
		text, suffix = text[:i], text[i:]
	}
	value, ok := new(big.Int).SetString(strings.ReplaceAll(text, "_", ""), base)
	if !ok {
		panic("lit: malformed integer literal")
	}
	return value, suffix
}

// IntFits reports whether value, negated first when neg is true, is a value
// of the integer type typ ("i8" ... "usize", T1). ptrBits is 32 or 64 and
// gives the width of isize and usize. An unknown typ is false.
func IntFits(value *big.Int, neg bool, typ string, ptrBits int) bool {
	var bits int
	switch typ {
	case "i8", "u8":
		bits = 8
	case "i16", "u16":
		bits = 16
	case "i32", "u32":
		bits = 32
	case "i64", "u64":
		bits = 64
	case "isize", "usize":
		bits = ptrBits
	default:
		return false
	}
	v := value
	if neg {
		v = new(big.Int).Neg(value)
	}
	var lo, hi *big.Int
	if typ[0] == 'i' {
		hi = new(big.Int).Lsh(big.NewInt(1), uint(bits-1))
		lo = new(big.Int).Neg(hi)
		hi.Sub(hi, big.NewInt(1))
	} else {
		lo = new(big.Int)
		hi = new(big.Int).Lsh(big.NewInt(1), uint(bits))
		hi.Sub(hi, big.NewInt(1))
	}
	return v.Cmp(lo) >= 0 && v.Cmp(hi) <= 0
}

// Float rounds a Float token's exact value once, to nearest even, to typ
// ("f32" or "f64"), negated first when neg is true (T2, T3, Y5). The result
// is a float64 that is exactly representable in typ. ok is false when the
// rounded value is infinite (a finite literal outside the finite range).
// suffix is the token's own suffix ("" when unsuffixed); typ is the type
// the caller decided, which equals suffix when suffix is not "".
func Float(text string, neg bool, typ string) (value float64, suffix string, ok bool) {
	if strings.HasSuffix(text, "f32") || strings.HasSuffix(text, "f64") {
		text, suffix = text[:len(text)-3], text[len(text)-3:]
	}
	text = strings.ReplaceAll(text, "_", "")
	bitSize := 64
	if typ == "f32" {
		bitSize = 32
	}
	if neg {
		text = "-" + text
	}
	v, ok := DecimalFloat(text, bitSize)
	return v, suffix, ok
}

// DecimalFloat rounds a decimal numeral without separators to binary32 or
// binary64, to nearest with ties to even (T3, Y5, J14). It reports whether
// the rounded value is finite. Compute the scale exactly before calling
// strconv.ParseFloat, which can saturate a long exponent before accounting
// for the position of the first significant digit.
func DecimalFloat(text string, bitSize int) (float64, bool) {
	sign := 1.0
	if strings.HasPrefix(text, "-") {
		text = text[1:]
		sign = -1
	}
	exp := "0"
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		text, exp = text[:i], text[i+1:]
	}
	whole, frac, _ := strings.Cut(text, ".")
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" {
		return math.Copysign(0, sign), true
	}
	// The magnitude is 0.<digits> * 10^scale.
	scale, ok := new(big.Int).SetString(exp, 10)
	if !ok {
		return 0, false
	}
	scale.Add(scale, big.NewInt(int64(len(digits)-len(frac))))
	switch {
	case scale.Cmp(big.NewInt(400)) > 0:
		return 0, false // beyond the largest finite binary64
	case scale.Cmp(big.NewInt(-400)) < 0:
		return math.Copysign(0, sign), true // rounds to zero in either type
	}
	v, err := strconv.ParseFloat("0."+digits+"e"+scale.String(), bitSize)
	if err != nil {
		return 0, false
	}
	return math.Copysign(v, sign), true
}

// Char returns the one scalar a Char token denotes (Y6).
func Char(text string) rune {
	r, _ := utf8.DecodeRuneInString(unquote(text))
	return r
}

// Text returns the UTF-8 bytes a Text token denotes (Y6, T14): escapes
// decoded, no normalization, no line continuation.
func Text(text string) string {
	return unquote(text)
}

// unquote drops the delimiting quotes of a Char or Text token and decodes
// its escapes.
func unquote(text string) string {
	body := text[1 : len(text)-1]
	if !strings.Contains(body, `\`) {
		return body
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		switch body[i] {
		case '\\':
			b.WriteByte('\\')
		case '\'':
			b.WriteByte('\'')
		case '"':
			b.WriteByte('"')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		case 'u':
			end := strings.IndexByte(body[i:], '}') + i
			n, err := strconv.ParseUint(body[i+2:end], 16, 32)
			if err != nil {
				panic("lit: malformed unicode escape")
			}
			b.WriteRune(rune(n))
			i = end
		default:
			panic("lit: malformed escape")
		}
	}
	return b.String()
}
