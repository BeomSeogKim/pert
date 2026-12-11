# 09. Intrinsics and attributes

This chapter gives the intrinsic and attribute signatures, the built-in types
and the authority entries that its tables specify.

## Reading the signatures

- **B5.** A general standard library is outside the v0 specification; a
  versioned table of intrinsic signatures and contracts (this chapter) is
  published for every operation that a normative example or the milestone uses,
  and an OS operation is claimed as supported only with a callable signature.

Table version 1.0. The rules cited in a row are the contract of its operation.

| Table notation | Meaning |
|---|---|
| `I`, `J` | Any T1 integer, including `isize` and `usize` at the declared target width |
| `W`, `Z`, `F` | A fixed-width T1 integer, a signed T1 integer, an IEEE float (`f32` or `f64`), respectively |
| `T`, `S` | Type variables inferred independently for each call, subject to the row's constraints |
| Angle brackets in the Name column | Exactly one explicit destination or element type argument in source (B4) |
| No angle brackets in Name | No explicit type arguments, including on operations with inferred operand types |
| Parameters | `read` is shared, `write` is exclusive and written `write place` at the call, and an unmarked parameter is by value (O4, O8–O10) |
| Trap | Direct E9 trap on valid inputs after evaluating the arguments, excluding traps while evaluating arguments or executing separate code (I1, I5) |
| Cost `free` | Intrinsic has a compiler-specified allocation-free summary under C1–C3 |
| Cost `proof` | Apply C1–C10 and C27 to the indicated cleanup, reporting or platform implementation |
| Cost `alloc` | May request fresh dynamic storage, subject to the explicitly specified empty-input case |
| Const `yes` | Permitted with constant operands under T29 and I19 on the declared target |
| Const `array` | Permitted with a constant array operand under T35 and I19 on the declared target |
| Privilege | `—` needs no grant or trusted body, a grant type names an explicit parameter, and `trusted` requires an A11 body |

- **K1.** When an operation has the corresponding roles, its arguments appear
  in the order grant, receiver or destination (otherwise source or left
  operand), offset or range bounds (start before end regardless of their
  values), value or right operand, then memory ordering.
- **K2.** `query std` reports the source spelling, type arguments, parameter
  order and modes, result, trap conditions, allocation contract, authority,
  constant eligibility and trusted-only requirement of each applicable row for
  the pinned toolchain (D16).
- **K3.** A name with an explicit type argument accepts only the domain listed
  in its row, and all remaining type variables must be determined by the
  ordinary argument and result context without implicit conversion (T2, T4).
- **K4.** All scalar and memory operations below evaluate their value operands
  once in written order, except for the delayed worker arguments of
  `thread::spawn` (I1, H1–H2).

## Scalar conversions and arithmetic

| Name | Parameters and type constraints | Result | Trap | Cost | Const | Privilege | Contract |
|---|---|---|---|---|---|---|---|
| `convert<J>` | `x: I`, range of `I` contained in range of `J` | `J` | — | free | yes | — | T5 |
| `checked_int<J>` | `x: I` | `Option<J>` | — | free | yes | — | T6 |
| `low_bits<J>` | `x: I`, width of `I` greater than width of `J` | `J` | — | free | yes | — | T6 |
| `to_float<F>` | `x: I` or `x` of either float type | `F` | — | free | yes | — | T3, T7 |
| `trunc_int<J>` | `x: F` | `Option<J>` | — | free | yes | — | T7 |
| `checked_enum<T>` | `x: I`, `T` a T21 enum with unsigned representation | `Option<T>` | — | free | yes | — | T21, K5 |
| `wrapping_add`, `wrapping_sub`, `wrapping_mul` | `lhs: I, rhs: I` | `I` | — | free | yes | — | E17 |
| `saturating_add`, `saturating_sub`, `saturating_mul` | `lhs: I, rhs: I` | `I` | — | free | yes | — | E17 |
| `checked_add`, `checked_sub`, `checked_mul` | `lhs: I, rhs: I` | `Option<I>` | — | free | yes | — | E17 |
| `wrapping_neg`, `saturating_neg` | `x: Z` | `Z` | — | free | yes | — | E17 |
| `checked_neg` | `x: Z` | `Option<Z>` | — | free | yes | — | E17 |
| `checked_div`, `checked_rem` | `lhs: I, rhs: I` | `Option<I>` | — | free | yes | — | E18–E19 |
| `rotate_left`, `rotate_right` | `x: I, count: usize` | `I` | — | free | yes | — | E22 |
| `swap_bytes` | `x: I` | `I` | — | free | yes | — | E22 |
| `count_ones`, `leading_zeros`, `trailing_zeros` | `x: I` | `usize` | — | free | yes | — | E22 |

