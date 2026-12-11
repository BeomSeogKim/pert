# 03. Types and layout

This chapter specifies the types of the language, their conversions and their
layout.

## Scalars and conversions

- **T1.** The integer types are `i8`, `i16`, `i32`, `i64`, `u8`, `u16`, `u32`,
  `u64` and the pointer-width `isize` and `usize`; lengths and indices have
  type `usize`.
- **T2.** An unsuffixed numeric literal takes the unique type its context
  expects, and is an error when the context does not determine one; a suffix
  fixes the type; a literal out of range for its type is an error, judged after
  applying an immediately preceding minus.
- **T3.** `f32` and `f64` are IEEE binary32 and binary64 with round to nearest
  even; ordinary operations are never contracted or reassociated in a way that
  changes a result.
- **T4.** Both operands of a numeric operator have the same type; there is no
  implicit conversion.
- **T5.** `convert<T>(x)` is defined only between integer types; on each
  declared target where the expression is checked (G9) it is accepted exactly
  when every value of the source type is a value of the destination type under
  that target's widths, and the diagnostic names the target.
- **T6.** `checked_int<T>(x)` returns `Option<T>` according to
  representability; `low_bits<T>(x)` keeps the low bits of a wider integer and
  reads them with the destination's signedness.
- **T7.** `to_float<T>(x)` rounds an integer or float to float type `T`;
  `trunc_int<T>(x)` returns `None` for a non-finite input or an out-of-range
  truncated result, and `Some` otherwise.
- **T8.** `bool` has exactly `true` and `false` and no numeric conversion;
  `char` holds one Unicode scalar value; `Text` is valid UTF-8 with no implicit
  normalization.
- **T33.** For O1, H8, T29 and I22 a scalar is a T1 integer, `f32`, `f64`,
  `bool`, `char` or unit, with only the integers and floats being numeric
  scalars, while the C identity leaf and each intrinsic accept exactly the
  types specified by A31 and the relevant signature row.

## Sequences and views

- **T9.** `[T; N]` is an owned array whose length `N` is a constant `usize`; an
  array literal `[a, b, c]` lists its elements in evaluation order; `[value;
  N]` evaluates `value` once and requires an implicitly copyable element, also
  when `N` is zero.
- **T37.** The checker reports `TYPE.0001` at an array length
  whose established type is not `usize` and omits evaluation
  of that length as a required constant, with independent
  errors retained under D6 (T9, T34, Q3).
- **T10.** `Slice<T>` is a dynamically sized contiguous sequence; `Bytes` is
  the built-in name for `Slice<u8>`.
- **T11.** A slice or `Text` is reached through a scoped borrow or a checked
  view; borrowing an array as a slice is explicit and does not allocate.
- **T12.** `View<S>` is an immutable validated borrow of a sequence; returning
  one requires a single declared origin, a parameter or `static`, also when it
  is nested in `Option` or `Result`.
- **B1.** A view of immutable storage with program lifetime — literal or
  constant storage — has the origin `static`; `View<S> from static` is a legal
  return type; a static view may be returned where a parameter origin is
  declared, never the converse; the type of a text literal is `View<Text>` with
  static origin; local constant evaluation alone never establishes a static
  address.
- **T13.** Indexing an array or slice traps with `index_out_of_bounds` (B10)
  unless `index < length`; `checked_slice(s, start, end)` (B7) never traps and
  returns `Some` of a view with the origin of `s` exactly when `start <= end <=
  len(s)` and, for `Text`, both offsets are UTF-8 boundaries (T14), otherwise
  `None`; the view is not validated again when it is returned.
- **T14.** A text literal is immutable static UTF-8; validating bytes as text,
  with `validate_utf8` (K7), returns a fallible borrowed text view; slicing
  text by byte offset checks both UTF-8 boundaries, an offset being a UTF-8
  boundary exactly when it is zero, the byte length of the text, or the offset
  of the first byte of an encoded Unicode scalar value; integer indexing of
  `Text` is ill-typed.
- **B7.** For `s` an array `[T; N]`, a `Slice<T>`, a `Text` or a view of one of
  them, `checked_slice(s, start, end)` takes two `usize` bounds and returns
  `Option<View<R> from s>`, where `R` is `Slice<T>` for an array or a slice
  (`Bytes` when `T` is `u8`) and `Text` for `Text`; it yields `Some`, keeping
  the origin of the source storage, exactly when `start <= end <= len(s)` and,
  for `Text`, both offsets are UTF-8 boundaries (T14), and `None` otherwise.

## Structs and enums

- **T15.** A struct places its fields in declaration order, each at the next
  offset that satisfies its alignment, and rounds its size up to its largest
  field alignment; an empty struct has size zero and alignment one.
