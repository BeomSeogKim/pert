# 07. Threads and sharing

This chapter specifies scoped threads, what may cross between them, and
atomics.

## Scoped OS threads

- **H1.** `thread::spawn(grant, worker(args)) as task { parent } else (error) {
  failure }` requires a `Threads` grant and a named free worker function; it
  reserves one native thread before evaluating the worker's arguments, and runs
  only `failure`, with a typed `ThreadError`, when the reservation fails.
- **H2.** On success the initiating thread evaluates and transfers the
  arguments in ordinary call order, starts the worker, and executes `parent`
  with one scope-bound join handle; on a failed reservation no worker argument
  is evaluated, moved or borrowed; if evaluating an argument exits normally by
  propagation or control transfer before dispatch, the reserved thread is
  released, the cleanup of I5 runs, and neither the worker nor either block is
  entered.
- **H3.** A handle cannot escape, enter an aggregate, be copied or cross
  threads; `thread::join(move(task))` waits for completion and transfers the
  worker's exact return value once.
- **H4.** Every normal exit of `parent` explicitly joins a worker with a
  non-unit result; a remaining unit worker is joined implicitly before its
  borrowed storage is released, also on `return`, `break` and error
  propagation.
- **H5.** Joining a worker that returns `Result` transfers the handling
  obligation; a trap executed in any thread terminates the whole process under
  E11 to E13.
- **H6.** v0 has no detach, no forced cancellation and no user-declared
  thread-local storage.

## Transfer and sharing

- **H7.** The checker classifies every type structurally as transferable by
  ownership and as shareable by shared borrow, and a rejection names the first
  failing field, variant or capability.
- **H8.** Scalars and named function values are both; an aggregate needs
  eligible components in every possible variant; raw pointers and join handles
  are neither in safe code.
- **H9.** A shared loan or view sent to a worker needs a shareable referent and
  an origin that lives through the join; an exclusive loan needs a transferable
  referent and excludes the parent from the lent part through the join.
- **H10.** A joined return value that contains a view obeys the worker's
  single-origin declaration and keeps the source loan alive through every later
  use.
- **H11.** The immutable `Args` and `EnvRead` snapshots, `Clock`, `Threads` and
  the process-lifetime `Allocator` may be borrowed across threads; every other
  grant and native handle is confined to one thread until its platform contract
  classifies it.
- **H12.** `Buffer` ownership may transfer and its bytes may be shared
  immutably; an allocator backing a transferable `Buffer` supports paired
  release from any thread, and an embedding that cannot guarantee this cannot
  construct that `Buffer`.
- **H13.** Safe code admits no unordered conflicting accesses to overlapping
  storage where at least one access writes and either is non-atomic, provided
  trusted boundaries satisfy their declared contracts.

## Atomics and synchronization

- **H14.** `AtomicU32` is a built-in shareable cell constructed by
  `atomic_u32(initial)` and accessed concurrently only through `atomic_load`,
  `atomic_store` and `atomic_fetch_add`; `fetch_add` returns the previous value
  and wraps modulo 2^32; its representation cannot be duplicated with `copy`
  (O2).
- **H15.** An ordering argument is a compile-time constant of type
  `AtomicOrdering` (K16) from the operation's permitted set: a load takes
  `Relaxed`, `Acquire` or `SeqCst`; a store takes `Relaxed`, `Release` or
  `SeqCst`; `fetch_add` takes `Relaxed`, `Acquire`, `Release`, `AcqRel` or
  `SeqCst`; anything else is an error.
- **H16.** The permitted operations follow the C++20 atomic ordering rules,
  including the per-cell modification order, release-sequence synchronization
  and the single total order of sequentially consistent operations; ordinary
  access never aliases the representation of a live cell.
- **H17.** Actions before a thread starts happen before the worker's entry, and
  the worker's actions happen before a successful join returns.
- **H22.** `drop(move(task))` on an unjoined handle of a unit worker performs
  the implicit join at once, with H9 and H17 holding before execution
  continues; dropping an unjoined non-unit handle is an error (F2).

## Costs, platforms, tests, rules

- **H18.** Reserving and spawning may allocate and never satisfy `@noalloc`;
  join summaries include adapter and cleanup costs; a worker's contract covers
  only its own invocation.
- **H19.** The Linux and macOS adapters use native thread creation and a
  blocking join; Windows uses a native thread and a waitable handle; a join has
  no deadline, and a runner timeout terminates the isolated process without
  returning a live loan.
- **H20.** A test starts threads only with a `Threads` grant; the runner
  reports deadlines and observed outcomes; conformance accepts every outcome
  the memory model permits and promises no replay of scheduling.
- **H21.** Policy sees reachable `Threads` authority, resolved spawn and join
  operation IDs and explicitly trusted adapter sites under fact schema 1.0; it
  cannot infer a whole-program bound on threads.

## Example (informative)

The example is a statement fragment: the names it uses are bound in the
function around it.

`checksum` returns `usize`.

```
thread::spawn(threads, checksum(src)) as task {
    let sum = thread::join(move(task));
    consume(sum);
} else (err) {
    record_failure(err);
}
```
