package lit

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"
)

func TestIntForms(t *testing.T) {
	cases := []struct{ text, value, suffix string }{
		{"0x0", "0", ""},
		{"0b1", "1", ""},
		{"0xDEADu64", "57005", "u64"},
		{"0x1_Fi8", "31", "i8"},
		{"0usize", "0", "usize"},
		{"0u8", "0", "u8"},
		{"0o7_7isize", "63", "isize"},
	}
	for _, c := range cases {
		v, s := Int(c.text)
		if v.String() != c.value || s != c.suffix {
			t.Errorf("Int(%q) = %s, %q; want %s, %q", c.text, v, s, c.value, c.suffix)
		}
	}
}

func TestIntFitsBounds(t *testing.T) {
	n := func(s string) *big.Int { v, _ := new(big.Int).SetString(s, 10); return v }
	cases := []struct {
		v    string
		neg  bool
		typ  string
		bits int
		want bool
	}{
		{"32768", true, "i16", 64, true},
		{"32768", false, "i16", 64, false},
		{"2147483648", true, "i32", 64, true},
		{"2147483648", true, "isize", 32, true},
		{"2147483649", true, "isize", 32, false},
		{"2147483648", false, "isize", 32, false},
		{"2147483648", false, "isize", 64, true},
		{"9223372036854775808", false, "i64", 64, false},
		{"9223372036854775809", true, "i64", 64, false},
		{"65535", false, "u16", 64, true},
		{"65536", false, "u16", 64, false},
		{"18446744073709551616", false, "u64", 64, false},
		{"0", true, "i8", 64, true},
		{"0", false, "bool", 64, false},
	}
	for _, c := range cases {
		in := n(c.v)
		if got := IntFits(in, c.neg, c.typ, c.bits); got != c.want {
			t.Errorf("IntFits(%s, %v, %s, %d) = %v", c.v, c.neg, c.typ, c.bits, got)
		}
		if in.Cmp(n(c.v)) != 0 {
			t.Errorf("IntFits modified its argument %s", c.v)
		}
	}
}

func TestFloatEdges(t *testing.T) {
	cases := []struct {
		text string
		neg  bool
		typ  string
		want float64
		suf  string
		ok   bool
	}{
		{"3.4028235e38", false, "f32", math.MaxFloat32, "", true},
		{"3.40282356e38", false, "f32", math.MaxFloat32, "", true}, // below the midpoint: rounds to max
		{"3.40282356e38", true, "f32", -math.MaxFloat32, "", true},
		{"3.40282357e38", false, "f32", 0, "", false}, // above the midpoint: rounds to infinity
		{"3.5e38", true, "f32", 0, "", false},
		{"1.7976931348623157e308", false, "f64", math.MaxFloat64, "", true},
		{"1e-400", false, "f64", 0, "", true}, // underflows to zero, finite
		{"1e5f32", false, "f32", 100000, "f32", true},
		{"16777217f32", false, "f32", 16777216, "f32", true}, // ties to even
		{"1e5", false, "f32", 100000, "", true},
	}
	for _, c := range cases {
		v, s, ok := Float(c.text, c.neg, c.typ)
		if ok != c.ok || s != c.suf || (ok && v != c.want) {
			t.Errorf("Float(%q, %v, %s) = %v, %q, %v", c.text, c.neg, c.typ, v, s, ok)
		}
	}
	// A value finite in f64 that is exactly an f32 after rounding.
	v, _, _ := Float("0.1", false, "f32")
	if v != float64(float32(0.1)) {
		t.Errorf("Float(0.1, f32) = %v", v)
	}
	// Negative zero keeps its sign, also under f32.
	v, _, _ = Float("0e0", true, "f32")
	if !math.Signbit(v) || v != 0 {
		t.Errorf("-0 lost its sign: %v", v)
	}
	v, _, _ = Float("0.0", false, "f64")
	if math.Signbit(v) {
		t.Errorf("+0 gained a sign")
	}
}

