#include <stdint.h>
#include <stdio.h>

extern uint32_t p_local(void);
extern uint32_t p_field(void);
extern uint32_t p_const(void);
extern uint32_t p_through(void);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("local", p_local(), 34);
	expect("field", p_field(), 56);
	expect("const", p_const(), 91);
	expect("through", p_through(), 34);
	return failures != 0;
}
