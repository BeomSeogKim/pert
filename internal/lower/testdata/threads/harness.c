#include <assert.h>
#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stdint.h>
#include <string.h>

extern uint32_t run_fixture(bool early);
extern uint32_t propagated_fixture(bool early);
extern uint8_t function_value_fixture(void);
extern uint32_t split_fixture(uint64_t at);
extern uint8_t leave_fixture(void);
extern uint8_t view_fixture(void);
extern uint8_t result_fixture(void);
extern uint32_t joined_fixture(void);
extern uint8_t unit_on_error_fixture(void);
extern void trap_fixture(void);
extern uint8_t split_control(uint8_t reach);

static pthread_t parent;
static bool fail_reservation;
static _Atomic unsigned reservations, arguments, workers, joins;

int fixture_pthread_create(pthread_t *thread, const pthread_attr_t *attr,
                           void *(*start)(void *), void *arg) {
    atomic_fetch_add(&reservations, 1);
    if (fail_reservation) return EAGAIN;
    return pthread_create(thread, attr, start, arg);
}

int fixture_pthread_join(pthread_t thread, void **result) {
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
    atomic_fetch_add(&workers, 1);
    return n * 2;
}

int main(int argc, char **argv) {
    parent = pthread_self();
    if (argc > 1 && strcmp(argv[1], "trap") == 0) {
        trap_fixture();
        return 1;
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
    assert(leave_fixture() == 6);
    assert(view_fixture() == 9);
    assert(result_fixture() == 4);
    assert(joined_fixture() == 4445);
    assert(unit_on_error_fixture() == 6);
    assert(split_control(0) == 6 && split_control(1) == 7);
    return 0;
}
