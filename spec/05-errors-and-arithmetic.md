# 05. Errors, traps and arithmetic

This chapter specifies recoverable errors, traps, integer and floating-point
arithmetic, comparison and byte order.

## Errors and obligations

- **E1.** Any value type can be the `E` of `Result<T, E>`; ordinary nominal
  enums declare error variants and their payloads.
- **E2.** `x?` on a `Result` evaluates `x` once, yields the `Ok` payload or
  returns `Err` with its original payload at once, and requires an enclosing
  function whose `Result` has the identical `E`.
- **E3.** Converting an error or attaching context is explicit construction on
  an `Err` arm, under the ordinary ownership, allocation and cleanup rules.
- **E4.** Every `Result` received or constructed on a path that completes
  normally is matched exhaustively, propagated, or transferred to another owner
  that inherits the obligation, also through aggregates.
- **E5.** An unused binding, a wildcard discard, an overwrite or an implicit
  drop does not discharge a `Result`; an explicit `Err(_) => {}` arm does,
  provided its payload holds no pending `Result`.
- **E6.** An `Option` may be discarded explicitly or matched exhaustively, has
  no truth value and does not support `?` in v0.
- **E7.** Constructing, returning or propagating an error performs no implicit
  allocation, formatting or stack-trace capture; a `noalloc` function certifies
  its explicit error-path work as well.
- **E8.** Acquiring dynamic storage returns a typed `Result` with allocation
  failure on the `Err` path, and leaves caller-owned inputs valid as the
  constructor's signature states.
- **E30.** An exhaustive `match` on an owned `Result` — a temporary, `move(e)`,
  or a named owning place matched without `move` — discharges its outer
  obligation on the selected arm; matching through a `read` or `write`
  parameter or through a borrowed payload discharges no obligation of the
  owner; nested obligations stay under E4, E5 and F1.
- **E31.** A value is treated as containing a pending `Result` for
  E4 and E5 wherever an owned outstanding obligation is present
  in any variant or component still possible in the checking state,
  including a call result whose active variant is unknown, and
  discarding or overwriting that value, or abandoning it on a
  normal exit including the error exit of another `?`, is
  `RESULT.0001` unless the obligation is discharged or transferred
  (E2, E6, E30, F1, I5, O22).
- **E32.** For E31, in one execution of an integer-range
  `for` (S14), checking an assignment to `a[i]` whose
  base `a` denotes the same array storage across iterations
  and whose index `i` is the loop binding distinguishes
  elements selected by different iterations of that
  assignment when checking for an overwrite (I3).

## Traps and process termination

- **E9.** The complete list of language trap kinds in v0 is: integer overflow,
  integer zero divisor, invalid shift count, out-of-bounds index, failed
  `assert`, executed `unreachable`.
- **B10.** Each trap of E9 has one stable identifier shared by attributes and
  runner evidence: `integer_overflow`, `zero_divisor`, `invalid_shift_count`,
  `index_out_of_bounds`, `assert_failed`, `unreachable_executed`; evaluating an
  out-of-bounds index in ordinary run-time code traps at its source site even
  when the value is discarded or the compiler could prove the failure, while an
  invalid required constant evaluation follows I19.
- **E10.** `assert(condition)` evaluates its `bool` argument once and traps on
  `false`; `unreachable()` traps when executed; both behave the same in the
  `debug` and `release` configurations (C16).
- **E11.** A trap ends the process without unwinding or cleanup, and its kind
  and source span are available to the external test runner (X11) from
  build-linked data, also for optimized code.
- **E12.** In the standalone execution ABI `main` returns a `u8` exit status; a
  trap terminates through `SIGABRT` on Linux and macOS and with the reserved
  process code `0xE0000001` on Windows.
- **E13.** An expected-trap test runs in a child process and passes only on the
  matching termination plus compiler-identified evidence of the expected trap
  kind; an arbitrary crash fails it.
