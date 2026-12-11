# wordcount

Counts the words of a text. A word is a maximal run of bytes above the
ASCII space.

Shows:

- an `executable` product: `fn main` returns `u8`, and `pert run` links and
  starts it;
- standard output through a C function: `main` is `@trusted` and calls
  `puts`, which the package's [`bindings.json`](bindings.json) declares
  under the plan's `bindings` entry;
- a J13 benchmark: the `@bench` function `bench_words` takes `read Bytes`
  and returns a `u64` checksum, and the plan names its fixture and digest,
  the expected checksum, the unit and the C20-C28 protocol (`warmup`,
  `samples`, `batch`, `margin`);
- a second implementation in [`alt/`](alt), a package of its own with the
  same benchmark ID, fixture and checksum, so that `pert bench --against`
  compares the two.

Stage 0 gives `main` no way to read its arguments (the `Args` grant has no
operation yet), so `main` counts the words of a built-in sentence and
prints the count. The fixture of the benchmark is
[`fixture.txt`](fixture.txt), a sentence of nine words repeated 200 times.

Sources: [`src/count.pert`](src/count.pert), three `@test` functions, and
[`alt/src/count.pert`](alt/src/count.pert), two.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/wordcount "$work/wordcount"
cd "$work/wordcount"
pert plan --write-lock
(cd alt && pert plan --write-lock)
pert test
pert run
pert bench
pert bench --against alt
```

`pert run` prints `4` and ends with `result 1.1 run exited_zero`; the
record carries the digest and the byte count of the output, not the text.
`pert bench` ends its first record with `measured` when the checksum
matched. With `--against alt` it reports `compared` or `inconclusive`; the
ratio and the verdict depend on the machine.
