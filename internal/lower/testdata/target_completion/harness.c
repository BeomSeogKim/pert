#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

extern uint8_t p_if(void);
extern uint8_t p_match(void);
extern uint8_t p_else(void);
extern uint8_t p_layout(void);
extern uint8_t p_and(bool);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("if", p_if(), 1);
	expect("match", p_match(), 2);
	expect("else", p_else(), 3);
	expect("layout", p_layout(), 4);
	expect("and", p_and(true), 5);
	return failures != 0;
}
