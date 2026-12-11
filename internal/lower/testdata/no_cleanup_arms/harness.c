#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

extern uint64_t returned(void);
extern uint64_t in_body(bool);
extern uint64_t places(bool);

int main(void) {
	int failures = 0;
	if (returned() != 12) { fprintf(stderr, "returned %llu\n", (unsigned long long)returned()); failures++; }
	if (in_body(true) != 1234 || in_body(false) != 5678) { fprintf(stderr, "in_body %llu %llu\n", (unsigned long long)in_body(true), (unsigned long long)in_body(false)); failures++; }
	if (places(true) != 34 || places(false) != 76) { fprintf(stderr, "places\n"); failures++; }
	if (failures) return 1;
	printf("ok\n");
	return 0;
}
