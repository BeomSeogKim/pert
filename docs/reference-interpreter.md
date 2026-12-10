# Reference interpreter

This informative document describes the proposed I20 subset implemented by
`internal/interp`. The interpreter takes compiler-produced, pre-optimization
IR and explicit typed inputs for the stage-0 target `aarch64-apple-darwin`.
An execution returns a typed value, its first trap with a D3 span, or an
unavailable reason. It retains the fixture observations made before that
outcome. I8 verification is a separate compiler obligation.

## Milestone inventory

Lowering the clean decoder package in
`internal/driver/testdata/milestone/clean`, with its four `@test` functions
selected, emits the following operations. The inventory covers the codec and
its C adapter, including the array and iteration code in the tests.

1. Literal and integer operations — `Const`, `Add`, `Lt`, `Gt`.
2. Call and intrinsic dispatch — `Call`, `Intrinsic`.
3. Variants — `MakeVariant`, `VariantTag`, `VariantPayload`.
4. Byte arrays and views — `MakeArray`, `Store`, `SlotView`, `ViewLen`,
   `ViewIndex`.
5. Intrinsic names — `load_be`, `convert`, `checked_add`, `checked_slice`,
   `len`, `assert`, `assert_eq`, `raw_read_bytes`, `raw_data`,
   `raw_store`.
6. Terminators — `Jump`, `Branch`, `Switch`, `Return`.

For arithmetic and first-trap fixtures the interpreter also supports the
integer forms of `Sub`, `Mul`, `Div`, `Rem`, `Neg`, `Eq`, `Ne`, `Le` and
`Ge`, the E17 `checked_*`, `wrapping_*` and `saturating_*` forms of add,
sub, mul and signed negation, E19 `checked_div` and `checked_rem`, and the
explicit `Trap` terminator. Equality also covers booleans and fieldless
enums. Integer operations use the operand's bit width and signedness.
`load_be` takes a fixed-width integer word, and array and view operations
support byte elements. `Store` and `SlotView` use local byte-array slots.
The C adapter's raw primitives use byte pointers and pointer- or
`usize`-valued output cells.

The subset has no ownership-visible cleanup instruction. A language trap
ends execution at its site without unwind or cleanup (E11). The interpreter
retires local regions when their frame ends. Array-backed views and slices
retain their backing region, byte offset and length. An unsupported
executed operation or a trusted memory access that violates the modeled
range, liveness or alignment conditions makes a run unavailable. Fixture
inputs must meet the remaining trust obligations, including exclusive
access where required.

## Foreign-operation test doubles

A fixture supplies a Go `interp.Double` under the package-qualified IR
declaration ID of a direct `extern` call. The function receives typed
arguments and returns a typed value and an ordered list of observations.
The native fixture links a corresponding C implementation under the C
symbol declared by that `extern`. The two implementations adhere to the
same return and observation contract on the fixture inputs. A missing
binding makes execution unavailable at the call. Indirect foreign calls
are outside the subset.

A portable fixture format would need to fix the foreign declaration and ABI
symbol it binds, how to supply the paired implementations or replay the
same responses on each engine, and how to encode typed arguments, results,
regions and ordered observations, including any effects on memory or
cleanup. An input outside that declaration's contract would need a defined
unavailable outcome.

The differential tests compile the milestone IR with `xcrun clang` at
`-O0` and `-O2`. Each child either returns or supplies compiler-identified
trap evidence with `SIGABRT`. Native decoder observations use the checked
C adapter's status and out cells to recover the active `Result` variant
and its payload. A returned view is compared by the paired input region,
offset, length and bytes, including a zero-length result. Failed decoding
leaves both output cells unchanged. The arithmetic fixture compares a
host observer's ordered effects and explicitly declared cleanup marker
before return or trap. These are observations of the double. Disjoint
decoder out cells expose their final contents at this ABI boundary.

Run the differential fixtures on arm64 macOS with the macOS SDK and Clang.

```sh
go test ./internal/driver -run '^TestReferenceInterpreter$' -count=1 -v
```

## Proposed specification text

For the two open entries in `spec/00-terms.md`:

> **Deterministic milestone subset** — The pre-optimization typed IR
> fragment for the stage-0 decoder, its C adapter and its tests, comprising
> typed literals, byte arrays and local array storage, byte views and their
> bounds operations, the decoder's three trusted byte and pointer
> primitives, integer arithmetic and comparison, fieldless enums and
> `Option` and `Result` variants, assertions, direct calls and single-thread
> control flow with explicit returns and traps, as enumerated in the
> deterministic milestone operation table. (I20)

> **Foreign-operation test double** — A fixture-declared deterministic
> replacement for a direct foreign declaration, paired by declaration ID
> and ABI symbol across the reference and native executions, that provides
> the same typed results and ordered effects and cleanup for the paired
> inputs and live regions. (I20, I22, I23)

The operation table in the first entry would take the inventory and
arithmetic coverage above into the normative text. After adoption, replace
the I20 line in the specification README's Known gaps section with:

> I20's deterministic operations are enumerated in the deterministic
> milestone operation table. The portable binding and replay format for
> foreign-operation test doubles remains open.
