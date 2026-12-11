#include <stdint.h>
#include <stdio.h>

extern uint8_t p_literal(uint8_t);
extern uint8_t p_named(uint8_t);
extern uint8_t p_inner(uint8_t);
extern uint8_t p_target(uint8_t);

static int failures;

static void expect(const char *what, unsigned got, unsigned want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("literal", p_literal(5), 5);
	expect("named", p_named(4), 8);
	expect("inner", p_inner(7), 9);
	expect("target", p_target(2), 42);
	return failures != 0;
}
