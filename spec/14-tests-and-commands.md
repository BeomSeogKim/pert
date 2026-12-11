# 14. Tests and commands

This chapter specifies tests, the commands of the toolchain and the contract of
their results.

## Tests

- **X1.** A function marked `@test` is a uniquely named module-level function
  that returns unit; it is compiled only in the test plan and has the ordinary
  access and imports of its defining module plus the test-only imports of X26.
- **X26.** `@test` without arguments may precede a top-level `import` (S21);
  that import binds its module only inside the `@test` functions of its module
  and is an `Import` fact only in test plans (P9), and S23 and S27 apply to it
  there; an import without `@test` is an `Import` fact in every plan, whatever
  uses it, and is an error when it has a resolved use on a declared target,
  test code included, and every such use is inside `@test` functions, unless
  code outside `@test` functions that no declared target checked could contain
  a use of it (S37): then no error is raised and the result reports incomplete
  coverage; adding `@test` to that import is offered as its mechanical fix
  under the conditions that S27 sets for removing an import.
- **X29.** The test view used by `test` regardless of selection and by `query
  test-ids` includes every X1 declaration and every module-level X26 import of
  the plan's own package, with `query test-ids` enumerating the X9 selectable
  IDs without compiling or running tests; dependencies, other commands and
  isolated fixture checks use the ordinary view of their respective packages,
  in which semantic checking, when performed, checks test declarations and
  test-only imports as source under G9, G10, G26, S27 and X26 but produces no
  facts for those declarations or imports and compiles no test code; caches
  distinguish the views for view-dependent facts and results without changing
  the command-independent V7 plan ID.
- **X30.** A Pert source reference to an X1 test function as a
  direct callee or as a T25 function value is allowed only
  inside the body of an `@test` function of the same package,
  subject to the applicable visibility and import rules (S21,
  S22, X26), with `NAME.0001` at a reference outside that scope
  in either view under X29.
- **X2.** A test ID is the resolved package identity, the module path and the
  function name, written as the declaration path, as in
  `app::codec::hot::valid`; it excludes source hash and line number; renaming
  or moving a named component changes the ID.
- **X3.** Table cases are ordinary local arrays and loops; a declared fixture
  input enters the plan by logical path (G25) and byte hash.
- **X4.** A test starts with only the runner-supplied capabilities it requests
  (A9); a requested temporary-directory capability grants one fresh private
  directory per execution.
- **X5.** `assert` follows E10; an unexpected trap, abnormal exit, timeout or
  runner failure never passes a test.
- **X6.** `assert_eq(a, b)` requires operands that support `==`, evaluates and
  borrows both once in source order, keeps any `Result` obligation, traps as a
  failed `assert` when they differ, and the runner's evidence then includes
  bounded built-in renderings of both operands with explicit omission markers.
- **X7.** `@test(trap = kind)` passes only with the trap evidence of E13 from
  the designated test child after entry, and records kind, source span and
  termination.
- **X8.** A negative compile fixture is an isolated plan with an exact fixture
  ID, the expected diagnostic codes, rule IDs where they apply, and marked
  primary locations; it passes only when checking completes with exactly the
  expected primary errors, and never counts as runtime execution.
- **X9.** With no selectors `test` selects every X1 test in the discovery
  modules of the plan's own package and every entry of that package's
  `compile_fixtures` by its J21 fixture ID, an explicit ID selects exactly its
  matching member of this set, and an unmatched ID or empty discovery fails
  even if other items passed.
- **X10.** Every selected item records its selection, target, evidence of body
  entry or of the fixture check, and its outcome: pass, fail, skipped with a
  reason, timeout or unavailable; if any selected item is skipped or
  unavailable, the suite cannot pass and the command outcome is `incomplete`
  when its row is the first applicable row of V4.
- **X11.** Runtime tests run in separate processes that the external test
  runner creates, may run concurrently up to the plan's limit, have finite
  recorded deadlines, and report results sorted by ID and target, independent
  of scheduling.

## Commands

