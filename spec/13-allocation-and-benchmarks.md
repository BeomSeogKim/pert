# 13. Allocation contracts, cost evidence and benchmarks

This chapter specifies the `@noalloc` contract and its proof, trap-site
evidence, cost evidence, build configurations and benchmarks.

## The contract and its proof

- **C1.** `@noalloc` promises that no covered execution requests fresh dynamic
  storage; this includes failed requests of positive size, arena reservations,
  and implicit allocation by cleanup, callbacks, compiler helpers or trap
  reporting before termination.
- **C2.** Fixed automatic frames, caller-owned storage, borrowing, copying into
  existing storage, an infallible release whose implementation does not
  allocate, and the zero-length `Buffer` path are allowed; OS paging and loader
  activity outside the call are out of scope.
- **C3.** The checker analyzes reachable operations in the typed IR before any
  optimizer-dependent elimination, and prunes only branches proven unreachable
  by the specified constant and target evaluator.
- **B8.** The endian loads and stores, checked slicing, `len`, and the scalar
  conversion and arithmetic built-ins carry compiler-specified allocation-free
  summaries.
- **C4.** It computes direct-call and cleanup summaries to a fixed point across
  recursive components; an indirect call needs a function type that carries
  `@noalloc`, or a statically resolved verified callee; trust assumptions that
  may be reached are preserved through conversion and invocation, and a
  separately supplied trusted callback contributes a named boundary assumption
  unless it is fully verified.
- **C5.** A function type with the contract is written `@noalloc fn(params) ->
  T`.
- **C6.** An ordinary function value may forget a proven guarantee; conversion
  to a `@noalloc` function type requires verified or explicitly trust-dependent
  evidence.
- **C7.** A direct call to a function of the caller's own module uses that
  function's inferred summary, whatever its visibility or annotation; a direct
  call to a function of another module uses only its declared contract, and a
  callee without `@noalloc` contributes `unknown`; an indirect call follows C4,
  a foreign call C8, and a built-in its specified summary (B8).
- **C46.** For a C7 call across modules, including across packages, a passing
  declared Pert contract propagates its status and reachable assumptions, a
  missing `@noalloc` or a completed C9 failure (`COST.0001` or `COST.0002`)
  independently establishes `unknown` under D6 with one `unavailable` terminal
  at the call naming the callee, and a declared contract whose assessment was
  blocked by a failed premise carries that premise under D6 (P30, Q28).
- **C32.** For C4 and C6, a use of an immutable local binding
  initialized by a free function name, ignoring grouping parentheses
  around the initializer and the use, retains the allocation
  evidence available under C7 for that declaration even if the
  binding has an ordinary function type, and a call through that
  binding contributes the summary for a direct call to the
  declaration (C3, C27).
- **C48.** For C4 a C32 binding uses only the named callee even at a contracted
  type, while every other indirect call through a C5 type combines the
  applicable C4 boundary assumptions and the summaries of all functions formed
  as values of that exact Pert function type in the selected target and plan
  view after admitted C6 conversions.
- **C50.** For C48 match parameter types and modes by position, result type,
  origin by position or `static`, and the presence of each of the A12 and C5
  obligations, ignoring parameter names, preserving A12 preconditions at their
  origins and excluding Y11 C pointers (T25, Y10).
- **C51.** A C48 call to a possible callee has one `call` step from the calling
  declaration to that callee at the indirect call expression, with no step for
  a conversion or a synthetic node.
- **C8.** `@noalloc` on an `@export` covers its ABI adapter through return or
  termination; an `extern` contributes unknown unless `@assume_noalloc` records
  its basis.

  For a reached written call to an A13 declaration whose C8
  contribution is unknown for lack of an A15 allocation basis,
  contribute one `unavailable` terminal owned by the calling
  declaration and naming the foreign declaration. Its span is the
  call expression through its closing parenthesis, excluding grouping
  around the whole call. For a D28 query directly selecting that
  foreign declaration with the same computed C8 contribution,
  contribute one `unavailable` terminal at its V33 declaration
  span, owned by that declaration and with no callee.
- **C9.** A report separates the declared status from the proof status —
  `verified`, `trust_dependent`, `may_allocate` or `unknown` — and a declared
  promise passes only under the first two, with every reachable assumption
  listed.
