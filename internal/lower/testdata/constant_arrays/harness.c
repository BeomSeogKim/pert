#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern uint32_t p_sum(void);
extern uint8_t p_index(size_t);
extern uint8_t p_value(void);
extern size_t p_len(void);
extern uint32_t p_struct(void);
extern uint32_t p_view(void);
extern uint32_t p_cell(uint8_t);
extern uint32_t p_projected(void);
extern uint32_t p_repeat(size_t);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(void) {
	expect("sum", p_sum(), 6 + 28);
	expect("index", p_index(1), 2);
	expect("value", p_value(), 6);
	expect("len", p_len(), 6);
	expect("struct", p_struct(), 9 + 11 + 10);
	expect("view", p_view(), 102);
	expect("cell", p_cell(6), 67);
	expect("cell fallback", p_cell(9), 45);
	expect("projected", p_projected(), 21 + 22);
	expect("repeat", p_repeat(999999), 8);
	return failures != 0;
}
