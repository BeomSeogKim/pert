# Pert

Pert is a native systems language where the compiler checks what authority a
function receives, how it returns recoverable errors, and which resource
guarantees it declares, and projects can require those guarantees across an
API.

It is designed for a time when coding agents write most production code:
writing is cheap, so the language spends its rules on making a change
verifiable. It is free and open source.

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

1. **Make changes verifiable.** People and coding agents see which inputs
   grant authority, which errors a caller must handle and where a contract
   fails.
2. **Keep resource use under caller control.** Programs run without a
   mandatory runtime. Throughput, latency and allocation are to be measured
   against Rust on named workloads with matched safety and resources.
3. **Enforce project rules.** A project can require verified allocation
   contracts across an API. A required rule blocks the build if the compiler
   cannot establish it.

The first intended use is a native binary data library embedded in an
existing service through the C ABI. Pert does not promise freedom from
traps, blocking or IO, nor an advantage in speed or agent productivity
([specification, Purpose](spec/README.md#purpose-informative)).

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
| | `internal_failure`: dependency inputs cannot be proved for this operation, or another internal failure occurs | 3 |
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
| | `internal_failure`: dependency inputs cannot be proved for this operation, lock publication fails, or another internal failure occurs | 3 |
| `pert query KIND SELECTOR` | `answered`: the rows of the answer | 0 |
| | `absent`: nothing matches the selector | 1 |
| | `unavailable`: the evidence for a singleton lookup is unavailable | 2 |
| | `invalid_invocation`: an unknown kind, or a missing, malformed or ambiguous selector | 2 |
| `pert query trap-witness ID` | `unavailable`: the selected function's trap evidence is unavailable in stage 0 | 2 |
| | `absent`: the ID names no ordinary function definition | 1 |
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
compile fixture IDs. Fourteen of the seventeen query kinds can provide row
evidence in stage 0. `references` and `view-loans` return incomplete
collections when the subject is found. `trap-witness` is an unavailable
singleton for an ordinary function definition.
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
  layout queries `sizeof`, `alignof` and `offsetof`. Opaque grants such as
  `Threads` and aggregates that contain one by value are unsized (T32).
  Layout queries on them report `TYPE.0012`, including `offsetof(S, n)`
  when `S` also has a `Threads` field. A path that names only a type, a
  module or a built-in operation without a value form, used as a value
  (`let g = len;`), is `NAME.0001`.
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
- **Large arrays.** Arrays and array-bearing aggregates with more than
  8,192 scalar leaves stay in memory during construction, moves, calls
  and returns. Repeat literals fill storage in place. Element access,
  `[..]`, iteration, `len`, `read` and `write` arguments, and array-place
  equality use that storage.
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
  `split_write`, also over local arrays and array projections whose elements
  contain views. The halves may be indexed, iterated, passed to read
  parameters of named functions, including scoped workers, or
  `checked_slice`, filled or split again (spec chapter 07). A worker's
  read loan permits shared reads of the half and blocks overlapping
  exclusive access until join. The sibling remains available.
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

- **Native module emission.** On the macOS arm64 native debug path,
  `pert test` and `pert run` emit the applicable import closure of modules.
  An uncalled function in an emitted module can cause link failure by
  referencing an unresolved external symbol. No dead-stripping is guaranteed.
  The [walkthrough](docs/stage0.md#native-module-emission-limitation)
  describes the observed cases and controls.
- **Language.** Stage 0 reports `TOOL.0015` for some whole-half uses of
  `split_write` over elements containing views, such as passing a half to
  a `read` parameter through a function value.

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
- **Dependencies.** Stage 0 can resolve local dependency packages and verify
  their pinned inputs. When the required dependency graph or writer inputs
  cannot be proved, it can report `TOOL.0011` and `internal_failure` (exit 3).
  Other unsupported language and target cases remain subject to their own
  outcomes.
- **Dependency evidence.** The following bounded cases were observed with
  the joined dependency implementation (T301). Read operations use saved
  locks; lock creation uses separate absent or malformed prior locks. `plan`
  means ordinary plan and `write` means `plan --write-lock`. Unless a row
  says otherwise, `query` is `query test-ids --json`. Both relay orders were
  exercised. `PLAN.0009` identifies an identity conflict; `PLAN.0018` identifies a missing or surplus lock key.

  | Input and operation | Required evidence; observed difference | Outcome, exit |
  | --- | --- | --- |
  | Closed: two validated `leaf` directories, one direct and one through a relay; saved `leaf` dependency and binding rows; plan, check, query | Conflict and two surplus `PLAN.0018`s; conflict survives, surplus rows omitted | `invalid_invocation`, 2 |
  | Direct: a relay disputes the root identity and reaches a competing `leaf`; only required rows saved; all operations | Two `PLAN.0009`s; only root conflict appears. Reads also add false missing `solo` and `solo/api.bind` rows | `invalid_invocation`, 2 |
  | Independent: the direct case with a separate direct `solo` edge; all operations | Both conflicts are required; the leaf conflict is omitted, while independent solo inventory and pins survive | `invalid_invocation`, 2 |
  | Open frontier: a disputed route, unread `U`, competing direct `leaf`, and saved `leaf/first.bind`; plan, check, query | Surplus `PLAN.0018` for that binding is required even though other keys remain unresolved; it is omitted | `invalid_invocation`, 2 |
  | Second route, `a_relay` before direct `leaf` L2: saved lock omits the L2 dependency row; plan, check, query | Both `p` and leaf conflicts survive, but required missing-leaf `PLAN.0018` is omitted; check and query also omit L2 `common.bind` and `second.bind` pin mismatches | `invalid_invocation`, 2 |
  | Second route, `z_relay` after direct `leaf` L2: same omitted-row probe; plan, check, query | Missing-leaf `PLAN.0018` survives; required leaf `PLAN.0009` is omitted while the `p` conflict survives | `invalid_invocation`, 2 |
  | Unread alternate: direct validated `leaf`, absent alternate plan, stale leaf, root binding and installed compiler pins; check, `query definition leaf::lib::value --json` | Acquisition and four independent `PLAN.0021`s are required; acquisition and two leaf mismatches appear, root binding and compiler mismatches are omitted separately | `missing_prerequisite`, 2 |

  For these second-route cases, L2 is the independently reached direct
  leaf; the other leaf route crosses disputed `p`. The saved-lock reads use
  `pert plan --json`, `pert check --json` and `pert query test-ids --json`.
  Separate `pert plan --write-lock --json` runs start with an absent or
  malformed lock: `a_relay` reports both required conflicts, while `z_relay`
  omits the leaf conflict. Both retain `invalid_invocation`, exit 2, and
  preserve the prior lock state. A related R32 disputed-ancestor case with
  a direct leaf and a missing `leaf/api.bind` similarly loses the direct
  leaf's missing inventory and binding acquisition in one order; in the
  reversed order those survive but the leaf conflict is omitted. Both orders
  retain `invalid_invocation`, exit 2.

  With the saved lock in R32's missing-alternate-plan case, `pert check --json`
  and `pert query test-ids --json` omit independently stale compiler
  and `x86_64-unknown-linux-gnu` descriptor `PLAN.0021`s. Missing required
  leaf rows select `invalid_invocation`, exit 2. In the synthetic second-route
  cases above, a compiler-only lock and an installed compiler-plus-runtime
  manifest also yield an omitted `PLAN.0019` in check and `query test-ids`;
  compiler, descriptor and root-binding pin mismatches are also omitted.
  Those cases retain `invalid_invocation`, exit 2.

  In T266s `/direct/present/solo/api.bind`, check and `query test-ids --json`
  with a saved surplus binding omit its required `PLAN.0018` and add a
  spurious comparison of ineligible `solo/api.bind`. In both relay orders,
  all four cases retain `invalid_invocation`, exit 2, and the saved lock.
  Each has seven omitted and two spurious evidence roles, but six missing
  and one unexpected structured occurrences: the spurious `PLAN.0021` has
  the same structured shape as the four independent missing pin mismatches.
  The canceled occurrence cannot identify an individual missing pin role.

  In R32 creation, an absent alternate plan leaves the direct leaf a legal
  supplier, but its declared `api.bind` is absent. The required independent
  binding-acquisition `PLAN.0020` is omitted while graph `PLAN.0020` remains.
  With a wrong-kind alternate plan, the same independent binding acquisition
  is omitted while graph `PLAN.0008` remains. Both relay orders and both
  prior lock states retain `missing_prerequisite`, exit 2, and preserve the
  exact absent or malformed prior lock. Disputed-ancestor creation probes
  also omit the binding acquisition
  but retain `invalid_invocation`, exit 2. These are acquisition losses,
  separate from verification of prior pins. J4 requires a conflict to identify
  both claims without prescribing their placement. Some structured diagnostic
  fields do not distinguish every evidence role.

  These losses hide or add diagnostic evidence despite the unchanged winner
  and exit. They are distinct from the fixed unread-alternate admission case:
  an absent alternate plan is not itself a validated competing supplier.
  With matching saved direct-leaf pins, verification reports `PLAN.0020`
  and ordinary plan `PLAN.0022`; separate creation with absent or malformed
  prior lock reports `PLAN.0020`. All select `missing_prerequisite`, exit 2. A separately established missing or
  inconsistent lock row can instead select `invalid_invocation`, also exit 2.
  The [walkthrough](docs/stage0.md#dependency-evidence-limitations) gives
  the regression command and further scoped cases. In the paired source tree,
  `go test ./cmd/pert -run '^TestCLIDependencyEvidenceLimitations$' -count=1`
  exercises these known differences against the correct expectations.
- **Pending rules.** `pert query trap-witness` selects an ordinary
  function definition by exact ID (D25, D26). Stage 0 returns
  `unavailable` with `not_observable` for a checked definition because
  trap analysis (C33 to C45, C49, V32, V33) is pending.
  The R29-1 (T240) call-length case misclassifies the unavailable reason
  for a caller `selected` using `len(f())` when `f` has a result array
  length `missing::n()` and the imported module `probe::missing` is absent.
  In both text and JSON, `id` and `span` report
  `not_observable` instead of `stage_not_reached`. The outcome remains
  `unavailable` (exit 2). On `aarch64-apple-darwin` in debug, an
  independent sibling correctly reports `not_observable` in both fields
  in both formats. WP6 replaces the stub. The
  [walkthrough](docs/stage0.md#trap-witness-limitation) gives the input,
  configuration and independent sibling control.
  T244/T245 also records four reason errors with the failing initializer
  `const BAD: usize = 1usize / 0usize;`: on `aarch64-apple-darwin`,
  `selected` uses `[0u8; BAD]` under `if false` (q5_length), returns
  `BAD` (q5_reached), or uses `[0u8; BAD]` under the trapping condition
  `sizeof(u8) / 0usize == 1usize` (q5_g10_trap_valid); on
  `x86_64-unknown-linux-gnu`, it uses `[0u8; BAD]` under
  `target::os == target::Os::Linux` (q5_g10). The plan declares both
  targets and queries use debug. In text and JSON, both `id` and `span`
  incorrectly say `not_observable` instead of `stage_not_reached`;
  `unavailable` and exit 2 are unchanged. Each independent `sibling`
  correctly reports `not_observable` in both fields and formats. WP6
  replaces the analysis stub. The walkthrough gives replayable inputs.
  `noalloc-witness` rows carry no `assumptions` (V34, V35), and an indirect
  call through a contracted function type is not yet limited to the
  functions of that exact type (C48). The dependency rules (S41, S42, J42
  to J47, P28, P29, P32) take effect with package dependencies.
- **Specification.** The open questions of the draft, such as the terms that
  the rules leave unfixed and the unconfirmed minimum deployments, are listed
  under "Known gaps of this draft" in [`spec/README.md`](spec/README.md).
- **Speed.** The wordcount example compares two Pert implementations
  ([`docs/tour.md`](docs/tour.md)). A matched comparison with Rust is
  pending. [`docs/latency.md`](docs/latency.md) measures how long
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
