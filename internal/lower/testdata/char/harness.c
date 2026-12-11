#include <stdint.h>
#include <stdio.h>

extern uint32_t p_round(uint32_t);
extern uint32_t p_order(uint32_t, uint32_t);
extern uint32_t p_places(uint32_t);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	static const uint32_t scalars[] = {97, 1114111, 233, 55295, 57344, 0};
	for (uint32_t i = 0; i < 6; i++) {
		expect("round", p_round(i), scalars[i]);
	}
	/* 'a' (97) < U+10FFFF: unsigned order of scalar values. */
	expect("lt", p_order(0, 1), 100011);
	expect("gt", p_order(1, 0), 101100);
	expect("eq", p_order(2, 2), 11010);
	/* U+0000 < 'a'. */
	expect("nul", p_order(5, 0), 100011);
	expect("places", p_places(2), 233 + 233 + 2);
	expect("places max", p_places(1), 1114111 * 2 + 2);
	return failures != 0;
}