- **X27.** The toolchain is one command named `pert`, and every command of this
  specification is invoked as `pert <command>`.

- **X12.** `plan` resolves and shows inputs; `check` validates semantics and
  project rules; `build` runs `check` on the identical plan and then produces
  the plan's linkable artifacts without running them; `check` and `build` use
  the `debug` configuration by default and select `release` with `--config
  release` (C16); `run` builds and launches one executable; `test` verifies the
  selected tests; `bench` measures the selected benchmarks under the declared
  protocol.
- **X13.** `fmt` formats or checks formatting; `query` retrieves compiler
  facts, test IDs included; `explain` renders the meaning and evidence of a
  diagnostic code or of a recorded occurrence; `guide` shows the language guide
  (D15).
- **X14.** Exit status is 0 for a satisfied request, 1 for a completed negative
  result (a non-zero program exit and a failing test included), 2 when no
  verdict could be reached (an invalid invocation, a missing prerequisite, an
  unsupported construct, a failed launch or an incomplete test run), and 3 for
  an internal tool failure; the envelope distinguishes the causes, and [chapter
  16](16-result-schemas.md) lists every outcome with its status.

## Result envelope

- **X15.** With `--json` every command emits exactly one UTF-8 JSON result on
  standard output; the application's own output is captured separately as byte
  streams and cannot introduce fields or records into the tool result.
- **X16.** Human rendering and machine output come from the same result; a
  missing, truncated or undecodable envelope never certifies success.
- **X17.** Without `--json` the result is rendered as compact line-oriented
  text whose line grammar is versioned with the schema, with user strings
  escaped and truncation explicit; both renderings carry the same outcome and
  identify the same underlying evidence, with grouping and display limits as
  specified in V16 and V25 to V29.
- **X18.** An envelope carries: schema major and minor, command, requested
  selectors, resolved plan ID, input content hash, targets and configuration,
  toolchain and rule-set identities, the policy-baseline result, outcome,
  diagnostics, format status, evidence, and monotonic elapsed durations;
  [chapter 16](16-result-schemas.md) gives every key.
- **X19.** An unresolved field carries an explicit unavailable reason,
  including on an argument or plan error, and observed durations, cache hits
  and local timestamps from executing the command are excluded from the
  identities of its inputs, plan, policy, toolchain and build (P18, V3,
  V6–V10).
- **X20.** A diagnostic carries a stable code, severity, target, message, the
  primary byte span where one exists, related evidence, and the project rule ID
  for a rule violation.
- **X21.** A new optional field is a minor change; an incompatible meaning
  needs a new major; a consumer never reads an unknown outcome value as
  success.
- **X28.** Every content digest, and every identity that a rule defines as a
  digest or a hash, is SHA-256 over the specified bytes, written `sha256:`
  followed by 64 lowercase hexadecimal digits; structured identifiers such as
  test IDs, target IDs and diagnostic codes keep their specified forms.

## Plan, stages and run

- **X22.** The plan lists package, module and dependency identities, source and
  fixture digests, the declared products, targets and effective deployment
  floors, SDK, linker and compiler identities, flags, entry points, policy and
  exemptions, and declared runner inputs, using stable logical paths (G25)
  where they exist.
- **X23.** Each target records the stages actually completed; a type-check
  result never supplies link or execution evidence.
- **X24.** `run` records whether the child launched and its normal exit value,
  an evidenced language trap, an abnormal signal or platform code, or a
  timeout, separately from the exit status of the `pert run` command (V5).

## Incremental conformance

- **X25.** The conformance suite replays insertions, edits, deletions and
  changes of dependency, target and policy, and compares normalized full
  diagnostics, facts, selected tests and target outcomes with an empty-cache
  run on identical inputs; timings and cache provenance are excluded.

## Examples (informative)

```
@test
fn addition() {
    assert_eq(1u8 + 2u8, 3u8);
}

@test(trap = integer_overflow)
fn overflow() {
    var n: u8 = 255;
    n += 1;
}
```
