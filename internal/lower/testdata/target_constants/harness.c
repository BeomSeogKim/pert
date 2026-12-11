#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

extern bool p_value(void);
extern uint8_t p_branch(void);
extern uint8_t p_completion(void);
extern uint8_t p_width(void);
extern bool p_through(void);
extern uint8_t p_table(void);
extern uint8_t p_direct(void);

static int failures;

static void expect(const char *what, unsigned got, unsigned want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("value", p_value(), 1);
	expect("branch", p_branch(), 1);
	expect("completion", p_completion(), 3);
	expect("width", p_width(), 64);
	expect("through", p_through(), 1);
	expect("table", p_table(), 71);
	expect("direct", p_direct(), 51);
	return failures != 0;
}
