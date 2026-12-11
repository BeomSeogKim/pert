#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern uint32_t noalloc_values(uint32_t);
extern uint32_t obligation_value(uint32_t);
extern uint32_t never_value(bool);

int main(int argc, char **argv) {
	if (argc > 1 && strcmp(argv[1], "never") == 0) {
		never_value(true);
		return 3;
	}
	int failures = 0;
	if (noalloc_values(5) != 6 * 1000 + 10) { fprintf(stderr, "noalloc_values %u\n", noalloc_values(5)); failures++; }
	if (obligation_value(5) != 105 || obligation_value(200) != 0) { fprintf(stderr, "obligation_value\n"); failures++; }
	if (never_value(false) != 7) { fprintf(stderr, "never_value\n"); failures++; }
	if (failures) return 1;
	printf("ok\n");
	return 0;
}
