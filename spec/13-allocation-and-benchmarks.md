# 13. Allocation contracts, cost evidence and benchmarks

This chapter specifies the `@noalloc` contract and its proof, trap evidence,
cost evidence, build configurations and benchmarks.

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
- **C32.** For C4 and C6, a use of an immutable local binding
  initialized by a free function name, ignoring grouping parentheses
  around the initializer and the use, retains the allocation
  evidence available under C7 for that declaration even if the
  binding has an ordinary function type, and a call through that
  binding contributes the summary for a direct call to the
  declaration (C3, C27).
- **C8.** `@noalloc` on an `@export` covers its ABI adapter through return or
  termination; an `extern` contributes unknown unless `@assume_noalloc` records
  its basis.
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
- **C27.** A function's proof status is the first that applies over its
  reachable call and cleanup edges (C4): `may_allocate` if a path reaches a
  request for fresh dynamic storage within C1, the paths that C2 permits
  excluded; `unknown` if one reaches a callee or operation with no available
  guarantee; `trust_dependent` if a reached summary rests on a trust
  assumption; otherwise `verified`; the witness of C10 is the shortest one for
  the status reported.

## Trap evidence

- **C33.** For each target and configuration the checker starts at function
  entry in the typed IR of I7 before optimization and follows every
  control-flow successor except those excluded by G10 or left unselected by
  successful I19 evaluation or by I2 short-circuiting under G30.
- **C34.** Each reached operation contributes exactly the candidate sites for
  its applicable B10 kinds under E9, E10, E16, E18, E20, T13 and X6, including
  destination indices, compound operators and discarded computations (I3, I4,
  I18).
- **C35.** A candidate site is removed exactly when the condition under which
  its kind traps evaluates to false using only operands successfully evaluated
  under I19 and fixed array lengths, an `assert` or `assert_eq` being judged
  on its argument values (E10, X6); a candidate site that is not removed is a
  retained site.
- **C36.** For a division or remainder of E18, a divisor evaluated under I19
  to a nonzero value removes the `zero_divisor` candidate, and a dividend so
  evaluated to a value other than `MIN`, or a divisor so evaluated to a value
  other than `-1`, removes the `integer_overflow` candidate of a signed
  division.
- **C37.** Function summaries are the least fixed point obtained by combining
  retained sites and unavailable edges with the inferred summaries of reached
  Pert callees, spawned workers, adapters and cleanup across all modules and
  packages of the resolved plan.
- **C38.** The checker takes the direct effect of an intrinsic from the Trap
  column of [chapter 09](09-intrinsics-and-attributes.md), uses the available
  checked body of a Pert definition for a direct call or a call through a
  binding matching C32, and counts every remaining call, including any foreign
  call or call to an unavailable Pert body, as an unavailable edge regardless
  of allocation evidence.
- **C39.** The report takes the first applicable status from the function
  summary: `may_trap` for any retained site, `unknown` for any unavailable
  edge, otherwise `no_site`.
- **C40.** The witness is empty for `no_site` and otherwise follows C10's
  shortest path and tuple ordering to a terminal explaining the selected
  status, using `call` for worker dispatch and adapter calls, and the B10
  identifier in place of `allocation` in the tuple.
- **C41.** Trap evidence is a static estimate under C14 and changes neither
  acceptance nor execution.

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
