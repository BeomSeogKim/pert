#include <stdint.h>
#include <stdio.h>

extern uint64_t p_nested(void);
extern uint64_t p_read_back(void);
extern uint64_t p_fill(void);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(void) {
	expect("nested", p_nested(), 21 * 100 + 30);
	expect("read back", p_read_back(), 9);
	expect("fill", p_fill(), 8);
	return failures != 0;
}