- **C10.** A failure reports the promised function, target, build identity and
  a shortest witness of call and cleanup edges to an allocation or unavailable
  guarantee, choosing among equal lengths by the lexicographically least
  sequence from the promise to the terminal site of tuples (logical path, start
  offset, end offset, kind, owner declaration ID, callee declaration ID or
  empty), using source origins for implicit operations, the labels `call` and
  `cleanup` for edges and `allocation` and `unavailable` for terminal sites,
  numeric order for offsets and UTF-8 byte order for text.

  For C10, a source origin consists of a D3 span and the D23 declaration
  containing it. This provision applies to reached implementation work
  with a trigger listed below or an origin already fixed by another
  rule. Upon entry into an unnamed implementation, pass on the
  triggering origin without adding an entry step. A step with its own
  independently established source origin uses that origin. Otherwise
  a step in unnamed work implementing the same trigger inherits its
  origin unchanged.

  A followed transfer to a D23 declaration contributes one step at
  the transfer's origin naming that callee. Label the transfer that
  performs a release `cleanup` and an ordinary call `call`, including
  an ordinary call made during release. A terminal at an independently
  established opaque boundary is one `unavailable` at that boundary's
  origin, naming a resolved callee when present. When the opacity is
  inside a followed declaration, keep the incoming transfer and place
  the terminal at the inner boundary. C46, D6, C51 and C47/C52 apply.
  The C8 rules determine the contribution of a foreign invocation.

  Use the following spans for the listed triggers.

  | Trigger | D3 span |
  |---|---|
  | Trap reporting | The triggering operation with the C49 delimiters |
  | `return`, `break`, `continue` | The written transfer through its grammar-included semicolon or, for S33, through its last token |
  | Propagation | The postfix propagation expression through `?`, excluding grouping around the whole expression |
  | Normal block fall-through | The exited block's closing brace token |
  | Replacement release | The assignment from the destination through its semicolon |
  | Explicit cleanup or join | The whole call through its closing parenthesis, excluding grouping around the whole call |
  | Thread reservation or reached worker dispatch | The `thread::spawn` head through its outer argument list for reservation and the inner worker call through its closing parenthesis for dispatch |
  | Export adapter entry or return at the ABI boundary itself | The whole `@export(...)` attribute when another rule does not already fix the operation's origin |
  | Release already established as caused by a written discard | The discard statement through its semicolon |

  A release or implicit join caused by a transfer uses that transfer's
  origin, including I5 argument abandonment, H2 pre-dispatch
  reservation release and O23 subreleases. H4/H22 use the applicable
  scope exit or F2 call.
- **C27.** A function's proof status is the first that applies over its
  reachable call and cleanup edges (C4): `may_allocate` if a path reaches a
  request for fresh dynamic storage within C1, the paths that C2 permits
  excluded; `unknown` if one reaches a callee or operation with no available
  guarantee; `trust_dependent` if a reached summary rests on a trust
  assumption; otherwise `verified`; the witness of C10 is the shortest one for
  the status reported.
- **C47.** For C9 the witness is empty for `verified`, ends at the chosen C52
  origin with a terminal labelled `unavailable` for `trust_dependent`, and
  otherwise follows C10 and C27, minimizing step count including the terminal
  and breaking ties by C10 within the selected status.
- **C52.** The assumptions of C9 include every distinct reachable A15
  allocation basis at the span of its foreign declaration, named C4 callback
  assumption at its boundary call and A11 obligation relied on at each call of
  a trusted raw primitive, independently of the status that selects the
  witness.
- **C53.** An A11 annotation alone or an ABI assumption alone contributes no
  allocation assumption, and a separately supplied C callback without an
  allocation guarantee contributes `unknown` even inside a trusted body (A15,
  A23, C4, C8).

## Trap-site evidence

- **C33.** For each target and configuration the checker follows all paths from
  the entry of each analyzed definition in the typed IR of I7 before
  optimization, omitting exactly the successors excluded by G10 or left
  unselected by successful I19 evaluation or I2 short-circuiting under G30.
- **C34.** Each reached source operation contributes one candidate site per
  applicable B10 kind in the table below, including discarded computations,
  indices in destinations and the ordinary operator of a compound assignment
  (I3, I4, I18).
- **C35.** A candidate site is removed exactly as specified in the table and
  C36, where a constant operand is a constant expression under I19 (including
  T29, T35 and pinned target constants) whose evaluation succeeds on this
  target.
- **C36.** Integer division and remainder lose `zero_divisor` exactly for a
  constant nonzero divisor, and signed division loses `integer_overflow`
  exactly for a constant dividend unequal to the type's minimum or a constant
  divisor unequal to `-1` (E18).

