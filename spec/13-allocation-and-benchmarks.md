# 13. Allocation contracts, cost evidence and benchmarks

This chapter specifies the `@noalloc` contract and its proof, cost evidence,
build configurations and benchmarks.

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
- **C8.** `@noalloc` on an `@export` covers its ABI adapter through return or
  termination; an `extern` contributes unknown unless `@assume_noalloc` records
  its basis.
- **C9.** A report separates the declared status from the proof status —
  `verified`, `trust_dependent`, `may_allocate` or `unknown` — and a declared
  promise passes only under the first two, with every reachable assumption
  listed.
- **C10.** A failure reports the promised function, target, build identity and
  the shortest witness of call and cleanup edges to an allocation or to an
  unavailable guarantee, with ties broken by stable site identity.
- **C27.** A function's proof status is the first that applies over its
  reachable call and cleanup edges (C4): `may_allocate` if a path reaches a
  request for fresh dynamic storage within C1, the paths that C2 permits
  excluded; `unknown` if one reaches a callee or operation with no available
  guarantee; `trust_dependent` if a reached summary rests on a trust
  assumption; otherwise `verified`; the witness of C10 is the shortest one for
  the status reported.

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

## Benchmarks and measurement

- **C18.** `@bench` marks a module-level function that takes one `read Bytes`
  fixture and returns a `u64` checksum; the plan pairs it with an exact
  benchmark ID, a fixture digest, the expected checksum and a workload unit.
- **C19.** `bench` measures only the declared body through an opaque harness
  boundary, consumes and verifies every returned checksum, and records setup,
  teardown and instrumentation separately.
- **C20.** A comparison of two builds requires matching protocol, fixtures,
  workload units and runnable target; it records both build identities and
  their configuration differences, and uses a recorded seed to randomize the
  order within each measured pair after a fixed warm-up per arm; A is the build
  of the record and B the other build (V22).
- **C21.** A single-build run reports its raw samples, units, batch size,
  warm-up count and the minimum, median and maximum of the samples (V22);
  paired ratios and a seeded 95% paired bootstrap interval, with quantile
  method and resample count recorded, require two valid, non-empty, matched
  arms and a defined ratio, and are otherwise reported as unavailable with the
  reason.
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
- **C26.** Preregistered throughput, allocation and equivalence margins govern
  comparison reports, and the compiler's built-in cost errors cover a declared
  `@noalloc` promise that fails C9 or a conversion to a `@noalloc` function
  type that lacks the evidence required by C6 (C27, D5).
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
