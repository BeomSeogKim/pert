# Pert

Agents write lean, fast systems code under compiler-enforced rules.

Pert is a systems programming language designed for a time when AI coding
agents write most production code. It is free and open source.

## Status

Stage 0. A first compiler, written in Go, lives in this repository
(`cmd/pert`, `internal/...`). It checks a package against the language
rules and the project's own rules, formats sources, builds a static library
for arm64 macOS, runs a package's `@test` functions natively, and runs an
executable product and measures declared benchmarks (`pert run`,
`pert bench`). It covers only part of the language; see
[What stage 0 supports](#what-stage-0-supports) and
[What stage 0 does not do yet](#what-stage-0-does-not-do-yet).

The specification in [`spec/`](spec/README.md) is a draft: its chapters are
written and checked against one another, and the points that are still open
are listed there. The draft can be checked with
`python3 tools/check-spec.py`.

Work starts on arm64 macOS. Linux and Windows follow. Today the compiler
checks code for Linux and Windows targets but builds and runs only on
arm64 macOS.

## Goals

1. **Clear for an agent to work in.** A problem shows up as fast as a compile
   error, and the toolchain enforces many rules the way lints do.
2. **Lean and fast.** Compiled programs need no mandatory runtime. Rust is the
   reference point: the target is equal or better speed and resource use.
   The speed of compiled programs has not been measured yet.
3. **Project rules break the build.** A project writes its own rules, and a
   violation fails at compile or build time instead of in a hook or a test.

Planned for later: building applications without a heavy framework, and a
compiler written in Pert itself.

## Using the stage-0 toolchain

This section is for people and for coding agents alike. Every command in it
runs as shown from the root of this repository, in one shell, in order.
[`docs/stage0.md`](docs/stage0.md) continues it with a walkthrough of the
complete example package.

### Build

Requirements: Go 1.27 or later. `pert build` also needs the Xcode command
line tools (`xcrun`, `clang`, `ar`) and the macOS SDK; it was tested on
arm64 macOS.

```sh
go build ./cmd/pert
export PATH="$PWD:$PATH"
```

`go build` writes the binary `pert` to the repository root, where git
ignores it.

### The toolchain directory

A package names a toolchain in its plan, and `pert` looks for that toolchain
at `$PERT_TOOLCHAIN_ROOT` when the variable is set, otherwise at
`$HOME/.pert/toolchains/<name>` (spec J37). A toolchain directory holds:

- `components.json`, a JSON object that maps each component name to its
  directory, relative to the toolchain root; `compiler` is required.
- one directory per component, for example `bin/`.
- `targets/<id>/`, one directory per target, for example
  `targets/aarch64-apple-darwin/descriptor.json`.
- optionally `VERSION`, an informational version string.

Stage 0 verifies the digest of each component and target directory
against the lock, then reads the pinned [target files](docs/target-files.md)
for checking. The repository has an example toolchain, named `milestone`, in
`internal/driver/testdata/milestone/toolchain`. Work on a copy of it, never
in the repository's test data:

```sh
work=$(mktemp -d)
cp -R internal/driver/testdata/milestone "$work/"
export PERT_TOOLCHAIN_ROOT="$work/milestone/toolchain"
```

### A minimal package

A package is a directory with a plan, `build.plan.json`, a lock,
`build.lock.json`, and its sources under `src/` (spec chapter 11). A
module's path is the package name followed by the file's path under `src/`:
`src/math.pert` in package `hello` is the module `hello::math`.

```sh
mkdir -p "$work/hello/src"
cd "$work/hello"
cat > build.plan.json <<'EOF'
{
  "schema": "1.0",
  "package": "hello",
  "products": [
    { "kind": "static_library", "name": "hello", "entry": "hello::math" }
  ],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone"
}
EOF
cat > src/math.pert <<'EOF'
@export("hello_add")
fn add(a: u32, b: u32) -> u32 {
    return a + b;
}
EOF
```

The lock pins the digests of the toolchain's components and target
descriptors, and of the package's binding files. `pert plan --write-lock`
writes it from the plan and the installed toolchain (spec J36); no other
command writes it. Run it again whenever the toolchain, the targets or the
binding files change (see [Locks](docs/stage0.md#locks)):

```console
$ pert plan --write-lock | head -1
result 1.1 plan resolved
$ ls
build.lock.json
build.plan.json
src
```

Now check and build the package:

```console
$ pert check | head -1
result 1.1 check satisfied
$ pert build | head -1
result 1.1 build built
$ ls build/aarch64-apple-darwin/debug
libhello.a
obj
$ nm build/aarch64-apple-darwin/debug/libhello.a | grep hello_add | cut -c18-
T _hello_add
```

### Commands

Each command works on the package in the current directory. By default it
prints compact text: one tab-separated record per line, the first of which
is `result <schema> <command> <outcome>`, the last `end`. With `--json` it
prints the same result as one JSON object (spec chapter 16). The exit status
follows from the outcome.

| Command | Outcome | Exit |
| --- | --- | --- |
| `pert check [--config debug\|release]` | `satisfied` | 0 |
| | `violated`: a syntax, type or rule error | 1 |
| | `unsupported`: the source uses a construct that stage 0 does not support (`TOOL.0015`) | 2 |
| | `invalid_invocation`: an unknown argument, an invalid plan, or a plan and lock that disagree | 2 |
| | `missing_prerequisite`: no lock, no toolchain, or a digest that differs from the lock | 2 |
| | `internal_failure`: the package has dependencies | 3 |
| `pert build [--config debug\|release]` | `built`: writes `build/<target>/<config>/lib<name>.a` | 0 |
| | `violated`, `unsupported`, as for `check` | 1, 2 |
| | `build_failed`: a product kind stage 0 cannot build, or emission or linking failed | 1 |
| | `invalid_invocation`: as for `check`, including an absent entry module or an executable entry without `fn main` | 2 |
| | `missing_prerequisite`, as for `check`, or no `xcrun`, `clang` or SDK | 2 |
| `pert test [--config debug\|release] [ID...]` | `passed`: builds and runs the selected `@test` functions and compile fixtures natively | 0 |
| | `failed`: a test failed or timed out, an ID matched nothing, or the package has no tests | 1 |
| | `incomplete`: no failure, but a test was skipped or unavailable | 2 |
| | `violated`, `unsupported`, `missing_prerequisite`, `build_failed`: the package did not check or build, as for `check` and `build` | 1, 2 |
| | `invalid_invocation`: an unknown argument, a malformed ID, or an invalid plan such as an unknown deadline key | 2 |
| `pert fmt [--check] [file...]` | `canonical`: every file is canonical, or was rewritten | 0 |
| | `not_canonical` (with `--check`) or `syntax_error` | 1 |
| | `invalid_invocation` | 2 |
| `pert plan [--write-lock]` | `resolved`: prints the plan with its defaults and the digest of every input; with `--write-lock`, first writes `build.lock.json` | 0 |
| | `invalid_invocation`: an unknown argument, an invalid plan, or a plan and lock that disagree | 2 |
| | `missing_prerequisite`: no lock (without `--write-lock`), a declared file that is absent, or (with `--write-lock`) no toolchain | 2 |
| | `internal_failure`: the package has dependencies | 3 |
| `pert query KIND SELECTOR` | `answered`: the rows of the answer | 0 |
| | `absent`: nothing matches the selector | 1 |
| | `unavailable`: the evidence for a singleton lookup is unavailable | 2 |
| | `invalid_invocation`: an unknown kind, or a missing or malformed selector | 2 |
| `pert explain CODE` or `OCCURRENCE` | `explained` | 0 |
| | `absent`: the code or the occurrence is unknown | 1 |
| `pert run [PRODUCT] [-- ARGS...]` | `exited_zero`: the selected executable returned zero | 0 |
| | `exited_nonzero`, `trapped`, `abnormal`, `timeout`: the child ended without a successful exit | 1 |
| | `launch_failed`: an attempted launch could not start the executable | 2 |
| `pert bench [ID...]` | `measured`: every checksum matched in a single build | 0 |
| | `compared`, `inconclusive`: paired measurements used the plan's margin where declared | 0 |
| | `checksum_mismatch`: a benchmark returned an unexpected checksum | 1 |
| `pert guide` | `internal_failure`: not implemented yet | 3 |

`check`, `build`, `run`, `test` and `bench` default to `--config debug`. `fmt` without files
formats every module of the plan except fixture sources; with `--check` it
reports and changes nothing. `plan` without `--write-lock` reads the lock
but does not compare it with the installed toolchain. All five commands
that perform checking verify the lock against the installed toolchain.

`run` selects the sole executable product by default. With several
executables, pass its exact product name. Put child arguments after `--`
and tool options, including `--json`, before it. The child runs in the
package directory. `--timeout-ms N` sets its deadline in milliseconds
(default 10000). The result carries the exit value or termination evidence
and the digest and byte count of each captured stream.

`bench` selects all declared benchmark IDs by default. For a comparison,
`--against DIR` selects another locked package. `--against-config CONFIG`
sets the second configuration and may be used alone to compare two
configurations of the current package. `--seed N` takes a decimal unsigned
64-bit seed and defaults to 1. Both arms must agree on the plan-owned
measurement protocol, including the margin. `--instrument allocation`
requests allocation counters and gives the instrumented build a distinct
identity. The native harness has a 60-second deadline for each reply.

Most `pert query` kinds take a declaration or module ID such as
`app::codec::hot::decode`, or `--path P --digest D --offset N` for a position
in a source file.
`pert query type-at` uses a position to find the innermost recorded type.
`pert query ir` takes a function ID and shows its pre-optimization typed IR.
`pert query asm` takes a function ID and disassembles its private query object
on arm64 macOS using the selected configuration. Its address ranges are
relative to the object's text section. Inline origins are unavailable.
`pert query std` takes a qualified name. An installed toolchain can provide
offline query evidence through a pinned `stdlib` component. Its
`query.json` is a UTF-8 array with one record per qualified `name`. Each
record carries `declarations`, `signatures` and `examples` string arrays,
a `contracts` object with the operation's contract evidence, and a
`documentation` string. Without the catalog, `std` returns `unavailable`.

Run `pert query test-ids` without a selector to list the plan's test and
compile fixture IDs. `references` and `view-loans` have no row evidence
in stage 0, so they return `answered` with `end.complete=false` when
the subject is found.
`trusted-sites` lists every trusted declaration, unchecked operation and
foreign call under the selector; [`docs/site-identity.md`](docs/site-identity.md)
describes its rows. `pert explain TOOL.0015` prints a registry entry.

```console
$ pert check > /dev/null; echo "exit $?"
exit 0
$ pert check --json | head -c 48; echo
{"schema":"1.1","command":"check","selectors":[]
```

### Notes for coding agents

- Read results with `--json` and branch on `outcome` and the exit status;
  each diagnostic carries a `code` defined in
  [spec chapter 17](spec/17-diagnostic-registry.md).
- Run `pert fmt` before `pert check`: `check` reports the format state of
  the sources in the `plan` record.
- A `RULE.0001` diagnostic names the project rule, the subject that breaks
  it, a witness and the rule's `because` text.
- `TOOL.0015` ("... not supported in stage 0") is a limit of this compiler,
  not an error in the program. It makes `check` and `build` end with the
  outcome `unsupported` and exit status 2, ahead of `violated`. Rewrite the
  construct or leave it out.

### What stage 0 supports

The sources under `internal/driver/testdata/` and the tests that use them
are the evidence for each item.

- **Types and expressions.** Integers, floats, `bool`, `char`, arrays,
  slices, views, structs (named-field construction), enums whose variants
  carry several payloads, `Option` and `Result`, `@repr(C)` structs, and the
  layout queries `sizeof`, `alignof` and `offsetof`. A path that names
  only a type, a module or a built-in operation without a value form, used
  as a value (`let g = len;`), is `NAME.0001`.
- **Constants.** A constant of array or struct type lives in static storage,
  so a view of it, written `View<Bytes> from static`, stays valid after the
  function that formed it returns. `len` and element selection work in
  constant expressions, and a constant that depends on the target is
  evaluated for the target being built. The built-in scalar operations,
  such as `wrapping_add` and `checked_add`, and float arithmetic are
  evaluated in constant expressions.
- **Control flow.** `if`, `match` (with shared arms such as
  `E::A(x) | E::B(x)`, and integer, `char`, `bool` and unit patterns; a
  float or text literal is not a pattern and is `SYN.0005`),
  `while`, `break`, `continue`, and `for` over ranges, slices, views, and
  arrays: one held in a binding, a parameter or a constant, one reached from
  those through a field or an element, and a temporary such as a call
  result, also when its elements do not copy or need cleanup (each element
  is released once, whichever way the loop ends). The array may also be a
  field or an element of such a temporary; the whole temporary is then
  released once, at the end of its full expression. The subject of a `match`
  may be a named or computed constant, which selects its arm. Whether a
  function can complete normally is decided for each target of the plan: a
  path that a target constant excludes does not count on that target. The
  `?` operator propagates a `Result`.
- **Large arrays.** An array of more than 8,192 elements (`[7u8; 70000]`,
  a 1 MiB buffer) lives in memory and is filled in place. Element access,
  `[..]`, iteration, `len`, `read` and `write` arguments, and `==` and `!=`
  on array places use that storage. In these uses, a non-place operand
  that requires a whole array value gets `TOOL.0015` (see below).
- **Places.** Assignment and compound assignment to a local, a field, an
  element or a projection of them. A destination of slice type, such as
  `a[..]`, is rejected with `TYPE.0028`; `fill` and element assignment are
  the ways to write through a slice.
- **Ownership.** Explicit moves (`move(x)`), parameter modes (`read`, `write`), views with
  origins and live loans, and implicit cleanup of cleanup-bearing values at
  the end of their scope (spec O34). A `write` parameter whose type holds a
  view, directly or in an array, slice, struct field or variant payload, is
  rejected with `TYPE.0029` (spec O39). A value that may hold a pending
  `Result`, such as a call result of type `Option<Result<..>>`, is
  `RESULT.0001` when it is discarded, overwritten or abandoned (spec E31).
  A conditional whose arms are a place on one path and an owned value on
  another may be a `read` argument, be discarded, be the subject of a
  `match`, be the base of a projection, be an iterated array or be a spawn
  argument; the owned value is released only on the path that made it
  (spec O36).
  A temporary that needs cleanup and is made inside a conditionally
  evaluated operand, such as `k && make_s(a).n > 0u8` or
  `if k { make_s(a).n } else { 0u8 }`, is released once, only on the path
  that made it (spec O37).
- **Function values.** `fn` values, indirect calls and C callback pointers.
  A function value carries the caller obligation of its function
  (`@unsafe_call`), and a call through a `@noalloc` function type keeps
  that contract.
- **Threads.** Scoped `thread::spawn` and `thread::join`, with a joined
  `Result` bound, passed, returned, propagated or matched later, and
  `split_write`, also over a local array of views, whose halves may be
  indexed, iterated, passed on, filled or split again (spec chapter 07).
  A spawn argument may read a temporary in place, such as
  `thread::spawn(t, work(make(a).n))`; the temporary ends after dispatch.
  Binding a split half to another name by value (`let m = r;`) is
  `OWN.0008`. `AtomicU32` cells (`atomic_u32`, `atomic_load`,
  `atomic_store`, `atomic_fetch_add`) are shared between threads by `read`
  loans, as a binding, a field or an array element, and a cell bound by a
  `match` pattern from a place is that place's cell (spec chapter 07).
- **C ABI.** `extern(C)` declarations checked against the pinned binding
  catalogs of the toolchain, `@export` functions, and `@repr(C)` structs passed
  by value and by pointer. See [`docs/target-files.md`](docs/target-files.md).
- **Project rules.** Rule files, fixtures, the trusted-sites query and the
  stable identity of a trusted site
  ([`docs/site-identity.md`](docs/site-identity.md)).
- **Formatter and parser.** `pert fmt` and the parser, tested by a
  [golden corpus](internal/golden/COVERAGE.md) that accounts for every
  production of the grammar and every formatting rule.
- **Build and test.** A `static_library` for `aarch64-apple-darwin`, and
  `pert test` on the same target. Linux and Windows targets are checked
  and not built (spec G3).
- **Run and measure.** `pert run` links and starts an `executable` product,
  and `pert bench` measures the declared benchmarks, also against a second
  package or configuration, on arm64 macOS
  ([`examples/wordcount`](examples/wordcount/README.md)).
- **Queries.** Besides the declaration queries, `pert query` answers
  `type-at`, `ir` (the pre-optimization typed IR of a function), `asm` (the
  disassembly of a function's query object) and `std` (with a pinned
  catalog).
- **Reference interpreter.** An executable model of the typed IR for the
  milestone subset, compared with native runs
  ([`docs/reference-interpreter.md`](docs/reference-interpreter.md)).
- **Schema files.** JSON Schemas of the plan and the lock
  ([`schema/README.md`](schema/README.md)).

### What stage 0 does not do yet

- **Language.** Known cases where the checker reports `TOOL.0015` include
  the following.

  - A whole-value operation such as moving or returning an array or a
    struct containing an array when the value has more than 8,192 scalar
    leaves. Local array element access through storage is supported.
  - A `checked_enum` on a later enum in a declaration's array length or enum
    discriminant. The same forward lookup works in a `const` initializer.
    A lookup that matches an already known earlier variant of the enum being
    declared also hits the limit. If the lookup and the discriminant being
    defined depend on each other, the declaration has a constant cycle
    (spec I19 and Q34).
  - A target-dependent text-view constant, or an aggregate constant
    containing a text view, including target-independent arrays, structs
    and options.
  - A conditional with a place arm and an owned arm in a conditionally
    evaluated position, such as the right operand of `||` in
    `k || (if k { s } else { make_s(a) }).n > 5u8` or an arm of another
    conditional.
  - A layout query that requires an unsupported built-in nominal layout,
    such as `sizeof(Threads)`, `alignof(target::Os)`,
    `sizeof(Option<ThreadError>)` or `offsetof(S, n)` when `S`
    also has a `Threads` field.
  - `split_write` on a projected array whose elements hold views, such as
    `split_write(write h.v[..], 1usize)`. Even for a plain local array of
    views, passing a split half to `checked_slice` hits the limit.
  - A worker returning `never`, a worker argument or result containing an
    enum payload, a worker argument borrowing a `Result` (including a
    `write Slice<Result<u8, bool>>`), or a worker result containing a nested
    `Result`.

  In the following cases `pert check` succeeds, and lowering stops
  `pert build` with `build_failed` and `TARGET.0007`.

  - Using a target-independent text-view constant initialized by an
    `if` or `match` expression.
  - Calling `checked_slice` on an array literal, a temporary array returned
    by a call, or an array field of a temporary struct returned by a call.
  - Indexing or comparing a large array field of a struct parameter passed
    by value.
  - Evaluating a constructor with a field initializer that always diverges,
    or a writable field projection whose base always diverges.

- **Targets and products.** `pert build` builds only a `static_library`,
  for `aarch64-apple-darwin`. Another product kind on that target fails
  with `TARGET.0006`. The Linux and Windows signature catalogs of the example
  toolchain are empty, and its Darwin catalog lists only `abort` and `write`
  ([`docs/target-files.md`](docs/target-files.md)).
- **Execution.** `run` and `bench` execute on arm64 macOS. The standalone
  launcher supplies a system allocator when declared. Benchmarks carry
  unavailable allocation coverage when the linked Pert modules declare
  foreign functions. `guide` is pending, and the `tools` field in the
  `pert plan` view is unavailable.
- **Dependencies.** A package with dependencies fails with
  `internal_failure` and the message "Package dependencies are not
  supported yet." (`TOOL.0011`).
- **Specification.** The open questions of the draft, such as the terms that
  the rules leave unfixed and the unconfirmed minimum deployments, are listed
  under "Known gaps of this draft" in [`spec/README.md`](spec/README.md).
- **Speed.** Nothing about the speed or size of compiled programs has been
  measured. [`docs/latency.md`](docs/latency.md) measures only how long
  `pert check` takes.

## Testing the compiler

From the root of the repository:

```sh
gofmt -l .
go vet ./...
go test ./...
python3 tools/check-spec.py
```

`gofmt -l .` must print nothing, and the other three must exit 0. Tests that
build and run native code need arm64 macOS with the Xcode command line
tools, and skip themselves where `xcrun` is missing. Golden files under
`testdata/` are rewritten with `go test ./... -update`; review their diff.

The ownership oracle (`TestOwnershipOracle` in `internal/check`) runs a
generated matrix of programs about ownership, loans and `Result`
obligations, each with the answer the specification gives. A cell where
stage 0 differs from the specification is listed in
`internal/check/testdata/ownership_oracle_known.txt`. That list may only
shrink: a fixed cell is removed from it, and a new entry is never added to
let a regression pass. The list is empty today.
The latency benchmark is off by default and is described in
[`docs/latency.md`](docs/latency.md).

## Documents

- [`spec/`](spec/README.md): the specification, a draft.
- [`docs/tour.md`](docs/tour.md): a short tour of Pert, from the examples:
  the plan, modules, views, ownership and loans, `Result`, trusted code,
  project rules, tests and queries.
- [`examples/`](examples/README.md): small packages that show what stage 0
  supports; each one is checked and tested by `go test ./...`.
- [`docs/stage0.md`](docs/stage0.md): a walkthrough of the stage-0
  toolchain on the milestone example.
- [`docs/target-files.md`](docs/target-files.md): target descriptors and
  binding files.
- [`docs/site-identity.md`](docs/site-identity.md): the identity of a
  trusted site and the trusted-sites query.
- [`docs/reference-interpreter.md`](docs/reference-interpreter.md): the
  reference interpreter.
- [`docs/latency.md`](docs/latency.md): measured latency of `pert check`.
- [`schema/README.md`](schema/README.md): JSON Schemas of the plan and the
  lock.
- [`internal/golden/COVERAGE.md`](internal/golden/COVERAGE.md): coverage of
  the golden corpus.
- [`AGENTS.md`](AGENTS.md): rules for coding agents working in this
  repository.

## License

Apache License 2.0 with LLVM Exceptions (SPDX identifier
`Apache-2.0 WITH LLVM-exception`). See [`LICENSE`](LICENSE).
