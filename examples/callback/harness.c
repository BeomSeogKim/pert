// Links against libcallback.a and calls both exports from C.
#include <stdint.h>
#include <stdio.h>

uint32_t pert_clamp_add(uint32_t a, uint32_t b, uint32_t ceiling);
uint32_t pert_fold(uint32_t (*cb)(uint32_t), uint32_t start, uint32_t rounds);

static uint32_t add_three(uint32_t x) { return x + 3; }
static uint32_t double_it(uint32_t x) { return x * 2; }

static int expect(const char *what, uint32_t got, uint32_t want) {
    if (got == want) {
        return 0;
    }
    fprintf(stderr, "%s: got %u, want %u\n", what, got, want);
    return 1;
}

int main(void) {
    int failures = 0;
    failures += expect("clamp_add", pert_clamp_add(8, 9, 10), 10);
    failures += expect("fold add_three", pert_fold(add_three, 1, 4), 13);
    failures += expect("fold double_it", pert_fold(double_it, 1, 5), 32);
    failures += expect("fold zero rounds", pert_fold(double_it, 9, 0), 9);
    return failures == 0 ? 0 : 1;
}
