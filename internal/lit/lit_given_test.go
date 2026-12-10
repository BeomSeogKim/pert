package lit

import (
	"math"
	"math/big"
	"testing"
)

func TestGivenInt(t *testing.T) {
	cases := []struct {
		text, value, suffix string
	}{
		{"0", "0", ""},
		{"1_000u32", "1000", "u32"},
		{"0xFF_ffi64", "65535", "i64"},
		{"0o777", "511", ""},
		{"0b1010_1010u8", "170", "u8"},
		{"18446744073709551616", "18446744073709551616", ""},
		{"00_1", "1", ""},
	}
	for _, c := range cases {
		v, s := Int(c.text)
		if v.String() != c.value || s != c.suffix {
			t.Errorf("Int(%q) = %s, %q; want %s, %q", c.text, v, s, c.value, c.suffix)
		}
	}
}

func TestGivenIntFits(t *testing.T) {
	n := func(s string) *big.Int { v, _ := new(big.Int).SetString(s, 10); return v }
	cases := []struct {
		v    string
		neg  bool
		typ  string
		bits int
		want bool
	}{
		{"127", false, "i8", 64, true},
		{"128", false, "i8", 64, false},
		{"128", true, "i8", 64, true},
		{"129", true, "i8", 64, false},
		{"255", false, "u8", 64, true},
		{"0", true, "u8", 64, true},
		{"1", true, "u8", 64, false},
		{"4294967295", false, "usize", 32, true},
		{"4294967296", false, "usize", 32, false},
		{"4294967296", false, "usize", 64, true},
		{"9223372036854775808", true, "isize", 64, true},
		{"18446744073709551615", false, "u64", 64, true},
		{"1", false, "f64", 64, false},
	}
	for _, c := range cases {
		if got := IntFits(n(c.v), c.neg, c.typ, c.bits); got != c.want {
			t.Errorf("IntFits(%s, %v, %s, %d) = %v", c.v, c.neg, c.typ, c.bits, got)
		}
	}
}

func TestGivenFloat(t *testing.T) {
	cases := []struct {
		text string
		neg  bool
		typ  string
		bits uint64 // math.Float64bits of the result
		suf  string
		ok   bool
	}{
		{"1.5", false, "f64", math.Float64bits(1.5), "", true},
		{"0.1f32", false, "f32", math.Float64bits(float64(float32(0.1))), "f32", true},
		{"1_0.2_5e1", false, "f64", math.Float64bits(102.5), "", true},
		{"1f64", false, "f64", math.Float64bits(1), "f64", true},
		{"0.0", true, "f64", math.Float64bits(math.Copysign(0, -1)), "", true},
		{"3.5e38", false, "f32", 0, "", false},
		{"1e309", false, "f64", 0, "", false},
		{"2.5E-3", true, "f64", math.Float64bits(-0.0025), "", true},
	}
	for _, c := range cases {
		v, s, ok := Float(c.text, c.neg, c.typ)
		if ok != c.ok || s != c.suf || (ok && math.Float64bits(v) != c.bits) {
			t.Errorf("Float(%q, %v, %s) = %v, %q, %v", c.text, c.neg, c.typ, v, s, ok)
		}
	}
}

func TestGivenQuoted(t *testing.T) {
	chars := map[string]rune{
		`'a'`: 'a', `'\''`: '\'', `'\\'`: '\\', `'\0'`: 0, `'\u{1F331}'`: 0x1F331,
		`'é'`: 'é', `'"'`: '"', `'\t'`: '\t',
	}
	for in, want := range chars {
		if got := Char(in); got != want {
			t.Errorf("Char(%s) = %U, want %U", in, got, want)
		}
	}
	texts := map[string]string{
		`""`: "", `"a\nb"`: "a\nb", `"\"'"`: "\"'", `"\u{0}\u{10FFFF}"`: "\x00\U0010FFFF",
		`"e\u{301}"`: "é", `"//"`: "//", `"\r\\"`: "\r\\",
	}
	for in, want := range texts {
		if got := Text(in); got != want {
			t.Errorf("Text(%s) = %q, want %q", in, got, want)
		}
	}
}
