#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

static int failures;

// I22: scalars compare by their bits; any NaN matches any NaN.
static void f32eq(const char *what, float got, float want) {
	uint32_t g, w;
	memcpy(&g, &got, 4);
	memcpy(&w, &want, 4);
	if (!(isnan(got) && isnan(want)) && g != w) {
		fprintf(stderr, "%s: got %a (%08x), want %a (%08x)\n", what, got, g, want, w);
		failures++;
	}
}

static void f64eq(const char *what, double got, double want) {
	uint64_t g, w;
	memcpy(&g, &got, 8);
	memcpy(&w, &want, 8);
	if (!(isnan(got) && isnan(want)) && g != w) {
		fprintf(stderr, "%s: got %a (%016llx), want %a (%016llx)\n", what, got, (unsigned long long)g, want, (unsigned long long)w);
		failures++;
	}
}

static void u32eq(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

// The operands come through volatile storage so the C compiler computes
// nothing itself.
static volatile float vf[8] = {0.1f, 0.2f, 16777216.0f, 1.0f, 0.0f, -2.9f, 2.0f, 3.0f};
static volatile double vd[10] = {1.0, 3.0, 2.0, 0.1, 0.3, 1e-17, 0.0, -0.0, 1e-320, 10.0};

extern float c_add32(void), r_add32(float, float);
extern double c_div64(void), r_div64(double, double);
extern double c_mix64(void), r_mix64(double, double, double, double);
extern float c_big32(void), r_big32(float, float);
extern double c_nan64(void), r_nan64(double, double);
extern float c_nan32(void), r_nan32(float, float);
extern double c_neginf(void), r_neginf(double, double);
extern double c_sub64(void), r_sub64(double, double);
extern float c_negzero(void), r_negzero(float, float);
extern float c_tof32(void), r_tof32(uint32_t);
extern float c_narrow(void), r_narrow(double);
extern double c_tof64(void), r_tof64(int64_t);
extern uint32_t c_trunc(void), r_trunc(double);
extern uint32_t c_truncn(void), r_truncn(float);
extern uint32_t c_truncnan(void), r_truncnan(double);
extern uint32_t c_cadd(void), r_cadd(uint8_t, uint8_t);
extern uint32_t c_cmul(void), r_cmul(int8_t, int8_t);
extern uint32_t c_cdiv(void), r_cdiv(int8_t, int8_t);
extern uint32_t c_crem(void), r_crem(int8_t, int8_t);
extern uint32_t c_cneg(void), r_cneg(int8_t);
extern uint32_t c_cint(void), r_cint(int32_t);
extern uint32_t c_cenum(void), r_cenum(uint16_t);
extern float c_ptx(void), r_ptx(float, float);
extern double c_pty(void);
extern uint32_t c_pttag(void);
extern float c_opt0(void), c_opt1(void), c_opt2(void), r_opt2(float, float);
extern double c_shape0(void), c_shape1(void), c_shape2(void), c_one(void);
extern float c_res(void);
extern uint32_t c_none8(void), c_select(void), c_same(void), r_same(void), c_flow(void), c_flowf(void);

int main(void) {
	f32eq("add32", c_add32(), r_add32(vf[0], vf[1]));
	f64eq("div64", c_div64(), r_div64(vd[0], vd[1]));
	f64eq("mix64", c_mix64(), r_mix64(vd[2], vd[3], vd[4], vd[5]));
	f32eq("big32", c_big32(), r_big32(vf[2], vf[3]));
	f64eq("nan64", c_nan64(), r_nan64(vd[6], vd[6]));
	f32eq("nan32", c_nan32(), r_nan32(vf[4], vf[4]));
	f64eq("neginf", c_neginf(), r_neginf(vd[0], vd[7]));
	f64eq("sub64", c_sub64(), r_sub64(vd[8], vd[9]));
	f32eq("negzero", c_negzero(), r_negzero(vf[4], vf[3]));
	f32eq("tof32", c_tof32(), r_tof32(16777219u));
	f32eq("narrow", c_narrow(), r_narrow(vd[3]));
	f64eq("tof64", c_tof64(), r_tof64(-9007199254740993LL));
	u32eq("trunc", c_trunc(), r_trunc(255.9));
	u32eq("truncn", c_truncn(), r_truncn(vf[5]));
	u32eq("truncnan", c_truncnan(), r_truncnan(vd[6] / vd[6]));
	u32eq("cadd", c_cadd(), r_cadd(250, 6));
	u32eq("cmul", c_cmul(), r_cmul(-8, 16));
	u32eq("cdiv", c_cdiv(), r_cdiv(-128, -1));
	u32eq("crem", c_crem(), r_crem(-128, -1));
	u32eq("cneg", c_cneg(), r_cneg(-127));
	u32eq("cint", c_cint(), r_cint(-1));
	u32eq("cenum", c_cenum(), r_cenum(200));
	f32eq("ptx", c_ptx(), r_ptx(vf[0], vf[7]));
	f64eq("pty", c_pty(), -0.0);
	u32eq("pttag", c_pttag(), 9);
	f32eq("opt0", c_opt0(), 1.5f);
	f32eq("opt1", c_opt1(), -1.0f);
	f32eq("opt2", c_opt2(), r_opt2(vf[6], vf[7]));
	f64eq("shape0", c_shape0(), 7.0 * 0.25);
	f64eq("shape1", c_shape1(), r_div64(vd[0], 7.0));
	f64eq("shape2", c_shape2(), -2.0);
	f64eq("one", c_one(), 1.5);
	f32eq("res", c_res(), 0.75f);
	u32eq("none8", c_none8(), 4294967295u);
	u32eq("select", c_select(), 2);
	u32eq("same", c_same(), r_same());
	u32eq("flow", c_flow(), 7);
	u32eq("flowf", c_flowf(), 8);
	if (failures) {
		return 1;
	}
	printf("ok\n");
	return 0;
}
