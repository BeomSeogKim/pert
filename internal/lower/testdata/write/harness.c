#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern uint32_t p_fill_local(uint8_t);
extern uint32_t p_fill_short(void);
extern uint32_t p_bump(uint32_t);
extern uint64_t p_field(uint32_t);
extern uint32_t p_elem(size_t);
extern uint32_t p_elem_bytes(size_t);
extern uint32_t p_array(uint8_t);
extern uint32_t p_nested(size_t);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(int argc, char **argv) {
	if (argc > 1 && strcmp(argv[1], "elem") == 0) {
		return (int)p_elem(3);
	}
	if (argc > 1 && strcmp(argv[1], "nested") == 0) {
		return (int)p_nested(2);
	}
	if (argc > 1 && strcmp(argv[1], "elem-bytes") == 0) {
		return (int)p_elem_bytes(2);
	}
	/* bytes 1, 2, 3, 4, seed, seed */
	expect("fill_local 0", p_fill_local(0), 10);
	expect("fill_local 9", p_fill_local(9), 28);
	/* store_le out of range writes nothing after fill */
	expect("fill_short", p_fill_short(), 14);
	expect("bump", p_bump(5), 18);
	expect("field", p_field(7), 700 + 60 + 1);
	expect("elem 0", p_elem(0), 101 + 20 + 3000);
	expect("elem 2", p_elem(2), 1 + 20 + 103000);
	expect("elem_bytes 0", p_elem_bytes(0), 11020);
	expect("elem_bytes 1", p_elem_bytes(1), 10021);
	/* tag 1 plus four bytes of v + 1 */
	expect("array", p_array(3), 1 + 4 * 4);
	expect("nested 0", p_nested(0), 9934);
	expect("nested 1", p_nested(1), 1299);
	return failures != 0;
}
