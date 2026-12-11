#include <stdint.h>
#include <stdio.h>

#define ROWS(X) X(int, 1) X(computed, 2) X(char, 3) X(variant, 4) X(value, 5) \
	X(if, 6) X(compare, 7) X(named, 8) X(else, 9) X(moves, 10)
#define DECLARE(name, want) extern uint8_t p_##name(void);
ROWS(DECLARE)

int main(void) {
	int failures = 0;
#define CHECK(name, want) \
	if (p_##name() != want) { \
		fprintf(stderr, "%s: got %u, want %u\n", #name, p_##name(), want); \
		failures++; \
	}
	ROWS(CHECK)
	return failures != 0;
}
