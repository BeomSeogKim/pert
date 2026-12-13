# Stage 0 walkthrough

This page continues [Using the stage-0 toolchain](../README.md#using-the-stage-0-toolchain)
in the README. It assumes the shell from that section: `pert` on the `PATH`,
`$work` holding a copy of `internal/driver/testdata/milestone`, and
`PERT_TOOLCHAIN_ROOT` set to `$work/milestone/toolchain`. Every command runs
as shown, in order, in that shell, except the last one, which runs in the
repository root.

## The example

The milestone example is the acceptance test of stage 0. It holds one
toolchain and two versions of one package, `app`: `clean` satisfies every
rule, and `mutant` breaks the language rules once and a project rule once.
The test is `TestMilestoneAcceptance` in
[`internal/driver/milestone_test.go`](../internal/driver/milestone_test.go).
The example uses only a small part of the language; the README lists
[what stage 0 supports](../README.md#what-stage-0-supports).

```console
$ cd "$work/milestone"
$ find clean toolchain -type f | sort
clean/build.lock.json
clean/build.plan.json
clean/fixtures/hot/fail/build.plan.json
clean/fixtures/hot/fail/src/codec/hot.pert
clean/fixtures/hot/pass/build.plan.json
clean/fixtures/hot/pass/src/codec/hot.pert
clean/fixtures/layers/fail/build.plan.json
clean/fixtures/layers/fail/src/codec/layers.pert
clean/fixtures/layers/fail/src/os/example.pert
clean/fixtures/layers/pass/build.plan.json
clean/fixtures/layers/pass/src/codec/layers.pert
clean/fixtures/trust/fail/build.plan.json
clean/fixtures/trust/fail/src/codec/trust.pert
clean/fixtures/trust/pass/build.plan.json
clean/fixtures/trust/pass/src/codec/trust.pert
clean/rules/decoder.rules
clean/src/codec/hot.pert
clean/src/os/decoder_abi.pert
toolchain/bin/pertc
toolchain/components.json
toolchain/targets/aarch64-apple-darwin/bindings.json
toolchain/targets/aarch64-apple-darwin/descriptor.json
toolchain/targets/x86_64-pc-windows-msvc/bindings.json
toolchain/targets/x86_64-pc-windows-msvc/descriptor.json
toolchain/targets/x86_64-unknown-linux-gnu/bindings.json
toolchain/targets/x86_64-unknown-linux-gnu/descriptor.json
```

`app::codec::hot` is a decoder that does not allocate. `app::os::decoder_abi`
exports it to C as `record_decode`. The project rules keep `@trusted` code
under `app::os`.

## The plan

```console
$ cat clean/build.plan.json
{
  "schema": "1.0",
  "package": "app",
  "source_root": "src",
  "products": [
    { "kind": "static_library", "name": "record",
      "entry": "app::os::decoder_abi" }
  ],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone",
  "policy": ["rules/decoder.rules"],
  "fixtures": {
    "layers": { "pass": "fixtures/layers/pass",
                "fail": "fixtures/layers/fail", "witness": "bad_import" },
    "hot":    { "pass": "fixtures/hot/pass",
                "fail": "fixtures/hot/fail", "witness": "missing_contract" },
    "trust":  { "pass": "fixtures/trust/pass",
                "fail": "fixtures/trust/fail", "witness": "trusted_site" }
  }
}
```

- `products` lists what `pert build` produces; a `static_library` holds the
  `@export` functions of its `entry` module and everything they reach (spec
  J6).
- `targets` lists the targets the package is checked and built for.
- `toolchain` names the toolchain that the lock pins (see
  [The toolchain directory](../README.md#the-toolchain-directory)).
- `policy` lists the project's rule files (spec chapter 12).
- `fixtures` gives each rule a test: a `pass` package that must satisfy the
  rule and a `fail` package that must break it. The `witness` names the
  marker in the `fail` package that expects the violation (spec J30).

The full schema is in [spec chapter 11](../spec/11-plan-lock-fixtures.md).

## The project rules

```console
$ cat clean/rules/decoder.rules
schema 1.0;

select codec   = Module where under(app::codec);
select api     = Decl where kind == fn and visibility == pub
                        and under(app::codec);
select outside = Module where not under(app::os);

rule layers every codec must not exists(imports, under(to, app::os))
    because "Keep the decoder independent of the C adapter";

rule hot every api must exists(contract,
        declared and status in {verified, trust_dependent})
    because "Bound decoder allocations";

rule trust every outside must not exists(sites, true)
    because "Keep trusted sites in the C adapter";
```

A `fail` fixture marks the violation it expects with a `//~` comment that
names the diagnostic code, the rule, the witness label and the source text:

```console
$ cat clean/fixtures/layers/fail/src/codec/layers.pert
import app::os::example;
//~ RULE.0001 rule=layers as=bad_import "import app::os::example;"

fn header_size() -> usize {
    return example::header_size;
}
```

## Checking the clean package

`pert check` parses and type-checks every module, evaluates each rule, and
runs each rule's fixtures. One `rule` record per rule and one `item` record
per fixture follow the `result` line:

```console
$ cd clean
$ pert check | head -1
result 1.1 check satisfied
$ pert check | grep '^rule' | cut -f2,4
rule="app::hot"	outcome="satisfied"
rule="app::layers"	outcome="satisfied"
rule="app::trust"	outcome="satisfied"
$ pert check | grep '^item' | cut -f2,6
id="app/fixtures/hot/fail"	outcome="pass"
id="app/fixtures/hot/pass"	outcome="pass"
id="app/fixtures/layers/fail"	outcome="pass"
id="app/fixtures/layers/pass"	outcome="pass"
id="app/fixtures/trust/fail"	outcome="pass"
id="app/fixtures/trust/pass"	outcome="pass"
$ pert check | tail -1
end	complete=true	errors=0	reports=0	omitted=0
```

The repository keeps the full expected text of both checks, and of
`pert plan` on the clean package, in
`internal/driver/testdata/milestone/expected/`, with durations and
messages masked as `*`.

## Building the clean package

```console
$ pert build | head -1
result 1.1 build built
$ pert build | grep '^target' | cut -f1-3
target	target="aarch64-apple-darwin"	product="record"
$ nm build/aarch64-apple-darwin/debug/librecord.a | grep record_decode | cut -c18-
T _record_decode
$ pert build --config release | head -1
result 1.1 build built
$ ls build/aarch64-apple-darwin
debug
release
```

## Running the tests

`clean` has four `@test` functions in `app::codec::hot`. `pert test` checks
the package, builds a test executable for each target, runs it and reports
one `item` record per test. It needs the same Xcode tools as `pert build`:

```console
$ pert test | head -1
result 1.1 test passed
$ pert test | grep '^item' | cut -f2,6
id="app::codec::hot::bad_index"	outcome="pass"
id="app::codec::hot::oversized"	outcome="pass"
id="app::codec::hot::truncated"	outcome="pass"
id="app::codec::hot::valid"	outcome="pass"
$ pert test app::codec::hot::valid | grep '^item' | cut -f2,6
id="app::codec::hot::valid"	outcome="pass"
```

`bad_index` is declared `@test(trap = index_out_of_bounds)`: it passes
because it traps in the way it declares. A selector that matches nothing,
or a package with no tests, makes the outcome `failed`.

## The trusted-sites query

`pert query trusted-sites` lists the trusted declarations, unchecked
operations and foreign calls under a selector, then one row of counts. The
C adapter of `clean` holds one trusted function and four unchecked
operations:

```console
$ pert query trusted-sites app | head -1
result 1.1 query answered
$ pert query trusted-sites app | grep '^row' | cut -f3
id="app::os::decoder_abi::decode_c trusted_fn"
id="app::os::decoder_abi::decode_c unchecked_op #0"
id="app::os::decoder_abi::decode_c unchecked_op #1"
id="app::os::decoder_abi::decode_c unchecked_op #2"
id="app::os::decoder_abi::decode_c unchecked_op #3"
id="app"
$ pert query trusted-sites app | grep '^row' | tail -1 | cut -f6
data={"unique_sites":5,"unknown_foreign_bodies":0}
```

How a site ID stays stable across edits is in
[site-identity.md](site-identity.md).

## Native module emission limitation

On the macOS arm64 native debug path, `pert test` and `pert run` emit the
applicable import closure of modules. An uncalled function in an emitted
module can cause link failure by referencing an unresolved external symbol.
No dead-stripping is guaranteed.

In the reproduced test, `app::entry` has `@test import b::lib`; the selected
`app::entry::alone` only asserts true, while an unselected sibling calls
`lib::value`. In the reproduced executable, `app::main::main` ordinarily
imports `b::lib` and calls `lib::value`. In both cases the dependency module
also contains an uncalled `marker` that calls an unresolved `r37_absent`
external. On the tested later inputs, both units emit `marker`: checking and
object emission succeed, but linking fails with `TARGET.0007` and
`build_failed`, exit 1. The selected test does not enter and the executable
does not launch. Clean controls without the external and `marker` pass: the
selected test enters and the executable exits 0. The executable retains its
ordinary import and call in the control.

This ordinary dependency observation is distinct from the separately repaired
dependency test-only-import package-view issue. Whether emission should use
module closure or function reachability remains an open specification question.
The observations above are limited to the reproduced native debug cases.

## Trap-witness limitation

R29-1 (T240) records a stage-0 reason-classification failure for the following
`probe/src/m.pert` input. The module `probe::missing` is absent.

```pert
import probe::missing;
fn f() -> [u8; missing::n()] { return [1u8]; }
fn selected() -> usize { return len(f()); }
fn sibling() {}
```

The required constant length cannot be established, so `f` has an invalid
result type. Checking `selected` needs that result signature to type
`len(f())`. For `probe::m::selected`, D27 and V36 require
`stage_not_reached` in both the `id` and `span` unavailable fields. Stage 0
instead reports `not_observable` in both fields, in compact text and JSON.
For the independent `probe::m::sibling`, `not_observable` in both fields is
correct. Its body does not depend on the invalid signature, but stage 0 does
not provide trap analysis. Both queries return `unavailable`, exit 2, with
one row with empty data and `end.complete=false`. This is a failure of the
reason classification. WP6 replaces the trap-analysis stub.

From the locked package directory, select each function with
`pert query trap-witness --target aarch64-apple-darwin probe::m::selected`
or `pert query trap-witness --target aarch64-apple-darwin probe::m::sibling`.
Add `--json` before `query` for JSON output.

The checked fixture used a generated lock on `aarch64-apple-darwin` with
the debug configuration. Both formats reported `NAME.0001` for the missing
import and `CONST.0002` for the required length. Whether the second
diagnostic is independently required or a cascade remains open. This example
does not describe every missing-import case.


T244/T245 records four further reason errors with this failing initializer:

```pert
const BAD: usize = 1usize / 0usize;
```

Each case adds one of the following `selected` definitions and the independent
`fn sibling() {}`. The plan declares both `aarch64-apple-darwin` and
`x86_64-unknown-linux-gnu`; all queries use debug.

| Case | Selected definition | Query target |
| --- | --- | --- |
| q5_length | `fn selected() { if false { _ = [0u8; BAD]; } }` | `aarch64-apple-darwin` |
| q5_reached | `fn selected() -> usize { return BAD; }` | `aarch64-apple-darwin` |
| q5_g10 | `fn selected() { if target::os == target::Os::Linux { _ = [0u8; BAD]; } }` | `x86_64-unknown-linux-gnu` |
| q5_g10_trap_valid | `fn selected() { if sizeof(u8) / 0usize == 1usize { _ = [0u8; BAD]; } }` | `aarch64-apple-darwin` |

For each `selected`, both `id` and `span` should say `stage_not_reached`,
but say `not_observable` in text and JSON. The outcome remains `unavailable`,
exit 2. The independent `sibling` correctly says `not_observable` for both
fields in both formats. WP6 replaces the trap-analysis stub.

To replay, create a package with this `build.plan.json` and put the
initializer, one selected definition and the sibling in `src/m.pert`:

```json
{"schema":"1.0","package":"probe","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"},{"id":"x86_64-unknown-linux-gnu"}]}
```

```sh
pert plan --write-lock
pert query trap-witness --target TARGET probe::m::selected
pert query trap-witness --target TARGET probe::m::selected --json
pert query trap-witness --target TARGET probe::m::sibling
pert query trap-witness --target TARGET probe::m::sibling --json
```

Replace `TARGET` with the case's query target. On Darwin the q5_g10 Linux
arm is excluded and `selected` correctly reports `not_observable`. An ordinary
unselected type-only use, `fn selected() { if false { _ = BAD; } }`, also
correctly reports `not_observable` on Darwin.

## Dependency evidence limitations

T301 exercised both relay orders on the joined dependency implementation.
In the cases below, `plan` is ordinary plan, `write` is
`plan --write-lock`, and `query` is `query test-ids --json` unless a row
says otherwise. Read operations use saved locks and independent pins;
creation uses separate absent or malformed prior locks. `PLAN.0009` reports
an identity conflict and `PLAN.0018` a missing or surplus lock key.

| Input and operation | Required evidence; observed difference | Outcome, exit |
| --- | --- | --- |
| Closed: two validated `leaf` directories, one direct and one through a relay; saved `leaf` dependency and binding rows; plan, check, query | Conflict and two surplus `PLAN.0018`s; conflict survives, surplus rows omitted | `invalid_invocation`, 2 |
| Direct: relay disputes root identity and reaches a competing `leaf`; only required rows saved; all operations including write | Two `PLAN.0009`s; only root conflict appears. Reads also add false missing `solo` and `solo/api.bind` rows | `invalid_invocation`, 2 |
| Independent: the direct case with a separate direct `solo` edge; all operations | Both conflicts are required; leaf conflict omitted, independent solo inventory and pins survive | `invalid_invocation`, 2 |
| Open frontier: disputed route, unread `U`, competing direct `leaf`, saved `leaf/first.bind`; plan, check, query | Surplus `PLAN.0018` for that binding is required even while other keys remain unresolved; omitted | `invalid_invocation`, 2 |
| Second route, `a_relay` before direct `leaf` L2: saved lock omits the L2 dependency row; plan, check, query | Both `p` and leaf conflicts survive, but required missing-leaf `PLAN.0018` is omitted; check and query also omit L2 `common.bind` and `second.bind` pin mismatches | `invalid_invocation`, 2 |
| Second route, `z_relay` after direct `leaf` L2: same omitted-row probe; plan, check, query | Missing-leaf `PLAN.0018` survives; required leaf `PLAN.0009` is omitted while the `p` conflict survives | `invalid_invocation`, 2 |
| Unread alternate: direct validated `leaf`, absent alternate plan, stale leaf, root binding and installed compiler pins; check, `query definition leaf::lib::value --json` | Acquisition and four independent `PLAN.0021`s required; acquisition and two leaf mismatches appear, root binding and compiler mismatches are separately omitted | `missing_prerequisite`, 2 |

In the second-route cases, L2 is the independently reached direct leaf;
the other leaf route crosses disputed `p`. The saved-lock reads use
`pert plan --json`, `pert check --json` and `pert query test-ids --json`.
Separate `pert plan --write-lock --json` runs start with an absent or
malformed lock: `a_relay` reports both required conflicts, while `z_relay`
omits the leaf conflict. Both retain `invalid_invocation`, exit 2, and
preserve the prior lock state. In the related R32 disputed-ancestor case,
a direct leaf has a missing `leaf/api.bind`. With the disputed ancestor
ordered first, saved-lock reads omit the diagnostics for the required leaf
and binding rows; check and `query test-ids` also omit its `PLAN.0020` acquisition failure.
With the order reversed those survive, but every operation, including
creation from absent and malformed locks, omits the required leaf conflict.
Both orders retain `invalid_invocation`, exit 2.

These diagnostic losses and false additions can hide independent evidence
or identify the wrong lock problem, although the winner and exit stay the
same in these cases. In R32's missing-alternate-plan case, a saved lock has
independently stale compiler and `x86_64-unknown-linux-gnu` descriptor pins;
`pert check --json` and `pert query test-ids --json` omit both `PLAN.0021`s.
Missing required leaf rows select `invalid_invocation`, exit 2. In the
synthetic second-route cases above, check and `query test-ids` also omit
`PLAN.0019` for an installed compiler-plus-runtime manifest against a
compiler-only lock, as well as compiler, descriptor and root-binding pin
mismatches. Those cases retain `invalid_invocation`, exit 2.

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

A genuine dispute requires validated competing claims. In the fixed
unread-alternate admission case, an absent alternate plan does not establish
such a claim. With matching saved direct-leaf pins, verification reports
`PLAN.0020` and ordinary plan `PLAN.0022`; separate creation with absent or
malformed prior lock reports `PLAN.0020`. All select `missing_prerequisite`,
exit 2. Independently missing required lock rows or
a row identifying the wrong directory can select `invalid_invocation`, exit
2; an unavailable row path instead remains `missing_prerequisite`, exit 2.

In the paired source tree, run the CLI regression from the repository root:

```sh
go test ./cmd/pert -run '^TestCLIDependencyEvidenceLimitations$' -count=1
```

The regression exercises plan, lock creation, check and query against correct
diagnostic expectations and tracks the exact known differences. Its pass
means those differences remain as recorded, not that the underlying losses
are fixed.

## Formatting

```console
$ pert fmt --check | grep -E '^(result|file)'
result 1.1 fmt canonical
file	file="app/src/codec/hot.pert"	status="canonical"
file	file="app/src/os/decoder_abi.pert"	status="canonical"
```

Without `--check`, `pert fmt` rewrites each noncanonical file in place and
reports it with `status="rewritten"`.

## Checking the mutant package

The mutant imports the C adapter from the decoder, which breaks the rule
`layers`, and adds a module with a type error:

```console
$ cd ../mutant
$ cat src/os/bad.pert
const n: usize = false;
$ pert check > /dev/null; echo "exit $?"
exit 1
$ pert check | head -1
result 1.1 check violated
$ pert check | grep '^diag' | cut -f2,4,6
code="TYPE.0001"	at="app/src/os/bad.pert:1:18"	msg="expected usize, found bool"
code="RULE.0001"	at="app/src/codec/hot.pert:1:1"	msg="The project rule is violated."
$ pert check | grep '^diag' | grep RULE.0001 | cut -f7,10,12
rule="app::layers"	witness="import app::codec::hot -> app::os::example"	because="Keep the decoder independent of the C adapter"
$ pert build | head -1
result 1.1 build violated
```

`build` runs the same checks first and builds nothing when they fail.

## Locks

```console
$ cat ../clean/build.lock.json
{
  "schema": "1.0",
  "toolchains": {
    "milestone": {
      "version": "0",
      "components": {
        "compiler": "sha256:f4db7e06f43e3041dc4a6adbdb0b338c3818e4652d83eb84cd44bd12ce883eb7"
      }
    }
  },
  "targets": {
    "aarch64-apple-darwin": {
      "descriptor": "sha256:1895a16303a4f9c03441ae0766ea1de061921e4426684e001511187def94070a"
    }
  },
  "dependencies": {},
  "bindings": {}
}
```

The lock pins the tree digest (spec J20) of each toolchain component and of
each target directory, and the file digest of each package binding.
Every command that reads the lock recomputes these digests first. A
toolchain whose contents changed fails with `PLAN.0021`, whose message
names both digests:

```console
$ cp -R ../toolchain ../changed
$ echo changed >> ../changed/bin/pertc
$ PERT_TOOLCHAIN_ROOT="$work/milestone/changed" pert check | grep '^diag' | cut -f2
code="PLAN.0021"
```

A plan whose toolchain name or targets differ from the lock fails with
`PLAN.0018`, and a missing lock with `PLAN.0020`. A missing toolchain fails
with `PLAN.0020`, whose message names the directory `pert` looked in and
whether `PERT_TOOLCHAIN_ROOT` or the default chose it.

`pert plan --write-lock` (spec J36) writes the lock from the plan and the
installed toolchain; no other command writes it. While the toolchain is
unchanged it writes the same lock again:

```console
$ cd ../clean
$ cp build.lock.json "$work/clean.lock"
$ pert plan --write-lock | head -1
result 1.1 plan resolved
$ cmp build.lock.json "$work/clean.lock" && echo unchanged
unchanged
```

To accept a changed toolchain, write the lock again with it selected:

```console
$ export PERT_TOOLCHAIN_ROOT="$work/milestone/changed"
$ pert check | head -1
result 1.1 check missing_prerequisite
$ pert plan --write-lock | head -1
result 1.1 plan resolved
$ pert check | head -1
result 1.1 check satisfied
```

The repository's two milestone locks are test data. To regenerate them, run
this in the repository root (not in `$work`) and review the diff, which is
empty while the toolchain is unchanged:

```sh
go test ./internal/driver -run TestMilestoneLocks -update
```
