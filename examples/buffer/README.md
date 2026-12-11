# buffer

Owned buffers under an `Allocator` grant.

Shows:

- the `Allocator` grant: only a function that holds `a: read Allocator`
  can call `alloc_bytes`, and a `@test` function takes the grant as a
  parameter;
- `Buffer`, uniquely owned bytes with a `.bytes` place, read and written by
  index and iterated with `for`;
- implicit cleanup at scope exit and when replacing a variable that owns
  a `Buffer`;
- `move(b)` to hand a buffer on, a `read Buffer` parameter to borrow one,
  and `drop(move(b))` to release one early.

`pert query releases buffer::text::combined_checksum` lists the release
sites the compiler derived, including the early `?` return after the
second allocation fails. The runtime tests check buffer contents,
checksums, replacement results and the length of an empty copy.

Source: [`src/text.pert`](src/text.pert), six `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/buffer "$work/buffer"
cd "$work/buffer"
pert plan --write-lock
pert check
pert test
```
