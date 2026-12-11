#include <assert.h>
#include <stdint.h>
#include <stdio.h>

extern uint32_t count_fixture(uint32_t n);
extern uint32_t fields_fixture(uint32_t n);
extern uint32_t single_fixture(void);
extern uint32_t transfer_fixture(void);
extern uint32_t bound_fixture(void);

int main(void) {
    for (int round = 0; round < 20; round++) {
        uint32_t total = count_fixture(100000);
        if (total != 300000) {
            fprintf(stderr, "count %u\n", total);
            return 1;
        }
    }
    uint32_t f = fields_fixture(50000);
    if (f != 100000 + 2 + 10 + 50020 + 7) {
        fprintf(stderr, "fields %u\n", f);
        return 1;
    }
    uint32_t s = single_fixture();
    if (s != 42 + 5 + 3 + 101) {
        fprintf(stderr, "single %u\n", s);
        return 1;
    }
    uint32_t t = transfer_fixture();
    if (t != 9 + 30 + 31) {
        fprintf(stderr, "transfer %u\n", t);
        return 1;
    }
    uint32_t b = bound_fixture();
    if (b != 1005 + 111 + 112) {
        fprintf(stderr, "bound %u\n", b);
        return 1;
    }
    printf("ok\n");
    return 0;
}