- **K5.** `checked_enum<T>(x)` returns `Some` of the variant whose discriminant
  equals the mathematical value of `x` and `None` otherwise, without truncating
  `x` before comparison.

## Sequences, ownership, layout and checks

- **B2.** `len(x)` returns a `usize`: the element count of an array, a slice or
  a view of them, and the byte count of `Text`, `Buffer` and their views.

| Name | Parameters and type constraints | Result | Trap | Cost | Const | Privilege | Contract |
|---|---|---|---|---|---|---|---|
| `len` | `s: read S` for a B2 sequence or view | `usize` | — | free | array | — | B2, T35 |
| `checked_slice` | `s: read S, start: usize, end: usize` for a B7 source | `Option<View<R> from s>` | — | free | no | — | B7, K6 |
| `validate_utf8` | `src: read Bytes` | `Option<View<Text> from src>` | — | free | no | — | T8, T14, K7 |
| `equal_elements` | `a: read Slice<T>, b: read Slice<T>` for an E25/E26 equality type `T` | `bool` | — | free | no | — | E26–E28, K8 |
| `equal_text` | `a: read Text, b: read Text` | `bool` | — | free | no | — | T8, E26, K8 |
| `fill` | `dst: write Slice<T>, value: T` for an O1 implicitly copying element | `()` | — | free | no | — | O15 example, K9 |
| `copy` | `x: read T` for an O2 duplicable type | `T` | — | free | no | — | O2–O3 |
| `drop` | `x: T` subject to F2 and H22 | `()` | — | proof (cleanup) | no | — | F2, H22 |
| `assert` | `condition: bool` | `()` | `assert_failed` if false | proof (trap reporting) | no | — | E10–E11 |
| `assert_eq` | `a: read T, b: read T` for an E25/E26 equality type | `()` | `assert_failed` if unequal | proof (trap reporting) | no | — | X6 |
| `unreachable` | none | `never` | `unreachable_executed` | proof (trap reporting) | no | — | E10–E11 |
| `sizeof`, `alignof` | type operand `T`, sized | `usize` | — | free | yes | — | T17 |
| `offsetof` | sized struct type `T`, accessible direct field name | `usize` | — | free | yes | — | T17 |
| `load_le<W>`, `load_be<W>` | `src: read Bytes, at: usize` | `Result<W, BoundsError>` | — | free | no | — | E29, B11 |
| `store_le<W>`, `store_be<W>` | `dst: write Bytes, at: usize, value: W` | `Result<(), BoundsError>` | — | free | no | — | E29, B11 |
| `alloc_bytes` | `allocator: read Allocator, length: usize, fill: u8` | `Result<Buffer, AllocError>` | — | alloc | no | Allocator | O27–O29, G19 |
| `copy_bytes` | `allocator: read Allocator, src: read Bytes` | `Result<Buffer, AllocError>` | — | alloc | no | Allocator | O30, K10 |

- **K6.** `R` is `Slice<T>` for an array or slice of `T` (`Bytes` for `u8`) and
  `Text` for text, with a view input using its underlying sequence type and
  storage origin (B7, O16–O17).
- **K7.** `validate_utf8` returns `Some` of the original bytes viewed as `Text`
  exactly for a valid UTF-8 sequence, the empty sequence included, and returns
  `None` otherwise.
- **K8.** `equal_elements` returns `false` for unequal lengths and otherwise
  compares corresponding elements with `==` in ascending order until the first
  mismatch, returning `true` when none differs; `b.bytes` gives the elements of
  a buffer, `a[..]` those of an array and O17 those of a view; `equal_text`
  compares UTF-8 bytes without normalization.
- **K9.** `fill` assigns the supplied value to every element of its exclusively
  borrowed destination in index order and performs no writes for length zero.
- **K10.** `alloc_bytes` with zero length and `copy_bytes` with empty source
  return an empty owned buffer without an allocation request, while a failed
  positive-size request returns `Err(AllocError::Unavailable)` and leaves the
  source of `copy_bytes` unchanged.
