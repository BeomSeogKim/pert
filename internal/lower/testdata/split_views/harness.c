#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern uint64_t p_store(size_t);
extern uint64_t p_read_back(void);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(void) {
	expect("store 1", p_store(1), 30 * 100 + 60 + 2);
	expect("store 2", p_store(2), 30 * 100 + 60 + 2);
	expect("store out of range", p_store(4), 999);
	expect("read back", p_read_back(), 9);
	return failures != 0;
}
