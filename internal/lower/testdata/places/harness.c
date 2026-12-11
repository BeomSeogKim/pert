#include <stdalign.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern uint32_t p_store(size_t, uint32_t);
extern uint32_t p_add(size_t, uint8_t);
extern int32_t p_points(size_t);
extern uint32_t p_grid(size_t);
extern uint32_t p_nested(size_t, size_t);
extern uint32_t p_write(size_t);
extern uint64_t p_shapes(uint32_t, uint32_t);
extern uint32_t p_pair(uint32_t, _Bool);
extern size_t p_shape_size(void);
extern size_t p_shape_align(void);
extern uint8_t p_pick(size_t, _Bool);

/* T20: the stage-0 encoding of Shape, a u8 tag followed by every payload. */
struct shape {
	uint8_t tag;
	uint32_t rect_w, rect_h, circle_r;
	uint8_t tri_a;
	uint16_t tri_b;
	uint64_t tri_c;
};

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(int argc, char **argv) {
	if (argc > 1) {
		/* I3: the destination traps before 60 / 0 is evaluated. */
		if (strcmp(argv[1], "store-bounds") == 0) return (int)p_store(3, 0);
		if (strcmp(argv[1], "store-zero") == 0) return (int)p_store(1, 0);
		if (strcmp(argv[1], "add-overflow") == 0) return (int)p_add(0, 6);
		if (strcmp(argv[1], "points") == 0) return (int)p_points(2);
		if (strcmp(argv[1], "nested") == 0) return (int)p_nested(0, 2);
		if (strcmp(argv[1], "write") == 0) return (int)p_write(4);
		if (strcmp(argv[1], "pick") == 0) return (int)p_pick(2, 1);
		return 2;
	}
	expect("store 0", p_store(0, 2), 30 + 200 + 30000);
	expect("store 2", p_store(2, 3), 1 + 200 + 200000);
	expect("add 0", p_add(0, 5), 255002);
	expect("add 1", p_add(1, 5), 251006);
	expect("points 0", (uint64_t)p_points(0), 10000 + 1000 + 30 + 4);
	expect("points 1", (uint64_t)p_points(1), 1000 + 200 + 100 + 20);
	expect("grid 0", p_grid(0), 7002);
	expect("grid 1", p_grid(1), 720);
	expect("nested", p_nested(1, 0), 1294);
	expect("write 2", p_write(2), 7 + 110 + 600 + 1000 + 20000 + 400000);
	expect("shapes", p_shapes(3, 4), (12 + 3 + 1001) * 1000 + 3 + 500 + (3 + 1) * 1000000000ull);
	expect("pair set", p_pair(42, 1), 42);
	expect("pair unset", p_pair(42, 0), 2);
	expect("shape size", p_shape_size(), sizeof(struct shape));
	expect("shape align", p_shape_align(), alignof(struct shape));
	expect("pick off", p_pick(1, 0), 5);
	expect("pick on", p_pick(1, 1), 9);
	return failures != 0;
}