| Source operation | Candidate kind | Removal |
|---|---|---|
| Integer `+`, binary `-`, `*` or signed negation (E16), excluding a minus applied directly to a literal under T2 | `integer_overflow` | All operands constant and exact result representable |
| Integer `/` or `%` (E18) | `zero_divisor` | C36 |
| Signed integer `/` only (E18) | `integer_overflow` | C36 |
| Shift (E20) | `invalid_shift_count` | Constant count in `[0, width)` |
| Index (T13) | `index_out_of_bounds` | Constant index below `N` and the immediately indexed operand has static type `[T; N]` |
| `assert` (E10) | `assert_failed` | Constant true argument |
| `assert_eq` (X6) | `assert_failed` | Two constant arguments equal under E25–E27 |
| `unreachable` (E10) | `unreachable_executed` | Never |

- **C37.** Function summaries are the least fixed point under union of each
  definition's retained sites and unavailable edges with the summaries of its
  callees under C38 and C44, across all modules and packages of the resolved
  plan.
- **C38.** The checker takes an intrinsic's direct effect from the Trap column
  of [chapter 09](09-intrinsics-and-attributes.md), adds a `call` edge for a
  call to an analyzed Pert definition made directly or through a C32 binding,
  and treats every remaining call, including any foreign call or call to a
  failed definition, as an unavailable edge regardless of allocation evidence.
- **C39.** A function's trap-site evidence has the first applicable status in
  this order, `may_trap` if the summary contains a retained site, `unknown` if
  it contains an unavailable edge, otherwise `no_site`.
- **C40.** The witness is empty for `no_site` and otherwise consists of zero or
  more `call` steps followed by one terminal for the selected status,
  minimizing the number of steps including the terminal and breaking ties by
  the tuple sequence order of C10.
- **C41.** Trap-site evidence is a static estimate under C14 returned by
  `trap-witness` (D25, V32) and affects neither acceptance nor execution.
- **C42.** The analysis follows source evaluation order including operands and
  arguments, the one evaluation of a repeated value even at zero length (T9)
  and both possible loop successors after evaluating the bounds or iterable of
  S14 once even when no iteration would execute, with no site or edge for
  generated stepping, element selection or other operations introduced solely
  by lowering.
- **C43.** C35 uses no local binding propagation, range reasoning, algebraic
  identity, preceding guard or inferred slice extent, and a required constant
  evaluation rejected under I19 contributes no run-time site.
- **C44.** Only successful dispatch after argument evaluation (H1, H2)
  contributes the worker's one `call` edge or unavailable edge at the worker
  call expression, with no site or edge for intrinsic cleanup (O25), joining,
  ABI marshalling, compiler-generated adapters or trap reporting.
- **C45.** For C40 the terminal is the B10 kind at a retained site for
  `may_trap` or `unavailable` at the call for `unknown`, with the callee ID
  exactly when the call resolves to a named declaration.
- **C49.** For C34, C40 and the corresponding E11 trap the D3 span is the whole
  source expression for the operation excluding parentheses grouping that
  expression, including the base and closing bracket for an index, the whole
  call through its closing parenthesis for a call, and the entire assignment
  through its semicolon for the operator of a compound assignment.

## Cost evidence

- **C11.** Allocation sites, implicit release sites and copy byte sizes are
  static estimates from the typed IR; a copy of run-time size reports a
  symbolic size or unknown.
- **C12.** Residual bounds and overflow checks, missed-vectorization remarks,
  padding, native frame sizes and machine-code bytes are static estimates
  derived from the artifact, each recording method, unit and precision; absent
  backend evidence yields unknown.
- **F14.** A residual-check item records the compiler-supported reason the
  check remained, from a published set that separates "range not proven" from
  "kept for trap order", or `unknown` with its evidence stage when no reason is
  available.
- **C13.** A missing vectorizer remark never certifies vectorization; an
  eliminated, merged, inlined or unmapped function never silently acquires an
  attributed cost of zero.
- **C14.** Every report item carries its kind, its evidence class (static
  estimate, measured event or unknown), target and configuration, artifact or
  IR identity, source spans and the available inlining chain.
- **C15.** `query ir` and `query asm` take an exact function identity and build
  plan and return stage-labelled IR or disassembly with addressed instruction
  ranges, inline origins, and the reason for any missing or ambiguous mapping.

## Build configurations

- **C16.** There are two configurations, `debug` and `release`; they may differ
  in optimization and symbols and never in specified behaviour; instrumentation
  is a component of the identity, not a third configuration.
- **C17.** The resolved identity includes the configuration, effective flags,
  CPU features, target, SDK, toolchain, instrumentation and the digest of any
  profile data.
