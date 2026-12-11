# 04. Ownership, loans, views and cleanup

This chapter specifies how values are owned, moved, lent and cleaned up.

## Values and moves

- **O1.** `bool`, numeric scalars, `char`, unit, fieldless enums, function
  values, views, `RawPtr` values and C callback pointers copy implicitly; every
  other aggregate and `Buffer` moves.
- **O34.** For O7 and O22 to O26 a type has cleanup when it is `Buffer`, a join
  handle or a native handle with an intrinsic release, or a struct, an array of
  positive length or an enum that contains such a type in a field, an element
  or a possible payload, recursively; an owner is an initialized value of a
  type with cleanup; a value of any other type has no implicit release site and
  no restriction under O7.
- **O2.** `copy(x)` duplicates a value recursively and is defined only when
  every component of every variant of its type is duplicable: it preserves view
  origins and excludes owners, exclusive loans, capabilities and pending
  `Result` obligations; padding has no observable value; a type that owns
  storage is duplicated only by a named function that takes the allocator.
- **O3.** Copying a view keeps its origin and extends the loan on the source
  through the last use of every copy.
- **O4.** Passing or assigning a named non-copy value by value is written
  `move(place)`; a fresh temporary transfers directly; reading a moved place is
  an error until it is wholly reinitialized.
- **O38.** A resolved `move` operand must designate a stored value rooted
  in a local or parameter binding, with a whole-array borrow of the form
  `a[..]` (O18) an inadmissible operand, with `SYN.0009` for a violation
  of this requirement in checking, and with O5 governing moves out of
  fields and indexed elements (O4, K11).
- **O36.** After stripping grouping parentheses and classifying each
  value-producing arm of `if` or `match` by the same rule, a reference to a
  named value or a projection of storage retains its place or borrowing
  restrictions, `move(place)` yields an explicit transfer, and every other
  expression producing an owned value yields a fresh temporary directly
  transferable under O4 and F1, including a construction, a call returning by
  value and the `Ok` payload yielded by `?` on an owned `Result`.
- **O5.** Moving a field or an indexed element out of its owner is an error;
  matching a whole moved enum transfers its payload exactly once.
- **O6.** A read requires initialization on every incoming path, loop
  back-edges included; assigning a new value to a moved `var` restores it.
- **O41.** For O6 and T30, selecting a field or element for an
  assignment reads its containing place for definite initialization,
  including for a simple assignment that does not read the selected
  value (O4, O35, I3, I4).
- **O7.** At a control-flow join, a value with cleanup is initialized on every
  incoming edge that can reach the join or on none; a mixed join is an error
  whose diagnostic identifies both incoming states. (This keeps hidden runtime
  drop flags out of the language.)

## Loans

- **O8.** A plain parameter receives a value, `read` borrows shared access and
  `write` borrows exclusive access; `write` requires mutable storage.
- **O39.** The type of a `write` parameter in a Pert source function
  declaration or function type cannot be a `View` or contain one
  recursively through an array or slice element type, a struct
  field type or a possible variant payload type including those of
  `Option` and `Result`, with `TYPE.0029` at the parameter type
  for a violation (O8, O19, O20, O31, T25, Y10).
- **O9.** A call site does not mark a `read` argument; the callee's signature
  and the borrow diagnostic show the shared loan, and a query exposes a loan
  that a returned view extends.
- **O37.** A `read` parameter may borrow a fresh temporary argument (O36),
  and that loan ends at the end of the call.
- **O10.** A call site writes `write place` for an exclusive loan and
  `move(place)` for a transfer.
- **O11.** A loan cannot be bound to a local name, with exactly three
  exceptions: the two names bound by `split_write` (O15); the loop variable of
  a `for` over elements that do not copy implicitly (S14); a payload binding
  that does not copy implicitly in a `match` on a named place without `move`
  (F1).
- **O12.** A loan cannot be returned, stored in an aggregate or captured; its
  lifetime ends after its last reachable use, derived loans included.
- **F1.** Matching a named place without `move` reads it once to select the
  arm; a payload whose type copies implicitly (O1) is bound by copy, and every
  other payload by a shared loan scoped to its arm and ended by its last use
  (O12), a further exception to O11; matching `move(e)` or a fresh temporary
  owns the scrutinee and transfers the bound payloads (O5); inspecting a
  borrowed payload never discharges a nested `Result` obligation; an exclusive
  payload binding is an error in v0.
- **O13.** Overlapping live loans coexist only when all are shared; a parent
  exclusive loan cannot touch a part while that part is reborrowed.
- **O14.** Distinct struct fields are independent places; independently
  computed slice indices are assumed to overlap.
