#include <stddef.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

extern void cleanup_normal(void *);
extern void cleanup_trapping(void *);
extern void cleanup_allocation_failure(void *);
extern void cleanup_threaded(void *);

static pthread_t parent;

static void *allocate(void *identity, size_t size) {
    if (size != 1) abort();
    return *(const char *)identity == 'i' ? malloc(size) : NULL;
}

static void release(void *identity, void *data, size_t size) {
    if (*(const char *)identity != 'i' || size != 1) abort();
    if (write(1, data, 1) != 1) abort();
    free(data);
}

static void release_threaded(void *identity, void *data, size_t size) {
    if (size != 1) abort();
    char byte = *(const char *)data;
    if (byte >= 'A' && byte <= 'F' && pthread_equal(pthread_self(), parent)) abort();
    release(identity, data, size);
}

void replacement_evaluated(void) {
    if (write(1, "!", 1) != 1) abort();
}

void worker_observed(unsigned char byte) {
    if (byte != 'x' || write(1, "w", 1) != 1) abort();
}

int main(int argc, char **argv) {
    char identity = 'i';
    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &identity, allocate, release };
    if (argc == 1) cleanup_normal(&allocator);
    else if (strcmp(argv[1], "trap") == 0) cleanup_trapping(&allocator);
    else if (strcmp(argv[1], "threaded") == 0) {
        parent = pthread_self();
        allocator.release = release_threaded;
        void *grant = &allocator;
        cleanup_threaded(&grant);
    }
    else {
        identity = 'f';
        cleanup_allocation_failure(&allocator);
    }
    return 0;
}
