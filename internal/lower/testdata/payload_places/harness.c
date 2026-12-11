#include <stdint.h>
#include <stdio.h>

extern uint64_t kept_view(void);
extern uint64_t returned_view(void);
extern uint64_t raw_payload(void);
extern uint64_t shared_view(void);
extern uint64_t loop_view(void);

int main(void) {
	int failures = 0;
	if (kept_view() != 12345678u) { fprintf(stderr, "kept_view %llu\n", (unsigned long long)kept_view()); failures++; }
	if (returned_view() != 4321u) { fprintf(stderr, "returned_view %llu\n", (unsigned long long)returned_view()); failures++; }
	if (raw_payload() != 7531u) { fprintf(stderr, "raw_payload %llu\n", (unsigned long long)raw_payload()); failures++; }
	if (shared_view() != 42u) { fprintf(stderr, "shared_view %llu\n", (unsigned long long)shared_view()); failures++; }
	if (loop_view() != 1937u) { fprintf(stderr, "loop_view %llu\n", (unsigned long long)loop_view()); failures++; }
	if (failures) return 1;
	printf("ok\n");
	return 0;
}
