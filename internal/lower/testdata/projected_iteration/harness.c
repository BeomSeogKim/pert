#include <stdint.h>
#include <stdio.h>

extern uint32_t p_field(void);
extern uint32_t p_element(size_t);
extern uint32_t p_exits(uint32_t, uint32_t);
extern uint32_t p_return(uint32_t);
extern uint32_t p_write(void);
extern uint32_t p_nested(void);
extern uint32_t p_after(void);
extern uint32_t p_first_view(void);
extern uint32_t p_picked_view(uint8_t);
extern uint32_t p_binding_view(void);

static int failures;

static void expect(const char *what, uint32_t got, uint32_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
		failures++;
	}
}

int main(void) {
	expect("field", p_field(), 6 * 1000 + 3 * 100 + 6);
	expect("element 0", p_element(0), 60);
	expect("element 1", p_element(1), 150);
	expect("exits none", p_exits(0, 0), 150 * 10 + 7);
	expect("exits break", p_exits(50, 0), 40 * 10 + 7);
	expect("exits continue", p_exits(0, 50), 100 * 10 + 7);
	expect("exits both", p_exits(60, 40), 50 * 10 + 7);
	expect("return found", p_return(10), 20);
	expect("return none", p_return(30), 0);
	expect("write", p_write(), 6 * 1000 + 150);
	expect("nested", p_nested(), (60 + 6) + (150 + 6));
	expect("after", p_after(), 6 + 105);
	expect("first view", p_first_view(), 12);
	expect("picked view", p_picked_view(3), 34);
	expect("picked view last", p_picked_view(5), 56);
	expect("picked view none", p_picked_view(9), 12);
	expect("binding view", p_binding_view(), 34);
	return failures != 0;
}
