# callback

C-callable exports, one of which takes a C callback pointer.

Shows:

- `@export("name")` functions that C links against, in a static library;
- a callback parameter written `extern(C) fn(u32) -> u32` and called from
  Pert under `@trusted`;
- a language function value (`fn(u32) -> u32`) passed to an ordinary
  function and called through the value;
- `checked_add` for a saturating add.

A C callback pointer and a language function value are different types, so
`fold` (tested here) and `fold_c` (the export) repeat one loop. `pert test`
cannot pass a C function to an export; [`harness.c`](harness.c) does.

Source: [`src/entry.pert`](src/entry.pert), four `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/callback "$work/callback"
cd "$work/callback"
pert plan --write-lock
pert check
pert test
```

To call the exports from C (arm64 macOS, Xcode command line tools), build
the library and link the harness against it:

```sh
pert build
xcrun clang -target arm64-apple-macosx13.0 \
  harness.c \
  build/aarch64-apple-darwin/debug/libcallback.a -o harness
./harness; echo "exit $?"
```

The last line prints `exit 0` when every call returned the expected value.
