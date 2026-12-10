# 08. Evaluation order and the typed IR

This chapter specifies the order of evaluation, the typed intermediate
representation and what optimization may assume.

## Evaluation order

- **I1.** Operands, the callee and then its arguments, named field initializers
  in written order, and listed array elements are evaluated strictly left to
  right, once each.
- **I2.** A short-circuit operator evaluates its right operand only when
  required; a branch evaluates only the selected arm; repeat-array
  initialization follows T9.
- **I3.** An assignment identifies and bounds-checks its destination once
  before the right-hand side, then evaluates the right-hand side, releases the
  previous initialized value and installs the replacement; the destination
  stays valid throughout.
- **I4.** A compound assignment additionally reads the old value once before
  the right-hand side and applies the ordinary checked operator before
  committing the write.
- **I5.** A call argument moves, or starts its loan, immediately when it is
  evaluated, before later arguments; a loan lasts through the call and through
  any surviving derived view; argument temporaries abandoned on an early exit
  that is not a trap are cleaned up in reverse construction order, and
  abandoning a pending `Result` remains an error under E4.
- **I6.** Computing a destination reserves its identity through the store; a
  compatible shared read on the right-hand side, as in `a[i] = a[i] + 1`, is
  permitted; an intervening move, invalidation or overlapping mutation through
  another access is an error.

## Typed IR and trusted boundaries

- **I7.** For each target the typed IR declares block parameters, ordered
  operations and explicit terminators, and preserves types, place projections,
  initialization, moves, origins, cleanup, effects, checked arithmetic, trap
  sites and source provenance before optimization.
- **I8.** The IR verifier rejects ill-typed edges, uses without dominating
  definitions, invalid place operations, incompatible loans and inconsistent
  cleanup state before native lowering.
- **I9.** A well-typed safe program whose trusted dependencies conform has
  only: specified results, permitted concurrency outcomes, typed failures,
  specified traps, divergence, or documented host failures.
- **I10.** Undefined execution is limited to a trusted operation that violates
  memory validity (live allocation, range, alignment, provenance or
  initialization), value validity, aliasing, synchronization, or the declared
  ABI and control-transfer obligations of a foreign call or callback.
- **I11.** An incorrect grant, cost or textual trust declaration invalidates
  its own certification and authorizes no optimizer assumption; only a
  specified primitive precondition can introduce undefined execution.
- **I12.** A trusted body otherwise keeps the ordinary arithmetic, trap,
  evaluation and cleanup rules, and forming a raw pointer grants no right to
  dereference it.
- **I13.** Padding has no language value and safe code cannot inspect or
  compare it; a copy of an object representation may carry padding without
  interpreting it; reading uninitialized value bytes as a typed value violates
  validity.

## Optimization and execution

- **I14.** Within a thread the implementation preserves observable IO, atomic
  synchronization, ownership-visible cleanup, and the first trap actually
  executed, with its kind and source site; order across threads follows the
  memory model of [chapter 07](07-threads.md).
- **I15.** A check is removed or merged only when every permitted execution
  keeps those observations, effects before a trap included; speculative
  execution never exposes a trap from a path not taken.
- **F7.** An earlier or merged check conforms only when every permitted
  execution keeps all preceding observable behaviour, synchronization and
  divergence included, whether the original trap is reached, and that trap's
  kind and site.
- **I16.** Native lowering preserves checked integer semantics and the float
  behaviour of T3 and E23, and attaches an overflow, alignment or no-alias
  assumption only where it is established for that operation.
- **I17.** Internal calls may be specialized or inlined and have no stable
  binary calling convention; `extern` and `@export` obey the pinned C ABI and
  match their declared representations and symbols.
- **I18.** Eliminating an unused pure computation preserves its possible traps
  and divergence; an erased or inlined operation keeps its source-level fact
  identity, while its artifact attribution may be explicitly unknown.
- **I19.** Constant evaluation accepts exactly T29 plus the pinned target
  constants, under the target's widths, layout and arithmetic; a cycle or an
  invalid evaluated operation is rejected; a finite implementation limit yields
  a distinct resource diagnostic and never selects a target branch by default.
- **I20.** The pre-optimization IR of the deterministic milestone subset is
  executable on explicit inputs by a reference interpreter; differential
  fixtures compare typed return values (I22), ordered effects, cleanup and the
  first trap with native `debug` and `release`; an unsupported foreign
  operation needs a declared test double or yields an unavailable result;
  executable semantics are required now, and until that interpreter exists a
  specification fixture is reported as such, never as a completed differential
  run.
- **I22.** Typed values are compared recursively: scalars by their bits, except
  that any NaN matches any NaN (E23); fields, array elements, and the active
  variant with its payload; padding and niche encodings are not compared; a
  data pointer is compared as null or as corresponding live region plus byte
  offset, and a view by backing region, offset, length and contents, an empty
  view in any representation the fixture contract permits.
- **I23.** A differential fixture identifies corresponding live regions by the
  paired input or allocation occurrence, and reports the comparison as
  unavailable when the correspondence of an address cannot be established.
- **I21.** Stack frame sizes and tail-call elimination are implementation
  choices; recursion has no guaranteed depth; stack exhaustion is the host
  failure of E14.

## Maintenance of this specification (informative)
- **F16.** I14 and I15 are reopened if a matched-safety comparison with Rust
  isolates a loss beyond the preregistered equivalence margin that is caused by
  preserving trap order, with IR or assembly evidence.