- **K11.** `move(place)` is ownership syntax subject to O4–O6, whereas
  `copy(x)` and `drop(x)` are inferred intrinsic calls using O8–O10, with
  `drop(move(x))` consuming a named owner and preserving F2’s handling and join
  obligations.
- **K12.** `sizeof(T)`, `alignof(T)` and `offsetof(T, field)` consume type or
  field syntax in parentheses and evaluate no expression operand.

## Trusted memory

| Name | Parameters and type constraints | Result | Trap | Cost | Const | Privilege | Contract |
|---|---|---|---|---|---|---|---|
| `raw_read_bytes` | `p: RawPtr<u8>, n: usize` | `View<Bytes>` with A29 origin | — | free | no | trusted | B9, A29 |
| `raw_data` | `v: View<S>` | `RawPtr<E>` | — | free | no | trusted | B9, A30, K13 |
| `raw_store` | `p: RawPtr<T>, x: T` for an A19 ABI integer, float, data pointer or C callback pointer `T` | `()` | — | free | no | trusted | B9, A28, K14 |

- **K13.** `raw_data` returns the start pointer at the view's offset with `E`
  the array or slice element type or `u8` for text or buffer bytes, subject to
  A30 and the B9 empty case.
- **K14.** `raw_store` infers `T` from the destination pointee, requires
  exactly that type for the value, and writes its target ABI representation
  once with the valid aligned exclusive access of B9, including when `T` is
  itself `RawPtr<u8>`.
- **K15.** A null `p` with zero `n` gives the B9 empty view without pointer
  arithmetic, and violating a raw operation's specified precondition is I10
  undefined execution and is never classified as an E9 language trap.

## Atomics and scoped control forms

| Name | Parameters and type constraints | Result | Trap | Cost | Const | Privilege | Contract |
|---|---|---|---|---|---|---|---|
| `atomic_u32` | `initial: u32` | `AtomicU32` | — | free | no | — | H14 |
| `atomic_load` | `cell: read AtomicU32, order: AtomicOrdering` | `u32` | — | free | no | — | H14–H16 |
| `atomic_store` | `cell: read AtomicU32, value: u32, order: AtomicOrdering` | `()` | — | free | no | — | H14–H16 |
| `atomic_fetch_add` | `cell: read AtomicU32, value: u32, order: AtomicOrdering` | `u32` | — | free | no | — | H14–H16 |
| `split_write` (statement) | `s: write Slice<T>, at: usize` | two `write Slice<T>` loans in the success block | — | free | no | — | O15, S35 |
| `thread::spawn` (statement) | `grant: read Threads`, named worker and its unevaluated call arguments | success binds scoped handle for worker result `T`; failure binds `ThreadError` | — | alloc | no | Threads | H1–H6, S35 |
| `thread::join` | one scoped handle for result `T`, transferred as `move(task)` | `T` with worker’s declared origin and obligations | — | proof (adapter and cleanup) | no | — | H3–H5, H9–H10, H18 |

- **K16.** Each atomic ordering argument evaluates under I19 to
  `AtomicOrdering::Relaxed`, `AtomicOrdering::Acquire` or
  `AtomicOrdering::SeqCst` for load, `AtomicOrdering::Relaxed`,
  `AtomicOrdering::Release` or `AtomicOrdering::SeqCst` for store, and any
  `AtomicOrdering` variant for fetch-add.
- **K17.** An atomic store and fetch-add require a shared borrow of the cell,
  update only its atomic value under H16 and expose no writable alias to its
  representation.
- **K18.** `split_write` and `thread::spawn` accept only the complete
  statements of S35, bind their success and failure names according to S35 and
  produce no first-class result value.
- **K19.** `thread::join` uses the handle introduced by that spawn and neither
  needs a second `Threads` grant nor releases the worker's loans before H9–H10
  allow it.

## Built-in types and authority

