#include <stddef.h>
#include <stdlib.h>
#include <unistd.h>

extern void cleanup_try_projections(void *);

static void print_byte(const void *data) {
    if (write(1, data, 1) != 1) abort();
}

void mark(void) {
    print_byte("!");
}

static void *allocate(void *identity, size_t size) {
    if (size != 1) abort();
    ++*(size_t *)identity;
    return malloc(size);
}

static void release(void *identity, void *data, size_t size) {
    if (size != 1 || *(size_t *)identity == 0) abort();
    --*(size_t *)identity;
    print_byte(data);
    free(data);
}

int main(void) {
    size_t live = 0;
    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &live, allocate, release };
    cleanup_try_projections(&allocator);
    if (live != 0) abort();
    return 0;
}
