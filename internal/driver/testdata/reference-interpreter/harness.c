#include <inttypes.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

extern uint8_t record_decode(const uint8_t *, size_t, uint32_t, const uint8_t **, size_t *);
extern int64_t fixture_arithmetic(uint8_t, int64_t, int64_t);
static bool run_milestone_test(size_t index);

void fixture_observe(uint8_t event) {
    printf("%s %u\n", event == 3 ? "cleanup" : "effect", (unsigned)event);
    fflush(stdout);
}

static int decode(const char *hex, uint32_t limit) {
    uint8_t region[64] = {0};
    uint8_t *input = region + 1;
    size_t count = 0;
    if (strcmp(hex, "null") == 0) {
        input = NULL;
    } else {
        size_t digits = strlen(hex);
        count = digits / 2;
        if (digits % 2 != 0 || count > sizeof(region) - 1) return 2;
        for (size_t i = 0; i < count; ++i) {
            char pair[] = {hex[2 * i], hex[2 * i + 1], 0};
            input[i] = (uint8_t)strtoul(pair, NULL, 16);
        }
    }

    uint8_t sentinel = 0;
    const uint8_t *out = &sentinel;
    size_t length = UINT64_C(0x1122334455667788);
    uint8_t status = record_decode(input, count, limit, &out, &length);
    printf("status u8 %u\n", (unsigned)status);
    if (status != 0) {
        if (out != &sentinel || length != UINT64_C(0x1122334455667788)) return 3;
        printf("decode Err DecodeError %u\n", (unsigned)status - 1);
        return 0;
    }

    // Establish the I23 pairing before reading any returned address.
    for (size_t i = 1; input != NULL && i <= count + 1; ++i) {
        if (out == region + i && length <= count + 1 - i) {
            printf("decode Ok View<Bytes> input %zu %zu ", i, length);
            for (size_t j = 0; j < length; ++j) printf("%02x", (unsigned)out[j]);
            puts("");
            return 0;
        }
    }
    puts("unavailable: the returned address does not pair with the input");
    return 4;
}

int main(int argc, char **argv) {
    if (argc == 3 && strcmp(argv[1], "test") == 0) {
        if (!run_milestone_test(strtoul(argv[2], NULL, 10))) return 2;
        puts("return ()");
        return 0;
    }
    if (argc == 4 && strcmp(argv[1], "decode") == 0) {
        return decode(argv[2], (uint32_t)strtoul(argv[3], NULL, 10));
    }
    if (argc == 5 && strcmp(argv[1], "arithmetic") == 0) {
        uint8_t which = (uint8_t)strtoul(argv[2], NULL, 10);
        int64_t x = strtoll(argv[3], NULL, 10), y = strtoll(argv[4], NULL, 10);
        uint64_t bits = (uint64_t)fixture_arithmetic(which, x, y);
        printf("return i64 %016" PRIx64 "\n", bits);
        return 0;
    }
    return 2;
}
