#include <stdint.h>
#include <stdio.h>

extern uint32_t p_sum(void);
extern uint8_t p_break(void);
extern uint8_t p_continue(void);
extern uint8_t p_return(void);
extern uint8_t p_propagate(uint8_t);
extern uint8_t p_view(void);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("sum", p_sum(), 10 * 1 + 11 * 2 + 12 * 3);
	expect("break", p_break(), 11);
	expect("continue", p_continue(), 10 + 12);
	expect("return", p_return(), 12);
	expect("propagate ok", p_propagate(1), 1 + 2 + 3);
	expect("propagate err", p_propagate(20), 121);
	expect("view", p_view(), 1 * 1 + 2 * 2 + 3 * 3);
	return failures != 0;
}
