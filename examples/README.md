# Examples

Small Pert packages that show what stage 0 supports. Each is a package of
its own, with a plan, sources and `@test` functions, and each passes
`pert check` and `pert test`. `TestExamples` in
[`internal/driver/examples_test.go`](../internal/driver/examples_test.go)
runs all of them (format check, `check`, native `test` in the debug
configuration, `run` of an executable and `bench` of a benchmark), so an
example cannot drift from the compiler.

| Example | Shows |
| --- | --- |
| [`decoder`](decoder/README.md) | A bounded, non-allocating decoder: `Result`, `?`, checked arithmetic, a returned view |
| [`framer`](framer/README.md) | A batch decoder with a moved receive buffer, scoped workers over frame views, nested `Result` and target-specific frame kinds |
| [`kvlog`](kvlog/README.md) | An append-only log with owned buffers, a large fixed index, verified allocation-free lookups and policy fixtures |
| [`ring`](ring/README.md) | A ring buffer: a struct with an array field, `write` parameters, field and element assignment, iteration |
| [`callback`](callback/README.md) | C-callable exports, one taking a C callback; function values; a C harness |
| [`threads`](threads/README.md) | Scoped threads over the two halves of one array: `split_write`, `thread::spawn`, `thread::join` |
| [`chars`](chars/README.md) | `char`: literal patterns, ordering, a small scanner |
| [`policy`](policy/README.md) | A project rule file with two rules and their pass and fail fixtures |
| [`buffer`](buffer/README.md) | An owned `Buffer` under an `Allocator` grant, released implicitly |
| [`wordcount`](wordcount/README.md) | An executable that prints through C `puts`, and a benchmark that compares two implementations |

## Running an example

From the root of this repository, build `pert` and point it at a toolchain
copy, as described in
[Using the stage-0 toolchain](../README.md#using-the-stage-0-toolchain):

```sh
go build ./cmd/pert
export PATH="$PWD:$PATH"
work=$(mktemp -d)
cp -R internal/driver/testdata/milestone "$work/"
export PERT_TOOLCHAIN_ROOT="$work/milestone/toolchain"
```

Then work on a copy of the example, never in the repository's tree. The
examples hold no lock, because a lock pins the digests of the toolchain on
your machine; write it first:

```sh
cp -R examples/decoder "$work/decoder"
cd "$work/decoder"
pert plan --write-lock
pert check
pert test
```

`pert test` starts with `result 1.1 test passed`, includes one `item`
record per test and finishes with an `end` record. `pert fmt --check`
reports whether the sources are canonical.

## Adding an example

Add a directory with `build.plan.json`, `src/`, `@test` functions and a
`README.md`; `TestExamples` picks it up. Format it with `pert fmt`. If an
example needs a construct that stage 0 reports as `TOOL.0015` (see
[What stage 0 does not do yet](../README.md#what-stage-0-does-not-do-yet)),
leave the construct out and do not work around the report.
