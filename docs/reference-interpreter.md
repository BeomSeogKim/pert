# Reference interpreter

This informative document describes the reference interpreter in
`internal/interp`. The operations it executes are the subset that
[I24](../spec/08-evaluation-and-ir.md) enumerates for I20. The interpreter takes compiler-produced, pre-optimization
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

Operations outside the subset make a run unavailable at the operation
(I25), with the observations made so far kept: implicit cleanup (`Release`),
function values and indirect calls, `split_write`, and the scoped thread
operations. Whole byte-array values are read back from their slot with
`Load`.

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

Two tests run the differential fixtures: `TestReferenceInterpreter`, for the
milestone decoder and an arithmetic fixture, and `TestConformanceTryShared`,
for `?` propagation, shared variant arms and ordered foreign observations on
the package in `internal/driver/testdata/conformance/try-shared`. Run them on
arm64 macOS with the macOS SDK and Clang; without `xcrun` or on another host
they skip the native half.

```sh
go test ./internal/driver -run '^(TestReferenceInterpreter|TestConformanceTryShared)$' -count=1 -v
```

## Status in the specification

The term "deterministic milestone subset" is defined in
[spec/00-terms.md](../spec/00-terms.md) by reference to I24, and I24's table
is the normative list of operations. The term "foreign-operation test
double" is still listed there among the terms whose meaning the rules do not
yet fix, and [spec/README.md](../spec/README.md) names the declaration and
binding of foreign-operation replacements in differential fixtures among its
known gaps. What stage 0 does for a double is the Go `interp.Double`
described above.
