#include <stdint.h>
#include <stdio.h>

#define ROWS(X) X(h1) X(h2) X(h3) X(h4) X(h5) X(i6) X(nl) X(hex) X(neg) X(later) X(bool)
#define DECLARE(name) extern uint8_t p_##name(void);
ROWS(DECLARE)

int main(void) {
	int failures = 0;
#define CHECK(name) \
	if (p_##name() != 1) { \
		fprintf(stderr, "%s: got %u, want 1\n", #name, p_##name()); \
		failures++; \
	}
	ROWS(CHECK)
	return failures != 0;
}
