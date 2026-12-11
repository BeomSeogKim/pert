/* The C reference is compiled with -ffp-contract=off as well as this
 * pragma, so every reference multiply and add rounds separately (T3). */
#pragma STDC FP_CONTRACT OFF
#include <float.h>
#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern float p_lit_f32_tenth(void);
extern double p_lit_f64_tenth(void);
extern float p_lit_f32_tie_down(void);
extern float p_lit_f32_tie_up(void);
extern double p_lit_f64_tie(void);
extern float p_lit_f32_once(void);
extern float p_lit_f32_max(void);
extern double p_lit_f64_subnormal(void);
extern double p_lit_f64_neg_zero(void);
extern float p_lit_f32_neg(void);
extern double p_lit_const(void);

extern double p_add(double, double);
extern double p_sub(double, double);
extern double p_mul(double, double);
extern double p_div(double, double);
extern double p_neg(double);
extern float p_add32(float, float);
extern float p_sub32(float, float);
extern float p_mul32(float, float);
extern float p_div32(float, float);
extern float p_neg32(float);
extern double p_mul_add(double, double, double);
extern float p_mul_add32(float, float, float);
extern double p_scaled(double);

extern uint8_t p_compare(double, double);
extern uint8_t p_compare32(float, float);

extern double p_i64_to_f64(int64_t);
extern double p_u64_to_f64(uint64_t);
extern float p_i32_to_f32(int32_t);
extern float p_u64_to_f32(uint64_t);
extern double p_u8_to_f64(uint8_t);
extern float p_i8_to_f32(int8_t);
extern double p_usize_to_f64(size_t);
extern float p_f64_to_f32(double);
extern double p_f32_to_f64(float);
extern double p_f64_to_f64(double);

extern uint8_t p_trunc_i8_ok(double);
extern int8_t p_trunc_i8(double);
extern uint8_t p_trunc_u8_ok(float);
extern uint8_t p_trunc_u8(float);
extern uint8_t p_trunc_i32_ok(float);
extern int32_t p_trunc_i32(float);
extern uint8_t p_trunc_i64_ok(double);
extern int64_t p_trunc_i64(double);
extern uint8_t p_trunc_u64_ok(double);
extern uint64_t p_trunc_u64(double);

extern double p_sum_squares(double, double);
extern float p_repeat_sum(float);
extern double p_sample(double, float);
extern uint8_t p_equal_elements(double, double);
extern void p_assert_eq(float, float);
extern double p_call_c(double, float);

/* A19: called from Pert with one double and one float. */
double c_scale(double x, float y) { return x * (double)y; }

static int failures;

static uint64_t bits64(double x) {
	uint64_t b;
	memcpy(&b, &x, sizeof b);
	return b;
}

static uint32_t bits32(float x) {
	uint32_t b;
	memcpy(&b, &x, sizeof b);
	return b;
}

/* I22: scalars match by their bits, except that any NaN matches any NaN. */
static void expect64(const char *what, double got, double want) {
	if (isnan(got) && isnan(want)) return;
	if (bits64(got) != bits64(want)) {
		fprintf(stderr, "%s: got %a (0x%016llx), want %a (0x%016llx)\n", what, got,
			(unsigned long long)bits64(got), want, (unsigned long long)bits64(want));
		failures++;
	}
}

static void expect32(const char *what, float got, float want) {
	if (isnan(got) && isnan(want)) return;
	if (bits32(got) != bits32(want)) {
		fprintf(stderr, "%s: got %a (0x%08x), want %a (0x%08x)\n", what, (double)got,
			bits32(got), (double)want, bits32(want));
		failures++;
	}
}

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

static void expect_some(const char *what, uint8_t ok, int64_t got, int64_t want) {
	if (ok != 1 || got != want) {
		fprintf(stderr, "%s: got ok=%u value=%lld, want Some(%lld)\n", what, ok, (long long)got, (long long)want);
		failures++;
	}
}

static void expect_none(const char *what, uint8_t ok) {
	if (ok != 0) {
		fprintf(stderr, "%s: got Some, want None\n", what);
		failures++;
	}
}

enum { EQ = 1, NE = 2, LT = 4, LE = 8, GT = 16, GE = 32 };

