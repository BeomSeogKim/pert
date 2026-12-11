#include <stdint.h>
#include <stdio.h>

extern uint8_t p_char(void);
extern uint8_t p_int(void);
extern uint8_t p_int_many(void);
extern uint8_t p_bool(void);
extern uint8_t p_unit(void);
extern uint32_t p_later(void);
extern uint8_t p_value(void);
extern uint8_t p_named(void);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("char", p_char(), 1);
	expect("int", p_int(), 2);
	expect("int many", p_int_many(), 3);
	expect("bool", p_bool(), 4);
	expect("unit", p_unit(), 5);
	expect("later", p_later(), 6);
	expect("value", p_value(), 7);
	expect("named", p_named(), 8);
	return failures != 0;
}
