#include <assert.h>
#include <errno.h>
#include <pthread.h>
#include <sched.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

extern uint32_t run_fixture(bool early);
extern uint32_t propagated_fixture(bool early);
extern uint8_t function_value_fixture(void);
extern uint32_t split_fixture(uint64_t at);
extern uint64_t split_read_fixture(uint64_t at);
extern uint8_t leave_fixture(void);
extern uint8_t view_fixture(void);
extern uint8_t result_fixture(void);
extern uint32_t joined_fixture(void);
extern uint8_t joined_large_fixture(void);
extern uint8_t unit_on_error_fixture(void);
extern void owned_payload_fixture(void *allocator);
extern void borrowed_payloads_fixture(void *allocator);
extern void joined_payloads_fixture(void *allocator);
extern void trap_fixture(void);
extern uint32_t never_fixture(bool early);
extern uint8_t split_control(uint8_t reach);

static pthread_t parent;
static bool fail_reservation;
static bool wait_for_never_join;
static _Atomic bool never_join_entered;
static _Atomic unsigned reservations, arguments, workers, joins;
static _Atomic unsigned allocations, releases[12];

static void *allocate_payload(void *identity, size_t size) {
    assert(identity == &allocations && size == 1);
    atomic_fetch_add(&allocations, 1);
    return malloc(size);
}

static void release_payload(void *identity, void *data, size_t size) {
    assert(identity == &allocations && size == 1);
    uint8_t byte = *(uint8_t *)data;
    assert(byte >= 'A' && byte <= 'L');
    bool in_worker = !pthread_equal(pthread_self(), parent);
    assert(in_worker == (byte <= 'B' && !fail_reservation));
    unsigned previous = atomic_fetch_add(&releases[byte - 'A'], 1);
    assert(previous == (unsigned)(byte <= 'B' && fail_reservation));
    free(data);
}

int fixture_pthread_create(pthread_t *thread, const pthread_attr_t *attr,
                           void *(*start)(void *), void *arg) {
    atomic_fetch_add(&reservations, 1);
    if (fail_reservation) return EAGAIN;
    return pthread_create(thread, attr, start, arg);
}

int fixture_pthread_join(pthread_t thread, void **result) {
    if (wait_for_never_join) atomic_store(&never_join_entered, true);
    int status = pthread_join(thread, result);
    if (status == 0) atomic_fetch_add(&joins, 1);
    return status;
}

uint32_t note_argument(uint32_t n) {
    assert(pthread_equal(parent, pthread_self()));
    assert(atomic_load(&reservations) > atomic_load(&arguments));
    atomic_fetch_add(&arguments, 1);
    return n;
}
uint32_t note_worker(uint32_t n) {
    assert(!pthread_equal(parent, pthread_self()));
    assert(atomic_load(&arguments) > atomic_load(&workers));
    // Let the never worker trap only after the parent enters the native join.
    while (wait_for_never_join && !atomic_load(&never_join_entered)) sched_yield();
    atomic_fetch_add(&workers, 1);
    return n * 2;
}

int main(int argc, char **argv) {
    parent = pthread_self();
    if (argc > 1 && strcmp(argv[1], "trap") == 0) {
        trap_fixture();
        return 1;
    }
    if (argc > 1 && strcmp(argv[1], "never") == 0) {
        wait_for_never_join = true;
        never_fixture(false);
        return 1;
    }
    if (argc > 1 && strcmp(argv[1], "never-edges") == 0) {
        fail_reservation = true;
        assert(never_fixture(false) == 99);
        assert(atomic_load(&reservations) == 1 && atomic_load(&arguments) == 0 && atomic_load(&joins) == 0);
        fail_reservation = false;
        assert(never_fixture(true) == 33);
        assert(atomic_load(&reservations) == 2 && atomic_load(&arguments) == 0 && atomic_load(&joins) == 1);
        return 0;
    }
    assert(run_fixture(false) == 29);
    assert(atomic_load(&reservations) == 1 && atomic_load(&arguments) == 1 && atomic_load(&workers) == 1);

    assert(run_fixture(true) == 33);
    assert(atomic_load(&reservations) == 2 && atomic_load(&arguments) == 1 && atomic_load(&workers) == 1);
    assert(atomic_load(&joins) == 2);

    fail_reservation = true;
    assert(run_fixture(false) == 99);
    assert(atomic_load(&reservations) == 3 && atomic_load(&arguments) == 1 && atomic_load(&workers) == 1);
    assert(atomic_load(&joins) == 2);
    fail_reservation = false;

    assert(propagated_fixture(true) == 33);
    assert(atomic_load(&reservations) == 4 && atomic_load(&arguments) == 1 && atomic_load(&workers) == 1);
    assert(atomic_load(&joins) == 3);
    assert(propagated_fixture(false) == 29);
    assert(atomic_load(&reservations) == 5 && atomic_load(&arguments) == 2 && atomic_load(&workers) == 2);
    assert(function_value_fixture() == 7);

    assert(split_fixture(0) == 222);
    assert(split_fixture(1) == 221);
    assert(split_fixture(3) == 111);
    assert(split_fixture(4) == 99);
    assert(split_read_fixture(1) == 232244);
    assert(split_read_fixture(2) == 331344);
    assert(split_read_fixture(4) == 0);
    fail_reservation = true;
    assert(split_read_fixture(1) == 4);
    fail_reservation = false;
    assert(leave_fixture() == 6);
    assert(view_fixture() == 9);
    assert(result_fixture() == 4);
    assert(joined_fixture() == 4445);
    assert(joined_large_fixture() == 1);
    assert(unit_on_error_fixture() == 6);
    assert(split_control(0) == 6 && split_control(1) == 7);

    struct {
        void *identity;
        void *(*allocate)(void *, size_t);
        void (*release)(void *, void *, size_t);
    } allocator = { &allocations, allocate_payload, release_payload };
    owned_payload_fixture(&allocator);
    fail_reservation = true;
    owned_payload_fixture(&allocator);
    fail_reservation = false;
    borrowed_payloads_fixture(&allocator);
    joined_payloads_fixture(&allocator);
    assert(atomic_load(&allocations) == 14);
    for (unsigned i = 0; i < 12; ++i) {
        assert(atomic_load(&releases[i]) == (i < 2 ? 2u : 1u));
    }
    return 0;
}
