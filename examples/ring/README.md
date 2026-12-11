# ring

A fixed-capacity ring buffer of `u32` that keeps the newest four values.
Pushing onto a full ring overwrites the oldest one.

Shows:

- a struct with an array field, built with named fields;
- `write` and `read` parameters, assignment to a field (`r.head = ...`),
  to an element (`r.items[tail] = ...`) and compound assignment;
- `Option` as a return value;
- `for` over a slice of an array field (`r.items[..]`) with `break`, and
  over a range.

Source: [`src/ring.pert`](src/ring.pert), three `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/ring "$work/ring"
cd "$work/ring"
pert plan --write-lock
pert check
pert test
```
