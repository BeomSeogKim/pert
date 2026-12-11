// Instrument the system grant in the generated pert test entry (A9, G19).
// The two cells have distinct addresses and survive to the end of the process.
#include <stdio.h>
#include <stdlib.h>

static unsigned char values[2][2];
static const size_t lengths[] = {2, 1};
static const unsigned char first_bytes[] = {65, 90};
static const size_t fail_at = KVLOG_FAIL_AT;
static size_t requests;
static size_t releases;

static void fail(const char *message) {
    fprintf(stderr, "%s (requests=%zu, releases=%zu)\n",
            message, requests, releases);
    abort();
}

static void *kvlog_allocate(size_t length) {
    if (releases != 0 || requests >= 2 || length != lengths[requests]) {
        fail("unexpected allocation request");
    }
    size_t slot = requests++;
    return requests == fail_at ? NULL : values[slot];
}

static void kvlog_release(void *data) {
    size_t live = (fail_at == 0 ? requests : fail_at - 1);
    if (requests != (fail_at == 1 ? 1 : 2) || releases >= live) {
        fail("unexpected release");
    }
    size_t slot = live - releases - 1;
    if (data != values[slot] || values[slot][0] != first_bytes[slot]) {
        fail("wrong buffer or release order");
    }
    releases++;
}

static int kvlog_test_main(int argc, char **argv);

int main(int argc, char **argv) {
    int status = kvlog_test_main(argc, argv);
    if (status != 0) {
        return status;
    }
    if (requests != (fail_at == 1 ? 1 : 2) ||
        releases != (fail_at == 0 ? 2 : fail_at - 1)) {
        fail("wrong final allocation or release count");
    }
    return 0;
}

#define malloc kvlog_allocate
#define free kvlog_release
#define main kvlog_test_main
