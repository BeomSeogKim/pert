#include <stddef.h>
#include <stdint.h>
#include <stdio.h>

extern uint64_t p_store(size_t);
extern uint64_t p_read_back(void);
extern uint8_t p_projected_store(size_t, size_t);
extern uint8_t p_checked_half(size_t, size_t);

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
	expect("projected store in first row", p_projected_store(0, 1), 34);
	expect("projected store in second row", p_projected_store(1, 1), 62);
	expect("projected split with an empty right half", p_projected_store(0, 2), 6);
	expect("projected split out of range", p_projected_store(0, 3), 99);
	expect("slice from half start", p_checked_half(0, 1), 8);
	expect("slice from within half", p_checked_half(1, 2), 21);
	expect("empty slice at half end", p_checked_half(2, 2), 0);
	expect("slice outside half", p_checked_half(0, 3), 99);
	expect("reversed slice bounds", p_checked_half(2, 1), 99);
	return failures != 0;
}
