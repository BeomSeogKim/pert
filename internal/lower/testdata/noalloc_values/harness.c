#include <stddef.h>
#include <stdlib.h>
#include <unistd.h>

extern void noalloc_values(void *);

void mark(void) {
    if (write(1, "!", 1) != 1) abort();
}

static void *allocate(void *identity, size_t size) {
    (void)identity;
    if (write(1, "+", 1) != 1) abort();
    return malloc(size);
}

static void release(void *identity, void *data, size_t size) {
    (void)identity;
    if (size != 1 || write(1, data, 1) != 1) abort();
    free(data);
}

int main(void) {
    char identity = 'i';
    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &identity, allocate, release };
    noalloc_values(&allocator);
    return 0;
}
