# 10. Targets, platform services and linking

This chapter specifies targets, code that varies by target, platform services,
and linking.

## Targets and plans

- **G1.** A target ID names architecture, OS and ABI; the v0 targets are
  `aarch64-apple-darwin`, `x86_64-unknown-linux-gnu` and
  `x86_64-pc-windows-msvc`.
- **G2.** The proposed minimum deployments are macOS 13.0, Linux kernel 5.15
  with glibc 2.35, and Windows 10 build 19041 with UCRT; a plan may raise a
  floor and records the effective minimum (J7, which adds `min_libc`); these
  floors are proposals, and no compatibility is claimed before they are
  confirmed against real SDKs, runners at the floor and C fixtures.
- **G3.** All three are specification and check targets; the first milestone
  requires native link, C-harness and execution evidence on arm64 macOS only,
  obtains its C-harness evidence from a repository test script outside the
  Pert commands (X27), and excludes `pert test`; each further native target
  earns those claims independently.
- **G4.** Each package has one UTF-8 `build.plan.json` under a versioned JSON
  schema; duplicate keys, unknown fields and duplicate target IDs are errors.
- **G5.** The plan declares its schema, package name, source root, products and
  entry modules, the target array with floors and features, path dependencies,
  toolchain pin, policy and fixture mappings and runner inputs; an omitted
  optional field resolves to a documented default that `plan` shows.
- **G6.** `build.lock.json` pins the digests of dependency contents, target
  descriptors and bindings, and toolchain components; `check`, `build`, `run`,
  `test` and `bench` resolve from pinned local inputs, never rewrite the lock
  and never fetch a missing input, whatever network grant a launched program
  holds.
- **B12.** In `build.plan.json` the product kind of a static library is
  `static_library`; a rule ID maps to its passing fixture, its failing fixture
  and a witness anchor; a toolchain pin is a logical name that
  `build.lock.json` resolves to immutable component digests, and a floating
  alias never satisfies G6.
- **F9.** The plan maps a rule ID to an object with the named keys `pass`,
  `fail` and `witness`, not to a positional array.
- **G7.** v0 packages resolve dependencies by named local or vendored paths,
  reject cycles and conflicting local identities, and hash transitive source
  contents under stable logical paths (G25).
- **G25.** The logical path of a file of a package is the package's unique
  local name (S20), `/`, and the file's path relative to the directory that
  holds that package's `build.plan.json`, written with `/` separators and the
  original spelling of every component, with no empty, `.` or `..` component
  and no control character (U+0000 to U+001F, U+007F to U+009F); a logical file
  is the file that a logical path names; J21 gives the logical path of a
  fixture file.

## Typed target variation

- **G8.** The reserved `target` module exposes the typed constants
  `target::os`, `target::arch` and `target::abi`, usable in ordinary `if` and
  exhaustive `match` with the ordinary evaluation and type rules.
- **G27.** `target::os`, `target::arch` and `target::abi` have the built-in
  fieldless enum types `target::Os` (`Macos`, `Linux`, `Windows`),
  `target::Arch` (`Aarch64`, `X86_64`) and `target::Abi` (`Darwin`, `Gnu`,
  `Msvc`); the three targets of G1 have, in order, the values (`Macos`,
  `Aarch64`, `Darwin`), (`Linux`, `X86_64`, `Gnu`) and (`Windows`, `X86_64`,
  `Msvc`).
- **G9.** All source is parsed in full; for each declared target the checker
  validates bindings, types, authority, policy and ownership in the code that
  G10 does not exclude for that target and keeps coverage per branch; an arm
  that G10 excludes for a target supplies no evidence for it.
- **G10.** For each target, outside the arms already excluded from that
  target's checking, the checker evaluates every `if` condition and `match`
  subject that is a constant expression under I19; an evaluation that would
  trap excludes no arm and keeps its run-time trap and site; a condition or
  subject depends on the target when its expression contains a pinned target
  constant (G8) or a layout query (T17), directly or through a constant it
  names, at any depth, also in an operand or arm that its evaluation does not
  reach; from that target's checking the checker excludes exactly the arms that
  the successful evaluation of a target-dependent condition or subject does not
  select; an arm not selected by a successfully evaluated non-target-dependent
  condition or subject remains subject to checking under G9 and G30, including
  application of this rule to branches nested in it, and C3 may prune it from
  the allocation analysis; a target-specific operation in code checked for a
  target is an error where it is unavailable on that target.
- **G30.** An `if` or `match` arm, right operand of `&&` or `||`, or
  `while` body that G9 requires checking and that a controlling value
  established by successful I19 constant evaluation or by I2
  short-circuiting on an already established Boolean value does not
  select is checked from the state at its entry with its internal
  control flow and exit obligations intact and with no edges from
  that portion to enclosing code in the analysis of initialization,
  ownership or loan liveness (S13, S15, S16, E4, O6, O7, O12, O21).
  An unavailable value of a constant with an established declared type
  does not prevent establishment of the enclosing I7 body solely
  because an operation in this unselected portion references it,
  unless a required static check needs the value.
- **G31.** For S11 the checker determines which paths can complete
  normally for each declared target using the controlling values
  established under I19 and I2 with that target's pinned constants
  and layout, with any target-neutral analysis deferring the
  normal-completion verdict for a path whose selection depends on
  unresolved target data (G8–G10, G30).
