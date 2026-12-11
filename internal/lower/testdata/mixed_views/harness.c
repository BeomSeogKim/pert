#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

extern uint64_t mixed_views(void *);

static void *allocate(void *identity, size_t size) {
    (void)identity;
    return malloc(size);
}

static void release(void *identity, void *data, size_t size) {
    (void)identity;
    (void)size;
    free(data);
}

int main(void) {
    char identity = 'i';
    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &identity, allocate, release };
    uint64_t r = mixed_views(&allocator);
    if (r != 1111) {
        fprintf(stderr, "views %llu\n", (unsigned long long)r);
        return 1;
    }
    printf("ok\n");
    return 0;
}
