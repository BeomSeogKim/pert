#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

extern uint32_t p_sum_bytes(const uint8_t *, size_t);
extern uint32_t p_sum_array(uint32_t);
extern uint32_t p_sum_bare(uint32_t);
extern uint8_t p_unit_arm(uint8_t);
extern uint64_t p_sum_window(size_t, size_t);
extern int32_t p_sum_range(int32_t, int32_t, int32_t, int32_t);
extern uint32_t p_count_u8(uint8_t, uint8_t);
extern size_t p_pairs(size_t);
extern uint32_t p_bounds_once(uint32_t);
extern size_t p_text_len(void);
extern uint8_t p_text_equal(void);
extern size_t p_text_slice(size_t, size_t);
extern uint8_t p_text_slice_equal(void);
extern size_t p_utf8_len(const uint8_t *, size_t);
extern size_t p_utf8_slice(const uint8_t *, size_t, size_t, size_t);

static int failures;

static void expect(const char *what, uint64_t got, uint64_t want) {
	if (got != want) {
		fprintf(stderr, "%s: got %llu, want %llu\n", what, (unsigned long long)got, (unsigned long long)want);
		failures++;
	}
}

static size_t utf8(const char *s) { return p_utf8_len((const uint8_t *)s, strlen(s)); }

int main(void) {
	/* S14, S15: views, arrays and slices. */
	const uint8_t bytes[] = {1, 0, 2, 255, 9};
	expect("view break", p_sum_bytes(bytes, 5), 3);
	expect("view prefix", p_sum_bytes(bytes, 3), 3);
	expect("view empty", p_sum_bytes(NULL, 0), 0);
	expect("array", p_sum_array(4), 10);
	expect("bare", p_sum_bare(4), 7 + 30 + 1000 + 1000);
	expect("bare break", p_sum_bare(99), 3 + 30 + 10500 + 1000);
	expect("unit arm", p_unit_arm(41), 42);
	expect("window", p_sum_window(1, 4), 1110);
	expect("window empty", p_sum_window(5, 5), 0);
	expect("window outside", p_sum_window(2, 6), 99999);

	/* S14, S15: ranges. */
	expect("range", (uint32_t)p_sum_range(0, 10, 100, 100), 45);
	expect("range continue", (uint32_t)p_sum_range(0, 10, 5, 100), 40);
	expect("range break", (uint32_t)p_sum_range(0, 10, 100, 4), 6);
	expect("range negative", (uint32_t)p_sum_range(-3, 1, 100, 100), (uint32_t)-6);
	expect("range empty", (uint32_t)p_sum_range(5, 2, 100, 100), 0);
	expect("range equal", (uint32_t)p_sum_range(7, 7, 100, 100), 0);
	expect("range top of u8", p_count_u8(250, 255), 5254);
	expect("range all of u8", p_count_u8(0, 255), 255254);
	expect("range empty u8", p_count_u8(255, 255), 0);
	expect("nested break", p_pairs(4), 10);
	expect("bounds once", p_bounds_once(4), 3);

	/* T14, B2, K8, B7: text literals. */
	expect("text len", p_text_len(), 1100);
	expect("equal_text", p_text_equal(), 31);
	expect("slice a", p_text_slice(0, 1), 1);
	expect("slice e-acute", p_text_slice(1, 3), 2);
	expect("slice euro", p_text_slice(3, 6), 3);
	expect("slice emoji", p_text_slice(6, 10), 4);
	expect("slice all", p_text_slice(0, 10), 10);
	expect("slice empty end", p_text_slice(10, 10), 0);
	expect("slice inside start", p_text_slice(2, 3), 999);
	expect("slice inside end", p_text_slice(0, 2), 999);
	expect("slice inside emoji", p_text_slice(6, 9), 999);
	expect("slice reversed", p_text_slice(3, 1), 999);
	expect("slice past end", p_text_slice(0, 11), 999);
	expect("slice equal", p_text_slice_equal(), 1);

	/* T14, K7: validation of Unicode Table 3-7. */
	expect("utf8 empty", p_utf8_len(NULL, 0), 0);
	expect("utf8 ascii", utf8("hello"), 5);
	expect("utf8 two", utf8("\xc2\x80\xdf\xbf"), 4);
	expect("utf8 three", utf8("\xe0\xa0\x80\xed\x9f\xbf\xee\x80\x80\xef\xbf\xbf"), 12);
	expect("utf8 four", utf8("\xf0\x90\x80\x80\xf4\x8f\xbf\xbf"), 8);
	expect("utf8 nul", p_utf8_len((const uint8_t *)"a\0b", 3), 3);
	expect("utf8 overlong two", utf8("\xc0\x80"), 999);
	expect("utf8 overlong c1", utf8("\xc1\xbf"), 999);
	expect("utf8 overlong three", utf8("\xe0\x9f\xbf"), 999);
	expect("utf8 overlong four", utf8("\xf0\x8f\xbf\xbf"), 999);
	expect("utf8 surrogate", utf8("\xed\xa0\x80"), 999);
	expect("utf8 above max", utf8("\xf4\x90\x80\x80"), 999);
	expect("utf8 f5", utf8("\xf5\x80\x80\x80"), 999);
	expect("utf8 ff", utf8("\xff"), 999);
	expect("utf8 lone continuation", utf8("a\x80"), 999);
	expect("utf8 truncated two", utf8("a\xc3"), 999);
	expect("utf8 truncated four", utf8("\xf0\x9f\x98"), 999);
	expect("utf8 bad continuation", utf8("\xe2\x82\x41"), 999);
	expect("utf8 bad tail", utf8("\xf0\x9f\x98\xc0"), 999);
	expect("utf8 prefix only", p_utf8_len((const uint8_t *)"\xc3\xa9\xc3", 2), 2);

	/* T14, B7, K8: slicing validated text. */
	const uint8_t text[] = {'a', 0xc3, 0xa9, 'b'};
	expect("validated slice", p_utf8_slice(text, 4, 1, 3), 1);
	expect("validated other", p_utf8_slice(text, 4, 0, 1), 2);
	expect("validated inside", p_utf8_slice(text, 4, 2, 3), 3);
	expect("validated invalid", p_utf8_slice(text, 2, 0, 1), 4);

	return failures != 0;
}
