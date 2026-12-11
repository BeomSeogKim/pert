#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern uint32_t p_consts(void);
extern uint32_t p_field_view(uint8_t);
extern uint32_t p_row_view(size_t);
extern uint32_t p_field_fill(uint8_t);
extern uint32_t p_param_view(uint8_t);
extern uint32_t p_returned(uint8_t);
extern uint32_t p_units(void);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(int argc, char **argv) {
	if (argc > 1 && strcmp(argv[1], "row") == 0) {
		return (int)p_row_view(3);
	}
	expect("consts", p_consts(), 250 + 1 + 10 + 100 + 10);
	expect("field view", p_field_view(5), 504 + 1);
	expect("row 0", p_row_view(0), 12);
	expect("row 2", p_row_view(2), 56);
	expect("field fill", p_field_fill(3), 303 + 9);
	expect("param view", p_param_view(8), 807);
	expect("returned", p_returned(6), 601);
	expect("units", p_units(), 1);
	return failures != 0;
}
