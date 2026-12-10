package plan

import (
	"strconv"
	"strings"

	"pert/internal/registry"
)

// The forms of the notation of chapter 11 (J1-J14).

// reserved lists the reserved words of chapter 02 (S2).
var reserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields("as break const continue else enum extern false fn for if import in let match move pub read return static struct true var while write") {
		reserved[w] = true
	}
}

var targetIDs = []string{
	"aarch64-apple-darwin",
	"x86_64-unknown-linux-gnu",
	"x86_64-pc-windows-msvc",
}

const linuxID = "x86_64-unknown-linux-gnu"

// minOSDefault is the J7 default of min_os.
var minOSDefault = map[string]string{
	"aarch64-apple-darwin":     "13.0",
	"x86_64-unknown-linux-gnu": "5.15",
	"x86_64-pc-windows-msvc":   "10.0.19041",
}

const minLibcDefault = "2.35"

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

func isTargetID(s string) bool {
	for _, t := range targetIDs {
		if s == t {
			return true
		}
	}
	return false
}

// isIdent reports the identifier of S2.
func isIdent(s string) bool {
	if s == "" || s == "_" || reserved[s] {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '_':
		case isDigit(c) && i > 0:
		default:
			return false
		}
	}
	return true
}

// isName reports name := [a-z][a-z0-9_-]*.
func isName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (isDigit(c) || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// isMPath reports mpath := ident ("::" ident)*.
func isMPath(s string) bool {
	for _, c := range strings.Split(s, "::") {
		if !isIdent(c) {
			return false
		}
	}
	return true
}

// isDPath reports dpath := mpath "::" ident.
func isDPath(s string) bool {
	return strings.Contains(s, "::") && isMPath(s)
}

// isVersion reports version := DIGITS "." DIGITS.
func isVersion(s string) bool {
	a, b, ok := strings.Cut(s, ".")
	return ok && allDigits(a) && allDigits(b)
}

// isDotted reports dotted := DIGITS ("." DIGITS)*.
func isDotted(s string) bool {
	for _, c := range strings.Split(s, ".") {
		if !allDigits(c) {
			return false
		}
	}
	return true
}

// isDigest reports digest := "sha256:" 64 lowercase hex digits.
func isDigest(s string) bool {
	h, ok := strings.CutPrefix(s, "sha256:")
	if !ok || len(h) != 64 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !isDigit(c) && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// isCode reports code := DOMAIN "." 4 DIGITS (D1), DOMAIN being a domain
// of the registry.
func isCode(s string) bool {
	d, n, ok := strings.Cut(s, ".")
	if !ok || len(n) != 4 || !allDigits(n) {
		return false
	}
	for _, x := range registry.Domains {
		if d == x {
			return true
		}
	}
	return false
}

// isPath reports path := component ("/" component)* under G25: no empty,
// "." or ".." component and no control character U+0000 to U+001F or
// U+007F to U+009F.
func isPath(s string) bool {
	for _, c := range strings.Split(s, "/") {
		if c == "" || c == "." || c == ".." {
			return false
		}
		for _, r := range c {
			if r < 0x20 || (r >= 0x7F && r <= 0x9F) {
				return false
			}
		}
	}
	return true
}

// isDepPath reports dep-path := ("../")* path.
func isDepPath(s string) bool {
	for strings.HasPrefix(s, "../") {
		s = s[3:]
	}
	return isPath(s)
}

// trimZeros drops leading zeros of a digit string.
func trimZeros(s string) string {
	return strings.TrimLeft(s, "0")
}

// cmpDotted compares dotted versions component by component as integers,
// a missing component reading as zero (J7).
func cmpDotted(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y string
		if i < len(as) {
			x = trimZeros(as[i])
		}
		if i < len(bs) {
			y = trimZeros(bs[i])
		}
		switch {
		case len(x) != len(y):
			if len(x) < len(y) {
				return -1
			}
			return 1
		case x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// parseInt reads the int of the notation: a JSON integer from 1 to
// 2147483647. text is the source text of the number.
func parseInt(text string) (int, bool) {
	t := strings.TrimPrefix(text, "-")
	if !allDigits(t) {
		return 0, false
	}
	v, err := strconv.ParseInt(text, 10, 64)
	if err != nil || v < 1 || v > 2147483647 {
		return 0, false
	}
	return int(v), true
}

// isU64 reports u64 := decimal text of 0 to 18446744073709551615 without a
// leading zero.
func isU64(s string) bool {
	if !allDigits(s) || (len(s) > 1 && s[0] == '0') {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