- **G26.** For each package in the resolved plan `check` includes every module
  of S19, also one that no product entry reaches, and applies G9 inside each
  included declaration; the `Module` facts (P11) cover the same set, and test
  discovery (X9) covers the modules of the plan's own package.
- **F13.** `check` reports every arm that no declared target checked.
- **G11.** On each reachable target an ABI-visible `extern` declaration must
  agree in normalized ABI types and calling convention with its pinned platform
  or named package binding when one supplies the symbol, and a project-defined
  symbol for which no binding supplies that target's signature requires
  `@assume_abi("basis")` on the declaration, which supplies no SDK verification
  and cannot substitute for a missing pinned input or signature set (J17, G13).
- **G12.** Versioned read-only descriptors and binding signatures ship under
  the pinned toolchain's `targets/<id>/` tree and state data layout, calling
  convention, object format, CPU baseline, deployment availability, external
  declarations, libraries and compiler helpers.
- **G13.** A host checks a target against its complete pinned signatures
  without that target's SDK; missing signature evidence makes the affected
  checking stage unavailable, and a missing native SDK or sysroot independently
  prevents any link that needs it.
- **G28.** A key naming a target in a binding catalog must be an exact
  G1 target ID, with an unknown target key invalidating the whole
  catalog and a signature-validation failure within a successfully
  decoded catalog making that section's evidence unavailable only
  for the target it names (G11, G13).
- **G29.** A target descriptor or binding catalog in JSON form is
  invalid as a whole if it contains a JSON `null` value at any depth,
  and a present field giving an operating-system or libc availability
  version must be a JSON string in the `dotted` form of chapter 11
  (J7), with omission of an optional signature availability field
  imposing no additional minimum for that field.
- **G14.** Per product and target the result records check, object emission,
  link and execution separately, each with its outcome and with the file digest
  of what that stage produced, or an unavailable reason, in its `artifact`
  field; tests for a non-host target need a configured compatible runner that
  identifies OS, architecture and native or emulated execution, and that runner
  is a setting of the machine, not a key of the plan (G23).

## Platform services

- **G15.** Internal target adapters implement the typed authority operations
  for streams, files, sockets, clocks, randomness, arguments, environment
  snapshots, allocation and OS threads through the C library and vDSO on Linux,
  libSystem on macOS, and documented Win32 and Winsock APIs on Windows; a
  necessary raw Linux call is isolated as a trusted site.
- **G16.** Synchronous byte IO reports the transferred length or a typed error
  and keeps its buffer loan until the operation completes; on a partial
  transfer followed by a failure it preserves both the byte count and the
  terminal reason, or returns the progress and documents how the next call
  observes the pending condition.
- **G17.** In an adapter, readiness means permission to retry and completion
  means a terminal result; a cancelled operation releases no storage until
  terminal success, failure or cancellation is observed.
- **G18.** Page size and allocation granularity are queried from the OS at run
  time where needed; ordinary pages are the default and large pages are
  optional.
- **G19.** The launcher or the test runner supplies a system-backed `Allocator`
  only when one is declared, and an authorized embedding adapter may supply one
  that satisfies the same contract: allocation by size and alignment with a
  typed failure, and a paired infallible release that uses the same allocator
  identity and allocation metadata.

## Linking and identity

- **G20.** Linux emits ELF through the target C driver and sysroot, macOS
  Mach-O through the Darwin driver, SDK and libSystem, and Windows COFF objects
  and PE executables through the MSVC-compatible driver, SDK and CRT.
- **G21.** An executable uses a generated C-ABI startup adapter that the target
  CRT enters; it obtains the grants and calls the language `main`; a library
  artifact has no such adapter.
- **G22.** The plan output records the actual linker, startup objects,
  libraries and CRT linkage; static libraries are allowed on every target, and
  an unsupported request for a fully static executable is rejected.
- **G23.** Two isolated builds with identical pinned inputs produce
  byte-identical unsigned objects and static libraries, independent of checkout
  path and wall time; signing and other external transformations are recorded
  separately.
- **G24.** The CPU baselines are the descriptor's fixed Apple arm64 baseline
  and x86-64-v1 on both x86 targets; effective CPU features and tool binaries
  enter the identity, and implicit host-native tuning is forbidden.

## Examples (informative)

The examples assume a module `app::main` that declares `main`, the files and
fixtures that the plan names, and a lock file that resolves the toolchain key
`stable` to immutable components (J9); the word alone pins nothing.

```
fn line_ending_width() -> usize {
    return match target::os {
        target::Os::Windows => 2,
        target::Os::Linux => 1,
        target::Os::Macos => 1
    };
}
```

```
{
  "schema": "1.0",
  "package": "app",
  "source_root": "src",
  "products": [{ "kind": "executable", "name": "app", "entry": "app::main" }],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "stable",
  "policy": ["policy/layers.rules"],
  "fixtures": {
    "layers": { "pass": "fixtures/layers/pass",
                "fail": "fixtures/layers/fail", "witness": "bad_import" }
  }
}
```

`policy/layers.rules` declares the one rule `layers`; [chapter 11](11-plan-lock-fixtures.md) gives every
key of the plan.
