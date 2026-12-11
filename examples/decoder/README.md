# decoder

A bounded decoder for a frame: a four-byte big-endian length, a one-byte
kind, then the payload. It never allocates, and the payload it returns is
a view of the input.

Shows:

- `Result<T, E>` with an enum error, and `?` to return an error to the
  caller;
- `load_be`, `checked_slice` and `checked_add`, which report a short input
  as a value instead of trapping;
- a returned view tied to its input, `View<Bytes> from src`;
- `@noalloc` on the public entry.

Source: [`src/frame.pert`](src/frame.pert), six `@test` functions: the
payload, each error and the limit boundary.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/decoder "$work/decoder"
cd "$work/decoder"
pert plan --write-lock
pert check
pert test
```