- **E14.** Recursion is permitted; stack exhaustion, host kills, faults in
  trusted code and external resource termination are abnormal host outcomes
  with no portable source location or cleanup guarantee.
- **E15.** No well-typed conversion in [chapter 03](03-types-and-layout.md)
  traps: each one is total or returns `Option`; typing and constant-expression
  errors precede execution.

## Integer arithmetic

- **E16.** The integer types of T1 have two's-complement bit semantics; `+`,
  `-`, `*` and signed unary `-` trap when the exact result is not
  representable.
- **E17.** For add, sub, mul and signed neg, `wrapping_OP` reduces modulo
  2^width, `saturating_OP` clamps to the representable interval and
  `checked_OP` returns `None` exactly on overflow.
- **E18.** Integer division truncates toward zero and a non-zero remainder has
  the dividend's sign; both trap on a zero divisor; `MIN / -1` traps as integer
  overflow and `MIN % -1` yields zero.
- **E19.** `checked_div` and `checked_rem` return `None` exactly when the
  ordinary operator would trap.
- **E20.** A shift takes two operands of the same integer type and a count in
  `[0, width)`, trapping otherwise; `<<` discards high bits; `>>` extends the
  sign for signed types and shifts in zeros for unsigned ones.
- **E21.** `~`, `&`, `|` and `^` operate on exactly the width of the integer
  type, with no promotion.
- **E22.** On every integer type and without ever trapping: `rotate_left` and
  `rotate_right` take a `usize` count modulo the operand width and return the
  operand type; `swap_bytes` reverses the bytes; `count_ones`, `leading_zeros`
  and `trailing_zeros` return `usize`, and both zero counts of a zero operand
  equal its width.

## Floats and comparison

- **E23.** Float `+`, `-`, `*`, `/` and unary `-` follow T3, with gradual
  underflow, signed zeros, infinities and IEEE NaN results; exceptions are
  masked and no NaN payload is guaranteed; float operations never trap.
- **E24.** Float comparisons are unordered on NaN (only `!=` yields `true`);
  positive and negative zero compare equal.
- **E25.** Integers, floats and `char` of the same type support equality and
  ordering; `bool`, fieldless enums and unit support equality only, and `() ==
  ()` is `true`.
- **E26.** `==` and `!=` are also defined structurally on structs, enums,
  arrays, `Option` and `Result` whose parts all support `==`, and never on
  slices, views, `Text` or `Buffer`, whose contents are compared by a named
  function, `equal_elements` or `equal_text` (K8).
- **E27.** A structural comparison borrows its operands, compares discriminants
  before active payloads, short-circuits in declaration and index order and
  ignores padding.
- **E28.** Equality never discharges a `Result` obligation (E4), so a `Result`
  constructed only to be compared is an error; a `Result` is handled by
  matching it.

## Byte order

- **E29.** `load_le<T>`, `load_be<T>`, `store_le<T>` and `store_be<T>` for
  fixed-width integer `T` take a byte sequence and a `usize` offset, accept
  unaligned offsets, and return a typed bounds error without reading or writing
  any byte when the full width does not fit.
- **B11.** For fixed-width integer `T`, `load_le<T>(src: read Bytes, at:
  usize)` and `load_be` with the same parameters return `Result<T,
  BoundsError>`, and `store_le<T>(dst: write Bytes, at: usize, value: T)` and
  `store_be` with the same parameters return `Result<(), BoundsError>`;
  `BoundsError` is a built-in enum with the single fieldless variant
  `BoundsError::InsufficientRange`.

## Examples (informative)

```
enum DecodeError {
    Truncated,
    InvalidTag
}

fn body_len(src: read Bytes) -> Result<usize, DecodeError> {
    let n = match load_be<u32>(src, 0) {
        Ok(v) => v,
        Err(_) => return Err(DecodeError::Truncated)
    };
    return Ok(convert<usize>(n));
}
```
