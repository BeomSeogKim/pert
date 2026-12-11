#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

extern uint64_t c_if(bool), c_match(uint8_t), c_mixed(bool), c_user(bool), c_value(bool), c_struct(bool),
	c_field(bool), c_projected(bool), c_index(bool), c_iter(bool), c_elif(uint8_t), c_spawned(bool);
extern uint64_t v_if(bool), v_match(uint8_t), v_for(bool), v_local(bool), v_slice(bool);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

int main(void) {
	expect("if true", c_if(true), 1100);
	expect("if false", c_if(false), 101);
	expect("match 0", c_match(0), 1100);
	expect("match 1", c_match(1), 101);
	expect("mixed place", c_mixed(true), 1);
	expect("mixed owned", c_mixed(false), 7000);
	expect("user true", c_user(true), 1100);
	expect("user false", c_user(false), 101);
	expect("value", c_value(true), 1100);
	expect("struct", c_struct(true), 1100);
	expect("struct false", c_struct(false), 101);
	expect("field", c_field(true), 1100);
	expect("projected", c_projected(false), 101);
	expect("index", c_index(true), 1100);
	expect("iter", c_iter(true), 1100);
	expect("iter false", c_iter(false), 101);
	expect("elif", c_elif(1), 101);
	expect("spawned true", c_spawned(true), 1100);
	expect("spawned false", c_spawned(false), 101);
	expect("view if", v_if(true), 1234);
	expect("view if false", v_if(false), 5678);
	expect("view match", v_match(1), 5678);
	expect("view for", v_for(true), 1234);
	expect("view for false", v_for(false), 9999);
	expect("view local", v_local(false), 5678);
	expect("view slice", v_slice(false), 67);
	if (failures) return 1;
	printf("ok\n");
	return 0;
}
