#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern bool p_wadd(uint8_t, uint8_t);
extern bool p_wsub(uint8_t, uint8_t);
extern bool p_wmul(int8_t, int8_t);
extern bool p_sadd(uint8_t, uint8_t);
extern bool p_smul(int8_t, int8_t);
extern bool p_neg(int8_t);
extern bool p_rot(int8_t, uint16_t, size_t);
extern bool p_swap(int16_t);
extern bool p_counts(int32_t, uint64_t, uint16_t);
extern bool p_low(uint16_t);

int main(void) {
	int failures = 0;
#define CHECK(name, call) if (!(call)) { fprintf(stderr, "%s disagrees\n", name); failures++; }
	CHECK("wrapping_add", p_wadd(250, 10));
	CHECK("wrapping_sub", p_wsub(3, 5));
	CHECK("wrapping_mul", p_wmul(-100, 3));
	CHECK("saturating_add", p_sadd(250, 10));
	CHECK("saturating_mul", p_smul(-100, 2));
	CHECK("neg", p_neg(-128));
	CHECK("rotate", p_rot(-127, 0x8001, 9));
	CHECK("swap_bytes", p_swap(-2));
	CHECK("counts", p_counts(-1, 1, 0));
	CHECK("low_bits", p_low(0x1FF));
	return failures != 0;
}
