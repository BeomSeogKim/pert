#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern uint64_t p_local(size_t);
extern uint64_t p_replace(void);
extern uint64_t p_params(void);
extern uint32_t p_wide(size_t);
extern uint8_t p_small(void);
extern uint8_t p_equal(size_t);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(void) {
	expect("local", p_local(5), 7ull * 1048576 + 2 + 2 * 1048576);
	expect("replace", p_replace(), 1048576);
	expect("params", p_params(), 2ull * 1048576 + 3);
	expect("wide", p_wide(5), 2 * 0x1234);
	expect("small", p_small(), 4);
	expect("equal", p_equal(9999), 7);
	expect("equal first", p_equal(0), 7);
	return failures != 0;
}