- **O15.** `split_write(write s, at)` evaluates its operands once and lends
  `[0, at)` and `[at, len)` exclusively inside its success block; when `at >
  len` it runs its failure block and grants no loan; the ordinary loan checks
  apply to both names.

Example (informative):

```
split_write(write s, at) as left, right {
    fill(write left, 0);
    fill(write right, 1);
} else {
    return Err(Error::Range);
}
```
- **O35.** Mutable storage is a `var` local, the storage lent through a `write`
  parameter or through a name bound by `split_write` (O15), and any field,
  element or buffer-byte place inside one of them; a by-value parameter, a
  `let` local, a loop variable and a pattern binding are immutable; `write`
  lends mutable storage only (O8), and a shared loan or a view never makes its
  referent writable.

## Views

- **O16.** Checked slicing builds an immutable view from a live source; slicing
  a view inherits the original storage origin.
- **O17.** A view lends its sequence: `v` of type `View<S>` satisfies a `read
  S` parameter.
- **O18.** A whole array is borrowed as a slice with the place form `a[..]`,
  and a `Buffer` exposes its storage as the place `b.bytes` of type `Bytes`;
  `write b.bytes` requires an exclusive, mutable `Buffer`.
- **O40.** The explicit whole-array borrow `a[..]`, with
  `a` an array place of element type `T`, supplies a
  `View<Slice<T>>` with the origin of `a` when used to
  supply a value, and the buffer projection `b.bytes`
  supplies a `Bytes` place for borrowing or further
  projection, with `TYPE.0001` at `b.bytes` when a value
  is required (T10, T11, T12, O16, O17, Y23, Q3).
- **O19.** A returned view, or a returned aggregate that contains views, names
  exactly one origin with `from`, a parameter or `static` (B1); every view in
  it on every returning path derives from that origin or, under a parameter
  origin, has static origin.
- **O20.** Local structs, enums (`Option` and `Result` included) and arrays may
  hold views while all backing storage outlives every use; an aggregate with
  views from several origins cannot escape through one claimed origin.
- **O21.** Destroying, moving, replacing or reallocating an origin, and writing
  to storage that a live view covers, are errors until the last dependent use;
  foreign code that invalidates such storage violates the caller's trusted
  obligation.

## Cleanup and allocation

- **O22.** Every normal scope exit — fall-through, `return`, propagation,
  `break`, `continue` — releases initialized owners in reverse declaration
  order, skipping moved values, after any outgoing value is transferred.
- **O23.** Aggregate cleanup destroys initialized struct fields in reverse
  declaration order, array elements in reverse index order, and only the active
  enum payload.
- **O24.** Replacement evaluates the new value first, releases the old one if
  initialized, then installs the new one; a trap runs no cleanup.
- **O25.** v0 has intrinsic, infallible cleanup only; there is no user-defined
  destructor; an operation that can fail on release returns a `Result` that is
  handled explicitly.
- **O26.** A query lists every possible implicit release site by source origin,
  and the static report counts those sites separately from measured executions.
- **F2.** `drop(move(x))` consumes `x`, performs the cleanup of O22 to O26
  immediately and is listed by the `releases` query; dropping the value leaves
  a pending `Result` (E5) or an unjoined non-unit handle (H4) inside it an
  error, and dropping the unjoined handle of a unit worker performs the
  implicit join of H22.
- **O27.** `alloc_bytes(allocator, length, fill)` returns a fixed-length,
  uniquely owned `Buffer` filled with `fill`, or a typed allocation error; a
  zero-length request succeeds without allocating.
- **O28.** A non-empty `Buffer` carries its allocator identity and allocation
  metadata across moves, and its destruction releases the allocation exactly
  once through that allocator.
- **O29.** An allocator accepted for an escaping `Buffer` refers to
  process-lifetime allocator state, so a `Buffer` never holds a dangling
  allocator.
- **O30.** `copy_bytes(allocator, src)` takes `allocator: read Allocator` and
  `src: read Bytes` and returns `Result<Buffer, AllocError>` with independent
  storage.
- **O31.** An owned `Buffer` returns by move; filling caller storage takes a
  `write` parameter, and returning a view into caller storage names it as the
  origin.
- **O32.** Static data is limited to immutable, constant-initializable values
  with no dynamic initialization, allocation, authority or cleanup, plus
  compiler-provided literal storage.
- **O33.** A borrow diagnostic names the origin, the conflicting access or
  invalidation, and the surviving use or incoming edge that prevents
  acceptance.

## Examples (informative)

```
fn take(b: Buffer) -> Buffer {
    return move(b);
}

fn first_four(src: read Bytes) -> Option<View<Bytes> from src> {
    return checked_slice(src, 0, 4);
}
```
