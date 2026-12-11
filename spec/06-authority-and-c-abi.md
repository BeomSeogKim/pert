# 06. Authority, entry points, trusted operations and the C ABI

This chapter specifies authority and its capabilities, entry points, trusted
operations and the boundary with C.

## Authority

- **A1.** The authority kinds are `Allocator`, `Stdin`, `Stdout`, `Stderr`,
  `FilesRead`, `FilesWrite`, `Network`, `Clock`, `Random`, `Args`, `EnvRead`
  and `Threads`; every privileged standard operation names the kind it requires
  in its signature.
- **A2.** Returning a `u8` from `main` is the only safe way to end the process;
  the abort of a trap is intrinsic.
- **A3.** A capability is an opaque, host-issued value with an immutable grant;
  safe code may borrow, move or store it under the ordinary ownership rules,
  and cannot construct it from bytes, duplicate it with `copy`, or widen its
  grant.
- **A4.** A standard projection or narrowing operation delegates only a subset
  of its input grant, and every resource handle it creates keeps its permitted
  operations and scope.
- **A5.** The authority reachable through a parameter includes its fields,
  every variant it may hold and the resource handles it contains, also behind a
  private type or a view; diagnostics distinguish potential authority from
  observed use.
- **F6.** The allocator identity a `Buffer` carries for its release is not an
  authority: it permits no allocation and does not appear in `Param.authority`.
- **A6.** Constants, statics and initializers cannot hold, make or fetch
  authority, and a named function value captures none.

## Entry points

- **A7.** `main` lists exactly the grants it needs as typed parameters, each
  kind at most once, and returns `u8`; the launcher supplies the grants by
  type; an `Option` parameter marks a grant as optional.
- **A8.** A non-optional grant of `main` that is missing at launch is a launch
  failure before `main`; an unavailable optional grant is `None`.
- **A9.** A test receives only the runner grants it declares as typed
  parameters; a missing required grant is reported explicitly; a test without
  parameters starts with no OS authority.
- **A27.** Each authority kind `K` of A1 names a distinct built-in opaque
  capability type; a grant parameter of `main` (A7) or of a test (A9) is
  declared `K`, `read K` or `write K`, or `Option<K>` by value for an optional
  grant, each kind at most once; the launcher or runner lends a borrowed grant
  for the whole call and transfers a by-value one, and a missing optional grant
  is `None`.
- **A10.** A C export receives no implicit authority; calling a privileged
  callback or building a grant from host-provided handles requires a trusted
  adapter and a declared host obligation.

## Trusted operations

- **A11.** `@trusted("obligation")` before `fn` confines raw-pointer access and
  unchecked operations to that function's body, which must validate or expose
  every precondition before it offers a safe signature.
- **A12.** `@unsafe_call("precondition")` marks a function whose caller keeps
  an obligation; a call written in the language requires a trusted body and the
  declared precondition; a host call of its `@export` symbol places that
  precondition on the foreign caller; a wrapper that establishes the
  precondition may expose a safe signature.
- **A13.** A foreign function is declared `extern(C, "symbol") fn name(params)
  -> T;` with an explicit signature and an `@unsafe_call` text stating its
  obligations; a foreign call is legal only in a trusted function body, and the
  declared obligations apply at every call.
- **A36.** In Pert source the name of an A13 foreign declaration,
  optionally enclosed in grouping parentheses, denotes that
  declaration when it is the callee of a call and supplies no
  function value or C callback pointer, with `NAME.0001` at the
  name when used as a value (A14, A19, A23, A35, T25, Y11, Y16,
  I17, Q35).
- **A14.** Every foreign declaration states the authority kinds it needs with
  `@authority(Kind, ...)` or asserts `@authority(none)`; each adapter that
  calls it receives grants covering the operation and its resource scope, or is
  a host-only entry with an explicit host-supplied grant obligation that safe
  language callers cannot bypass.
- **A15.** On a foreign declaration `@assume_noalloc("basis")` gives a
  transitively visible allocation assumption whose absence leaves the callee's
  allocation unknown, and on a project-defined foreign declaration
  `@assume_abi("basis")` independently supplies the basis for relying on the
  declared ABI under G11.
- **A16.** `RawPtr<T>` is nullable and confined to the signatures and bodies of
  `@trusted`, `@unsafe_call` and `extern` declarations; inside a trusted body
  the raw-memory primitives are the three operations of B9; receiving, copying,
  passing and returning a pointer are legal under A19 and O1; general
  dereference, pointer arithmetic, construction from an integer and a null test
  have no source form in v0.
- **A28.** A data pointer received from foreign code designates the host
  allocation it was supplied with under the declared obligation; a copy or an
  offset of a pointer keeps that allocation; a pointer constructed from an
  integer designates no allocation, also at an equal address; an access
  requires that the designated allocation is still live and that the accessed
  range satisfies I10.
- **B9.** Inside a trusted body: `raw_read_bytes(p, n)` creates a shared byte
  view and requires one live, initialized, readable region with no conflicting
  mutation for the whole use of the view and of every view derived from it, a
  null pointer with length zero giving an empty view without pointer
  arithmetic; `raw_data(v)` yields the start pointer of a view, keeps its
  origin and may be null for that empty case; `raw_store(p, x)` writes one ABI
  scalar or pointer and requires valid, aligned, exclusive access to its
  destination for the store, without reading the previous contents; all three
  are allocation-free.
