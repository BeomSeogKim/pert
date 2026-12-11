#include <stdint.h>
#include <stdio.h>

extern uint32_t halves(void);

int main(void) {
	// a = [one], b = [hundred]: 1 + 100; r = [ten, ten]: 20 * 1000;
	// first(l) = one: 1 * 100000; vs = one, hundred, ten, ten: 121 * 1000000.
	uint32_t got = halves();
	uint32_t want = 101u + 20000u + 100000u + 121000000u;
	if (got != want) {
		fprintf(stderr, "halves: got %u, want %u\n", got, want);
		return 1;
	}
	printf("ok\n");
	return 0;
}
