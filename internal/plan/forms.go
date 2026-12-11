package plan

import (
	"strconv"
	"strings"

	"pert/internal/lex"
	"pert/internal/registry"
	"pert/internal/targetfile"
)

// The forms of the notation of chapter 11 (J1-J14).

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

func isTargetID(s string) bool { return targetfile.Default(s).ID != "" }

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

// isAnchor reports anchor := [a-z][a-z0-9_]* (the witness of a rule
// fixture, J30).
func isAnchor(s string) bool {
	return isName(s) && !strings.Contains(s, "-")
}

// isMPath reports mpath := ident ("::" ident)*.
func isMPath(s string) bool {
	for _, c := range strings.Split(s, "::") {
		if !lex.IsIdent(c) {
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
func isDotted(s string) bool { return targetfile.Version(s) }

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

// ValidPath reports path := component ("/" component)* under G25: no empty,
// "." or ".." component and no control character U+0000 to U+001F or
// U+007F to U+009F.
func ValidPath(s string) bool {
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
	return ValidPath(s)
}

// trimZeros drops leading zeros of a digit string.
func trimZeros(s string) string {
	return strings.TrimLeft(s, "0")
}

// CompareVersions compares dotted versions component by component as integers,
// a missing component reading as zero (J7).
func CompareVersions(a, b string) int {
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