- **C29.** Effective flags are the phase's actual ordered option vector after
  the pinned toolchain has resolved aliases, explicit settings, implied
  settings and defaults, with defaults already fixed by other identity
  components needing no duplicate flag, and effective checking options for P16
  are the settings of that invocation that can affect checking, its coverage or
  its facts, whose equality must be established before reusing a fixture
  result.

## Benchmarks and measurement

- **C18.** `@bench` marks a module-level function that takes one `read Bytes`
  fixture and returns a `u64` checksum; the plan pairs it with an exact
  benchmark ID, a fixture digest, the expected checksum and a workload unit.
- **C19.** `bench` measures only the declared body through an opaque harness
  boundary, consumes and verifies every returned checksum, and records setup,
  teardown and instrumentation separately.
- **C20.** Two builds may be compared for the same benchmark ID and runnable
  target when their resolved fixture digest, expected checksum, workload unit
  and units per call, warm-up count, sample count, batch size, measurement and
  instrumentation mode, and C28 margin including its absence match, with both
  build identities and their differences recorded, a recorded seed randomizing
  order within each measured pair after fixed warm-up per arm, and reproduction
  using the same settings, seed and C30 procedure including resample count, A
  being the build of the record and B the other build (V22).
- **C21.** A single-build run reports its raw samples, units, batch size,
  warm-up count and the minimum, median and maximum of the samples (V22); the
  paired ratio of C30 and its seeded 95% paired bootstrap interval, with the
  quantile method and a positive resample count recorded, each resample holding
  as many whole pairs as the original, require two valid, non-empty, matched
  arms and a defined ratio, and are otherwise reported as unavailable with the
  reason.
- **C30.** After warm-up, measured pair i contains one timed batch from each
  arm in the seed-randomized order of C20, recorded at index i of `samples_ns`
  and `samples_b_ns` respectively, and the reported A/B ratio is the V22 median
  of the per-pair time ratios with a 95% interval from the 2.5th and 97.5th
  percentiles of that same median on bootstrap resamples of whole pairs with
  replacement, using the seed, resample count and a `method` identifying the
  reproducible order-generation, resampling and quantile algorithms, with a
  missing mate or zero B duration making the ratio and interval unavailable
  under C21.
- **C31.** A comparison begins its next measured pair only after both samples
  of the current pair have been recorded, retaining any single sample from the
  final incomplete pair and reporting the ratio and interval unavailable with
  `not_measured` for a missing mate or `not_observable` for a zero B duration
  in otherwise complete pairs.
- **C22.** The evidence records CPU, OS, clock, concurrency, affinity and power
  settings where they can be observed, and marks the rest unavailable; latency
  percentiles require individual latency samples.
- **C23.** `test` and `bench` can request an instrumented measurement of
  allocation attempts, successful allocations and cumulative requested and
  granted bytes, scoped to the invocation and its joined work; an opaque
  foreign allocator is reported as unknown coverage.
- **C24.** An uninstrumented throughput run and an instrumented allocation run
  have distinct identities, and absent coverage never produces a measured zero.
- **C25.** Benchmark exit status follows X14: a checksum mismatch fails, an
  invalid protocol is an invocation error, and a valid but inconclusive
  comparison exits 0 with the outcome `inconclusive`, which is never evidence
  that a budget was met.
- **C26.** The preregistered C28 time-ratio margin determines the tool's
  comparison verdict, a throughput or allocation limit for a performance claim
  is stated before the run with its workload, measured quantity, units and
  acceptance condition and is assessed only from corresponding C18–C24
  evidence, and the compiler's built-in cost errors cover a declared `@noalloc`
  promise that fails C9 or a conversion to a `@noalloc` function type that
  lacks the evidence required by C6 (C27, D5).
- **C28.** A margin is a ratio `m > 0` recorded per benchmark ID in the plan,
  hence in the plan identity of both arms (C20); builds A and B are equivalent
  when the 95% paired bootstrap interval of the time ratio A/B (C21) lies
  within `[1/(1+m), 1+m]`; A loses beyond the margin when the interval lies
  wholly above `1+m`, and B loses beyond it when the interval lies wholly below
  `1/(1+m)`; any other result, a missing margin included, is `inconclusive`
  (C25).

## Examples (informative)

```
@noalloc
pub fn checksum(src: read Bytes) -> u64 {
    var sum: u64 = 0;
    for b in src {
        sum = wrapping_add(sum, convert<u64>(b));
    }
    return sum;
}

@bench
fn bench_checksum(input: read Bytes) -> u64 {
    return checksum(input);
}
```