| Type | Declared shape or construction |
|---|---|
| `bool`, `char`, `()`, `never`, T1 integers, `f32`, `f64` | T1–T8 and T24 |
| `[T; N]`, `Slice<T>`, `Bytes`, `Text`, `View<S>` | T8–T14, B1–B2; `Bytes` names `Slice<u8>` |
| `Option<T>`, `Result<T,E>` | `None` / `Some(T)` and `Ok(T)` / `Err(E)` (T22) |
| `BoundsError` | Fieldless enum with `BoundsError::InsufficientRange` (B11) |
| `AllocError` | Fieldless enum with the single variant `AllocError::Unavailable` for failed storage acquisition |
| `ThreadError` | Fieldless enum with the single variant `ThreadError::Unavailable` for failed H1 reservation |
| `AtomicOrdering` | Fieldless enum with `Relaxed`, `Acquire`, `Release`, `AcqRel` and `SeqCst` |
| `AtomicU32` | Opaque shareable cell with `atomic_u32` constructor; H14 excludes duplication |
| `Buffer` | Opaque, fixed-length, uniquely owned bytes with `.bytes` place; O18, O27–O31 |
| `RawPtr<T>` | Nullable data pointer under A16, distinct from both T25 function values and A23 C callback function pointers |
| `target::Os`, `target::Arch`, `target::Abi` | Fieldless enums with respectively `Macos/Linux/Windows`, `Aarch64/X86_64` and `Darwin/Gnu/Msvc`; G27 fixes their values for every G1 target |
| A27 capability types | Distinct opaque host-issued types with exactly the names in the next table |
| Scoped worker handle | Bound by H1, with no source type constructor or public fields; H3–H4 restrict disposal and transfer |

| Required authority kind | Public operation with a v0 signature in this version |
|---|---|
| `Allocator` | `alloc_bytes`, `copy_bytes` |
| `Threads` | `thread::spawn` |
| `Stdin`, `Stdout`, `Stderr` | None |
| `FilesRead`, `FilesWrite`, `Network` | None |
| `Clock`, `Random`, `Args`, `EnvRead` | None |

- **K20.** A typed grant remains legal in an A27 entry signature even if it has
  no public operation in this table, and supplying or borrowing it alone
  records potential authority rather than an observed OS call (A5).
- **K21.** A tool claiming a supported standard OS operation must provide its
  callable signature through `query std` (B5), independently of whether an
  internal G15 adapter exists.

## Attribute signatures

| Source form | Permitted attachment | Arguments and checks |
|---|---|---|
| `@noalloc` | Function definition, including an export; function type immediately before `fn` | None; C1–C9 |
| `@test` | Module-level function definition or module import | No arguments; X1, X26, A9/A27 |
| `@test(trap = kind)` | Module-level test function definition | One B10 trap identifier; X7 requires kind, source and termination evidence |
| `@export("symbol")` | Function definition | One nonempty NUL-free text literal naming the external symbol; A18–A24 |
| `@repr(C)` | Struct declaration | Contextual `C`, with target-compatible fields per T16 |
| `@repr(U)` | Fieldless enum declaration | One unsigned T1 integer type, including `usize`; explicit unique representable discriminants (T21) |
| `@trusted("obligation")` | Function definition | One nonempty text literal; A11 |
| `@unsafe_call("precondition")` | Function definition or `extern(C, ...) fn` declaration | One nonempty text literal; required on `extern` (A12–A13) |
| `@assume_noalloc("basis")` | `extern(C, ...) fn` declaration | One nonempty text literal; explicitly trusted summary (A15, C8) |
| `@assume_abi("basis")` | `extern(C, ...) fn` declaration of a project-defined C symbol | One nonempty text literal giving the basis for relying on the declared ABI when no binding supplies the target signature (A15, G11) |
| `@authority(K, ...)` or `@authority(none)` | `extern(C, ...) fn` declaration | Required exactly once, with distinct A1 kinds or the single contextual word `none` (A14) |
| `@bench` | Module-level function definition | No arguments; one `read Bytes` parameter and `u64` result (C18) |

- **K22.** An unknown or duplicated attribute, an attachment outside its table
  row, a missing or surplus argument, or an argument outside its row's domain
  is a source error (S31).
- **K23.** In `@test(trap = kind)`, `kind` is one of `integer_overflow`,
  `zero_divisor`, `invalid_shift_count`, `index_out_of_bounds`, `assert_failed`
  and `unreachable_executed`, written without quotes.
- **K24.** Attribute arguments have exactly the syntactic category in the
  table, so a named constant cannot substitute for a required text literal, and
  an empty argument list cannot substitute for a bare attribute.
- **K25.** Multiple distinct applicable attributes on one declaration impose
  all their checks, including the independent `@trusted` and `@unsafe_call`
  obligations on the milestone export.

- **K26.** The published built-in names in this table use B3 prelude lookup,
  and their enum variants are qualified under S16 except for the four T22
  constructor names.