- **T16.** A `@repr(C)` struct matches the declared target's C ABI including
  padding, and, subject to the ordinary source restrictions on each type, a
  field may be an A19 integer, float, data pointer or C callback pointer, a
  nested `@repr(C)` struct supported by that ABI, or a positive-length fixed
  array of permitted field types, recursively through finite by-value layouts.
- **T17.** `sizeof(T)` and `alignof(T)` require a sized type and `offsetof(T,
  field)` an accessible field of a sized struct; all three are target-specific
  `usize` constants.
- **T32.** For layout queries, bare `Slice<T>` (including `Bytes`), `Text`
  and the opaque capability types of A27 are unsized, `never` has size zero
  and alignment one, an array even of length zero, struct or enum including
  `Option` and `Result` is sized exactly when its by-value component types
  have sized layouts without a by-value recursion cycle and its size and
  alignment fit the target's `usize`, and every other well-formed v0 type is
  sized independently of storage reached only through a view or pointer.
- **T18.** A struct is constructed by name with every field given exactly once
  by name, written `Name(field: value, ...)` and `Name()` for a struct without
  fields (Y21, Y22); initializers are evaluated in written order; there are no
  default field values.
- **T19.** Padding per struct is a cost report, per target.
- **T20.** An enum is nominal; a value holds one declared variant and its
  payload; its native encoding may use niches and carries no C or wire-format
  guarantee.
- **T21.** A fieldless enum may declare an unsigned integer representation with
  `@repr`; it then requires explicit, unique, representable discriminants, has
  the size and alignment of its backing type, and a checked conversion from an
  integer, `checked_enum<T>` (K5), yields `None` for an unassigned value.
- **T36.** The backing type is the expected type of an explicit
  discriminant under T21, and a well-typed discriminant expression
  of a different type is diagnosed as `TYPE.0001` at that
  expression, including when a literal's suffix fixes the
  different type inside grouping parentheses (T2, T4, I19, Q3).
- **T22.** `Option<T>` has `None` and `Some(T)`; `Result<T, E>` has `Ok(T)` and
  `Err(E)`; there is no null; raw nullable pointers exist only inside a
  declared trusted boundary.
- **T23.** A reference is not a first-class type: borrows appear as parameter
  modes, and a stored or escaping borrow uses the view rules.
- **T24.** Unit `()` has one value and size zero; `never` has no values and can
  end any expression path; there are no tuples.
- **T31.** Every struct and enum declaration introduces a distinct nominal
  type, and the operators of E25 to E27 require operands of the identical type,
  array length and type arguments included.

## Functions, names and construction

- **T25.** A named free function is a value of a matching function type, which
  includes parameter modes, return origin and required contracts; there are no
  capturing closures.
- **T26.** There are no user-declared type aliases; `Bytes` is the one built-in
  name, and diagnostics and queries print it.
- **T27.** A distinct type is a single-field struct with explicit construction
  and field access.
- **T28.** The generic type constructors are arrays, `Slice`, `View`, `Option`,
  `Result` and `RawPtr`, the last restricted as in A16; the only owned heap
  type is `Buffer`, one fixed-length owned byte buffer created through an
  explicit allocator with a typed failure ([chapter 04](04-ownership.md)).
- **T29.** A constant expression may use literals, other constants without
  cycles, named aggregate constructors, fieldless variant values, payload
  variant constructors with constant payload operands (T20, T22), equality and
  inequality on constant operands under E25–E28, built-in scalar operations,
  layout queries, and the expression forms of `if` and exhaustive `match` over
  these; evaluation is per target and follows I2, so an arm that is not
  selected is not evaluated; an invalid evaluation or overflow is diagnosed at
  the defining expression that was evaluated.
- **T34.** The checker verifies that an expression required to be
  constant uses only the forms permitted by T29 and I19, recursively
  in every operand and arm, including parts that I2 skips, with
  `CONST.0002` at a disallowed form and with evaluation cycles and
  invalid evaluation diagnosed only for dependencies and operations
  actually reached by constant evaluation (T29, I19, Q5).
- **T35.** A constant expression may use listed or repeated array
  literals under T9, field selections of constant struct values
  under S22, array element selections of constant arrays with
  constant `usize` indices under T13, and B2 `len` on constant array
  operands evaluated under I1, all under ordinary typing and
  ownership rules, while the forms permitted by T29 exclude O18
  whole-array borrows, O2 `copy` and obtaining a function value
  from a free function name under T25 (T34, I19).
- **T30.** Safe code reads a local only after it is definitely initialized on
  every reaching path; no declaration implicitly zero-initializes storage.

## Examples (informative)

```
const header: usize = 4;

struct RecordId {
    value: u32
}

@repr(u8)
enum Tag {
    Data = 1,
    End = 2
}
```