- **A29.** A view made by `raw_read_bytes(p, n)` inherits the storage origin
  that `p` carries; when `p` has no origin established in the language, the
  view and every view derived from it are confined to the invocation of the
  trusted function; B9's validity holds through every use.
- **A30.** A pointer made by `raw_data(v)` keeps the region and offset of the
  view, carries no loan and may outlive the view's binding; a later access
  through it is valid only inside that region while the backing storage and the
  documented access rights hold, also after it crosses the C ABI (A21).
- **A17.** A query lists every trusted declaration, primitive unchecked
  operation and foreign call site with its kind, stable source identity,
  obligations and assumed contracts, and counts unique sites and unknown
  foreign bodies separately.
- **A32.** The site ID is `OWNER trusted_fn` for a trusted declaration
  with declaration ID `OWNER` and `OWNER KIND #INDEX` for a primitive
  unchecked operation or foreign call site whose enclosing function has
  declaration ID `OWNER`, where declaration IDs follow D23, `KIND` is
  the P11 trust kind, and `INDEX` is the zero-based decimal index without
  leading zeroes in the source order of the distinct sites of that owner
  and kind classified by checking at least one declared target of the
  resolved plan in the query configuration (D18, G9, G10, P11), counting
  each J33 site span once within that owner and kind and ordering by
  increasing start offset and then decreasing end offset (D3).
- **A33.** For each reported trusted site the trusted-sites query gives
  its ID when the checking evidence establishes its unique owning
  declaration and kind and fixes any required index under A32 over
  the declared targets, otherwise gives an unavailable ID and marks
  the collection incomplete, and applies the collection completeness
  requirements of P24 and V24 independently of the availability of an
  individual ID (D20, D21, D23).
- **A34.** For a reported trusted declaration the trusted-sites query gives
  the decoded `@trusted` obligation and any decoded `@unsafe_call`
  precondition as separate obligations attributed to their respective
  attributes, including the precondition on a foreign caller of an
  `@export` entry under A12, and for a reported primitive unchecked
  operation the query names the primitive and gives its applicable
  preconditions and conditional access obligations with their governing
  provisions (A11, A12, A28–A30, B9, K13–K15, K25).

## C ABI and products

- **A18.** `@export("symbol")` exports exactly that unmangled C name; two
  external definitions of one name in a link are an error; every other symbol
  is internal or hidden by default.
- **A19.** A C signature admits fixed-width integers, pointer-width integers
  matched to the ABI, `f32`, `f64`, `RawPtr<T>`, supported `@repr(C)` structs
  by value, explicitly declared C callback function pointers (A23), written
  `extern(C) fn(...)` (Y11), which are distinct from data pointers and from
  language function values, and unit only as a `void` return.
- **A20.** `bool`, `char`, native enums, `Buffer`, `Result` and views have no
  implicit C mapping; an adapter uses documented integer flags and tags, status
  codes and output parameters.
- **A21.** A byte range crosses as a pointer plus a `usize` length; length zero
  permits null; a positive length requires valid accessible storage; a borrowed
  output documents its origin, invalidation and permitted aliasing.
- **A22.** A C string is an explicitly bounded foreign byte sequence that
  requires termination, and is validated as UTF-8 separately before it becomes
  `Text`.
- **A23.** A callback is an explicit C function-pointer signature plus a
  context pointer with documented lifetime, threading and authority; no
  exception and no non-local jump crosses a language frame.
- **A35.** Foreign code may obtain a pointer to a linked A18 export
  using a C function-pointer type that matches its ABI signature and
  supply that pointer through an A19 boundary subject to A10, A12
  and A23, and naming the export as a value in Pert yields the T25
  function value, whose use as a Y11 callback pointer is an
  `ABI.0002` error (I17).
- **A24.** A trap inside an export terminates the host process under the target
  convention of [chapter 05](05-errors-and-arithmetic.md).
- **A25.** An object or static library records its target ABI, external
  symbols, required native libraries and compiler helpers; `build` places a
  static library at `build/<target>/<config>/lib<name>.a` relative to the
  directory of the root plan, using the target ID, configuration and product
  name, and includes its record in the build result (V31), which does not
  yet record an object; a scalar identity
  leaf links and runs in a C harness with no language startup, scheduler,
  allocator or helper import.
- **A31.** The scalar identity leaf of A25 is an `@export` function with
  exactly one parameter of an A19 integer, float, data-pointer or
  callback-pointer type, passed by value, the identical return type, and a body
  that only returns that parameter.
- **A26.** The project-rule schema exposes, per target: the authority kinds
  reachable through each parameter, trusted sites, declared foreign authority
  and trusted `noalloc` assumptions.

## Example (informative)

The C caller supplies a pointer and a byte count. A zero count returns before
the pointer is used. For a positive count the caller establishes the stated
storage obligation.

```
@trusted("reads the first byte only for a positive count")
@unsafe_call("if count > 0, src designates count live initialized readable bytes with no writers")
@export("first_byte_or_zero")
fn first_byte_or_zero(src: RawPtr<u8>, count: usize) -> u8 {
    if count == 0 {
        return 0;
    }
    let bytes = raw_read_bytes(src, count);
    return bytes[0];
}
```