// T3, Y5: an exponent can offset an arbitrarily long significand.
func TestFloatExactScale(t *testing.T) {
	zeros := strings.Repeat("0", 9999)
	for _, c := range []struct {
		name, text, typ string
		neg             bool
		want            float64
		ok              bool
	}{
		{"overflow", "0." + zeros + "1e100001", "f64", false, 0, false},
		{"signed underflow", "1" + zeros + "0e-100001", "f32", true, math.Copysign(0, -1), true},
		{"finite with negative exponent", "1" + zeros + "0E-10_000", "f64", false, 1, true},
		{"finite with positive exponent", "0." + strings.Repeat("0", 99999) + "1E+100_000", "f32", false, 1, true},
		{"zero with unbounded exponent", "0e" + strings.Repeat("9", 30), "f64", true, math.Copysign(0, -1), true},
		// This is above the binary32 midpoint even though binary64 rounds to the midpoint.
		{"binary32 rounds once", "1.000000059604644775390625" + strings.Repeat("0", 900) + "1f32", "f32", false, 1.00000011920928955078125, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _, ok := Float(c.text, c.neg, c.typ)
			if ok != c.ok || math.Float64bits(got) != math.Float64bits(c.want) {
				t.Errorf("got (%v, %v), want (%v, %v)", got, ok, c.want, c.ok)
			}
		})
	}
}

// T3, Y5: the exact midpoints at underflow and overflow round to the even endpoint.
func TestFloatRoundingBoundaries(t *testing.T) {
	for _, c := range []struct {
		typ                        string
		zeroExp, infExp, precision int
		smallest, largest          float64
	}{
		{"f32", 150, 128, 24, math.SmallestNonzeroFloat32, math.MaxFloat32},
		{"f64", 1075, 1024, 53, math.SmallestNonzeroFloat64, math.MaxFloat64},
	} {
		t.Run(c.typ, func(t *testing.T) {
			// 2^-zeroExp is exactly 5^zeroExp * 10^-zeroExp.
			halfMin := new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(c.zeroExp)), nil)
			exp := "e-" + strconv.Itoa(c.zeroExp)
			if got, _, ok := Float(halfMin.String()+exp, true, c.typ); !ok || got != 0 || !math.Signbit(got) {
				t.Errorf("underflow midpoint = (%v, %v), want (-0, true)", got, ok)
			}
			halfMin.Add(halfMin, big.NewInt(1))
			if got, _, ok := Float(halfMin.String()+exp, false, c.typ); !ok || got != c.smallest {
				t.Errorf("above underflow midpoint = (%v, %v), want (%v, true)", got, ok, c.smallest)
			}

			// The overflow midpoint is half an ulp above the largest finite number.
			halfOverflow := new(big.Int).Lsh(big.NewInt(1), uint(c.infExp))
			halfULP := new(big.Int).Lsh(big.NewInt(1), uint(c.infExp-c.precision-1))
			halfOverflow.Sub(halfOverflow, halfULP)
			if got, _, ok := Float(halfOverflow.String()+c.typ, false, c.typ); ok {
				t.Errorf("overflow midpoint = %v, want range error", got)
			}
			halfOverflow.Sub(halfOverflow, big.NewInt(1))
			if got, _, ok := Float(halfOverflow.String()+c.typ, false, c.typ); !ok || got != c.largest {
				t.Errorf("below overflow midpoint = (%v, %v), want (%v, true)", got, ok, c.largest)
			}
		})
	}
}

func TestQuotedMore(t *testing.T) {
	if got := Char(`'\u{10FFFF}'`); got != 0x10FFFF {
		t.Errorf("Char max = %U", got)
	}
	if got := Char(`'\n'`); got != '\n' {
		t.Errorf("Char newline = %U", got)
	}
	if got := Char(`'\r'`); got != '\r' {
		t.Errorf("Char CR = %U", got)
	}
	if got := Char(`'🌱'`); got != 0x1F331 {
		t.Errorf("Char emoji = %U", got)
	}
	cases := map[string]string{
		`"\\u{41}"`:          `\u{41}`,
		`"\u{41}\u{0042}"`:   "AB",
		`"\0"`:               "\x00",
		`"\t\"\'\\"`:         "\t\"'\\",
		`"🌱é"`:               "🌱é",
		`"\u{D7FF}\u{E000}"`: "퟿",
		`"e\u{301}"`:         "é",
	}
	for in, want := range cases {
		if got := Text(in); got != want {
			t.Errorf("Text(%s) = %q, want %q", in, got, want)
		}
	}
}
