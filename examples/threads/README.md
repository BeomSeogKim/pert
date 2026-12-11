# threads

Scoped threads over the two halves of one array.

Shows:

- `split_write`, which turns one `write` slice into two disjoint `write`
  slices, `left` and `right`, for the length of its block;
- `thread::spawn(t, f(args)) as task { ... } else (err) { ... }`, which
  runs a call on a new thread, with the handler for a thread that cannot
  start;
- `thread::join`, which returns the worker's result; both threads are
  joined before the halves end, so the array is whole again afterwards;
- the `Threads` grant: a `@test` function takes `threads: read Threads`.

Source: [`src/split.pert`](src/split.pert), three `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/threads "$work/threads"
cd "$work/threads"
pert plan --write-lock
pert check
pert test
```
