#include <stdint.h>
#include <stdio.h>

extern uint8_t p_drop(uint8_t);

int main(void) {
	uint8_t got = p_drop(4);
	if (got != 5) {
		fprintf(stderr, "drop: got %u, want 5\n", got);
		return 1;
	}
	return 0;
}