int main(int argc, char **argv) {
	if (argc > 1) {
		/* E24, X6: NaN is unequal to itself, so the assertion traps. */
		const uint32_t bits = UINT32_C(0x7fc00001);
		float nan;
		memcpy(&nan, &bits, sizeof nan);
		p_assert_eq(nan, nan);
		return 0;
	}
	volatile double vd;
	volatile float vf;

	/* Y5, T2, T3: literals round once to nearest even. */
	expect32("lit f32 0.1", p_lit_f32_tenth(), 0.1f);
	expect64("lit f64 0.1", p_lit_f64_tenth(), 0.1);
	expect32("lit f32 tie down", p_lit_f32_tie_down(), 16777216.0f);
	expect32("lit f32 tie up", p_lit_f32_tie_up(), 16777220.0f);
	expect64("lit f64 tie", p_lit_f64_tie(), 9007199254740992.0);
	expect32("lit f32 once", p_lit_f32_once(), 0x1.000002p0f);
	expect32("lit f32 max", p_lit_f32_max(), FLT_MAX);
	expect64("lit f64 subnormal", p_lit_f64_subnormal(), 0x1p-1074);
	expect("lit f64 -0.0 bits", bits64(p_lit_f64_neg_zero()), 0x8000000000000000ull);
	expect32("lit f32 negative", p_lit_f32_neg(), -1500.0f);
	expect64("lit const", p_lit_const(), 0.25);

	/* E23: IEEE results, infinities, NaN, signed zeros, gradual underflow. */
	vd = 0.1;
	expect64("0.1 + 0.2", p_add(0.1, 0.2), vd + 0.2);
	expect64("1 / 0", p_div(1.0, 0.0), INFINITY);
	expect64("-1 / 0", p_div(-1.0, 0.0), -INFINITY);
	expect64("1 / -0", p_div(1.0, -0.0), -INFINITY);
	expect64("0 / 0", p_div(0.0, 0.0), NAN);
	expect64("inf * 0", p_mul(INFINITY, 0.0), NAN);
	expect64("inf - inf", p_sub(INFINITY, INFINITY), NAN);
	expect64("max + max", p_add(DBL_MAX, DBL_MAX), INFINITY);
	expect64("min * 0.5", p_mul(DBL_MIN, 0.5), 0x1p-1023);
	expect64("subnormal / 2", p_div(0x1p-1074, 2.0), 0.0);
	expect64("-(0)", p_neg(0.0), -0.0);
	expect64("-(-0)", p_neg(-0.0), 0.0);
	expect64("-(NaN)", p_neg(NAN), NAN);
	expect64("-(inf)", p_neg(INFINITY), -INFINITY);
	expect64("0 - 0", p_sub(0.0, 0.0), 0.0);
	expect64("-0 + -0", p_add(-0.0, -0.0), -0.0);
	expect64("-0 + 0", p_add(-0.0, 0.0), 0.0);
	expect64("NaN + 1", p_add(NAN, 1.0), NAN);
	vd = 1.0;
	expect64("1 / 3", p_div(1.0, 3.0), vd / 3.0);
	expect32("f32 2^24 + 1", p_add32(16777216.0f, 1.0f), 16777216.0f);
	vf = 1.0f;
	expect32("f32 1 / 3", p_div32(1.0f, 3.0f), vf / 3.0f);
	expect32("f32 max * 2", p_mul32(FLT_MAX, 2.0f), INFINITY);
	expect32("f32 0 / 0", p_div32(0.0f, 0.0f), NAN);
	expect32("f32 1 - 1", p_sub32(1.0f, 1.0f), 0.0f);
	expect32("f32 -(0)", p_neg32(0.0f), -0.0f);
	expect32("f32 min * 0.5", p_mul32(FLT_MIN, 0.5f), 0x1p-127f);

	/* T3, I16: a * b + c rounds the product, then the sum. The inputs
	 * make the fused and unfused results differ. */
	{
		volatile double a = 1.0 + 0x1p-30, b = 1.0 - 0x1p-30, c = -1.0;
		double product = a * b;
		double reference = product + c;
		if (reference == fma(a, b, c)) {
			fprintf(stderr, "mul_add inputs do not separate fused from unfused\n");
			failures++;
		}
		expect64("a * b + c", p_mul_add(a, b, c), reference);
		expect64("a * b + c value", p_mul_add(a, b, c), 0.0);
	}
	{
		volatile float a = 1.0f + 0x1p-13f, b = 1.0f - 0x1p-13f, c = -1.0f;
		float product = a * b;
		float reference = product + c;
		if (reference == fmaf(a, b, c)) {
			fprintf(stderr, "f32 mul_add inputs do not separate fused from unfused\n");
			failures++;
		}
		expect32("f32 a * b + c", p_mul_add32(a, b, c), reference);
		expect32("f32 a * b + c value", p_mul_add32(a, b, c), 0.0f);
	}
	vd = 0.1;
	expect64("compound", p_scaled(0.1), (vd * 3.0 - 1.0) / 2.0 + 0.25);

	/* E24, E25: NaN is unordered; only != holds. Zeros compare equal. */
	expect("1 ? 2", p_compare(1.0, 2.0), NE | LT | LE);
	expect("2 ? 2", p_compare(2.0, 2.0), EQ | LE | GE);
	expect("3 ? 2", p_compare(3.0, 2.0), NE | GT | GE);
	expect("NaN ? 1", p_compare(NAN, 1.0), NE);
	expect("1 ? NaN", p_compare(1.0, NAN), NE);
	expect("NaN ? NaN", p_compare(NAN, NAN), NE);
	expect("0 ? -0", p_compare(0.0, -0.0), EQ | LE | GE);
	expect("-inf ? inf", p_compare(-INFINITY, INFINITY), NE | LT | LE);
	expect("inf ? inf", p_compare(INFINITY, INFINITY), EQ | LE | GE);
	expect("f32 1 ? 2", p_compare32(1.0f, 2.0f), NE | LT | LE);
	expect("f32 NaN ? NaN", p_compare32(NAN, NAN), NE);
	expect("f32 -0 ? 0", p_compare32(-0.0f, 0.0f), EQ | LE | GE);

	/* T7: to_float rounds to nearest even; unsigned sources stay unsigned. */
	expect64("i64 max", p_i64_to_f64(INT64_MAX), 0x1p63);
	expect64("i64 min", p_i64_to_f64(INT64_MIN), -0x1p63);
	expect64("2^53 + 1", p_i64_to_f64((1ll << 53) + 1), 0x1p53);
	expect64("2^53 + 3", p_i64_to_f64((1ll << 53) + 3), 0x1p53 + 4.0);
	expect64("-(2^53 + 1)", p_i64_to_f64(-((1ll << 53) + 1)), -0x1p53);
	expect64("u64 max", p_u64_to_f64(UINT64_MAX), 0x1p64);
	expect64("u64 2^63", p_u64_to_f64(1ull << 63), 0x1p63);
	expect32("i32 2^24 + 1", p_i32_to_f32(16777217), 16777216.0f);
	expect32("i32 2^24 + 3", p_i32_to_f32(16777219), 16777220.0f);
	expect32("i32 -(2^24 + 1)", p_i32_to_f32(-16777217), -16777216.0f);
	expect32("i32 min", p_i32_to_f32(INT32_MIN), -0x1p31f);
	expect32("u64 max to f32", p_u64_to_f32(UINT64_MAX), 0x1p64f);
	expect64("u8 255", p_u8_to_f64(255), 255.0);
	expect32("i8 -128", p_i8_to_f32(-128), -128.0f);
	expect64("usize max", p_usize_to_f64(SIZE_MAX), 0x1p64);
	expect32("f64 tie to f32", p_f64_to_f32(1.0 + 0x1p-24), 1.0f);
	expect32("f64 above tie to f32", p_f64_to_f32(1.0 + 0x1p-24 + 0x1p-52), 0x1.000002p0f);
	expect32("f64 1e300 to f32", p_f64_to_f32(1e300), INFINITY);
	expect32("f64 -1e-50 to f32", p_f64_to_f32(-1e-50), -0.0f);
	expect32("f64 NaN to f32", p_f64_to_f32(NAN), NAN);
	expect64("f32 0.1 to f64", p_f32_to_f64(0.1f), (double)0.1f);
	expect64("f32 -0 to f64", p_f32_to_f64(-0.0f), -0.0);
	expect64("f64 identity -0", p_f64_to_f64(-0.0), -0.0);
	expect64("f64 identity NaN", p_f64_to_f64(NAN), NAN);

	/* T7: trunc_int truncates toward zero, None when non-finite or out of range. */
	expect_some("i8 127.9", p_trunc_i8_ok(127.9), p_trunc_i8(127.9), 127);
	expect_none("i8 128", p_trunc_i8_ok(128.0));
	expect_some("i8 -128.9", p_trunc_i8_ok(-128.9), p_trunc_i8(-128.9), -128);
	expect_none("i8 -129", p_trunc_i8_ok(-129.0));
	expect_some("i8 -0.5", p_trunc_i8_ok(-0.5), p_trunc_i8(-0.5), 0);
	expect_some("i8 3.99", p_trunc_i8_ok(3.99), p_trunc_i8(3.99), 3);
	expect_some("i8 -3.99", p_trunc_i8_ok(-3.99), p_trunc_i8(-3.99), -3);
	expect_none("i8 NaN", p_trunc_i8_ok(NAN));
	expect_none("i8 inf", p_trunc_i8_ok(INFINITY));
	expect_none("i8 -inf", p_trunc_i8_ok(-INFINITY));
	expect_none("i8 1e300", p_trunc_i8_ok(1e300));
	expect("i8 None payload row", (uint8_t)p_trunc_i8(NAN), 0);
	expect_some("u8 255.99", p_trunc_u8_ok(255.99f), p_trunc_u8(255.99f), 255);
	expect_none("u8 256", p_trunc_u8_ok(256.0f));
	expect_some("u8 -0.9", p_trunc_u8_ok(-0.9f), p_trunc_u8(-0.9f), 0);
	expect_none("u8 -1", p_trunc_u8_ok(-1.0f));
	expect_none("u8 inf", p_trunc_u8_ok(INFINITY));
	expect_none("u8 NaN", p_trunc_u8_ok(NAN));
	expect_some("i32 largest f32", p_trunc_i32_ok(2147483520.0f), p_trunc_i32(2147483520.0f), 2147483520);
	expect_none("i32 2^31", p_trunc_i32_ok(2147483648.0f));
	expect_some("i32 -2^31", p_trunc_i32_ok(-2147483648.0f), p_trunc_i32(-2147483648.0f), INT32_MIN);
	expect_none("i32 below -2^31", p_trunc_i32_ok(-2147483904.0f));
	expect_some("i64 largest f64", p_trunc_i64_ok(0x1.fffffffffffffp62), p_trunc_i64(0x1.fffffffffffffp62), 9223372036854774784ll);
	expect_none("i64 2^63", p_trunc_i64_ok(0x1p63));
	expect_some("i64 -2^63", p_trunc_i64_ok(-0x1p63), p_trunc_i64(-0x1p63), INT64_MIN);
	expect_none("i64 below -2^63", p_trunc_i64_ok(-0x1.0000000000001p63));
	expect_none("i64 -inf", p_trunc_i64_ok(-INFINITY));
	{
		uint8_t ok = p_trunc_u64_ok(0x1.fffffffffffffp63);
		uint64_t got = p_trunc_u64(0x1.fffffffffffffp63);
		if (ok != 1 || got != 18446744073709549568ull) {
			fprintf(stderr, "u64 largest f64: got ok=%u value=%llu\n", ok, (unsigned long long)got);
			failures++;
		}
	}
	expect_none("u64 2^64", p_trunc_u64_ok(0x1p64));
	expect_some("u64 -0.99", p_trunc_u64_ok(-0.99), (int64_t)p_trunc_u64(-0.99), 0);
	expect_none("u64 -1", p_trunc_u64_ok(-1.0));
	expect_none("u64 NaN", p_trunc_u64_ok(NAN));

	/* T9, T15: float elements and fields. */
	expect64("sum squares", p_sum_squares(3.0, 4.0), 25.25);
	{
		volatile float x = 0.1f;
		float sum = x + x;
		sum = sum + x;
		sum = sum + x;
		expect32("repeat sum", p_repeat_sum(0.1f), sum);
	}
	expect64("struct fields", p_sample(1.5, 2.0f), 6.5);

	/* E24, K8: element equality is IEEE equality. */
	expect("equal 2 2", p_equal_elements(2.0, 2.0), 1);
	expect("equal 1 2", p_equal_elements(1.0, 2.0), 0);
	expect("equal NaN NaN", p_equal_elements(NAN, NAN), 0);
	expect("equal 0 -0", p_equal_elements(0.0, -0.0), 1);
	p_assert_eq(0.0f, -0.0f);
	p_assert_eq(1.5f, 1.5f);

	/* A19: f32 and f64 cross the C ABI in both directions. */
	expect64("call c", p_call_c(1.5, 2.0f), 4.0);
	vd = 0.1;
	expect64("call c f32", p_call_c(0.1, 0.1f), vd * (double)0.1f + 1.0);

	if (failures) {
		fprintf(stderr, "%d failures\n", failures);
		return 1;
	}
	return 0;
}
