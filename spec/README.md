# Pert language and toolchain specification, v0

Status: Draft. The known open questions and outstanding implementation
evidence are listed under "Known gaps of this draft" and in
[Terms](00-terms.md). A stage-0 implementation exists; what it
covers is in [docs/stage0.md](../docs/stage0.md).

## Purpose (informative)

Pert is a native systems language where the compiler checks what authority a
function receives, how it returns recoverable errors, and which resource
guarantees it declares, and projects can require those guarantees across an
API.

Authority travels in values, including fields of private types (A5). Holding
a grant permits an operation; it does not establish use. Allocation contracts
cover calls and cleanup (C1, C4), and their evidence distinguishes
verification from declared trust (C9). Project rules can require verification
for every public function in a module and fail the build when the evidence is
insufficient (P11, P22).

The first intended use is a native binary data library embedded in an
existing service through the C ABI. A `Result` describes recoverable failure;
a trap can still end the host process (E11, A24). v0 promises neither freedom from
traps, blocking or IO nor an advantage in speed or agent productivity.

## Scope

This specification defines the Pert language and the contract of its
toolchain: what a source file means, what the checker accepts and rejects,
and what each command reads and writes. v0 is the intended first edition of
the language.

These versions are independent of the edition of this specification and of
one another: the schema of the build plan and the lock file (J2), the schema
of results (V1, V2), the fact schema of project rules (P2, P15), the version
of the policy evaluator (P18), the version of the intrinsic table (chapter
09) and the version of the diagnostic registry (D1).

## How to read it

- **Numbered provisions.** A numbered provision, such as S27, normally states
  a requirement and is normative. Its identifier is stable: it is never
  reused and does not change when the provision moves. The letter carries no
  meaning, and the provisions of a chapter are ordered by topic, not by
  number. A provision cites another by its identifier. Three provisions (B6,
  F3, F11) state no requirement of their own and say which provisions do; a
  numbered provision in an informative section has that section's status.
- **Other normative text.** Grammar productions, signature tables, schema
  blocks, the rows of the diagnostic registry, decision tables and the
  required observations of the conformance probes are normative. Where the
  order of rows or productions matters, the chapter says so before the table
  or the grammar.
- **Informative text.** A section marked "(informative)", an example and a
  note explain the rules and add no requirement. If one disagrees with a
  rule, the rule holds.
- **Notation.** A chapter defines its notation before using it: the grammar
  in chapter 02, signatures in chapter 09, schemas in chapters 11 and 16,
  layout in chapter 18.
- **Terms.** A term is defined before a rule uses it: in
  [00-terms.md](00-terms.md) when an earlier chapter uses it, and otherwise
  in its chapter. Definitions state the meanings of terms under their cited
  provisions and add no independent requirement; the cited provision governs
  in case of disagreement. The same file lists the terms whose meaning the
  rules do not yet fix.

## Conformance

A claim of conformance names its subject and, where the cited rules depend on
them, the plan, the target, the configuration and the stage. The rules place
requirements on these subjects:

| Subject | Rules that govern it, for example |
|---|---|
| A source file and its module | S1, S19, Y1 |
| A program checked in its plan for a target | G9, G10, G26, X12 |
| A build plan, a lock file, a policy file, a fixture | J1, J2, J16 to J18, P1, P2, J24, J25 |
| A command, the formatter included | X12, X14, S5, M27 to M30 |
| A result and the tool that produces it | V1, V4, X16, X17 |
| A consumer of results or of facts | V2, X21, Q27, P15 |
| A compiled artifact and the evidence of its execution | I8 to I10, I20, G3, G14, A25 |
| A release of the diagnostic registry | Q26 |

A claim for one subject establishes only the stated scope: a source file that
parses is not evidence of a successful check for a target. A command still
has to meet every requirement that spans stages, such as the check of an
identical plan before a build that X12 requires.

Support for checking a target, evidence of native linking and execution,
specification fixtures and measured performance are separate claims (G3; see
"milestone" in [00-terms.md](00-terms.md)). A statement about speed or size
appears in this specification only with its measurement and the way to
reproduce it; this draft contains none.

## Chapters

| No. | Chapter |
|---|---|
| 00 | [Terms](00-terms.md) |
| 01 | [Source text and names](01-source-and-names.md) |
| 02 | [Grammar](02-grammar.md) |
| 03 | [Types and layout](03-types-and-layout.md) |
| 04 | [Ownership, loans, views and cleanup](04-ownership.md) |
| 05 | [Errors, traps and arithmetic](05-errors-and-arithmetic.md) |
| 06 | [Authority, entry points, trusted operations and the C ABI](06-authority-and-c-abi.md) |
| 07 | [Threads and sharing](07-threads.md) |
| 08 | [Evaluation order and the typed IR](08-evaluation-and-ir.md) |
| 09 | [Intrinsics and attributes](09-intrinsics-and-attributes.md) |
| 10 | [Targets, platform services and linking](10-targets.md) |
| 11 | [Build plan, lock file and fixtures](11-plan-lock-fixtures.md) |
| 12 | [Project rules](12-project-rules.md) |
| 13 | [Allocation contracts, cost evidence and benchmarks](13-allocation-and-benchmarks.md) |
| 14 | [Tests and commands](14-tests-and-commands.md) |
| 15 | [Diagnostics and queries](15-diagnostics-and-queries.md) |
| 16 | [Result schemas](16-result-schemas.md) |
| 17 | [Diagnostic registry](17-diagnostic-registry.md) |
| 18 | [Canonical formatting](18-formatting.md) |

## Implementation evidence (informative)

The [golden corpus](../internal/golden/COVERAGE.md) records stage-0 parser
and formatter cases and their coverage of the grammar and formatting
rules. The [plan and lock JSON Schemas](../schema/README.md) describe
schema 1.0 document shapes and constraints on decoded values. The
toolchain also validates the source JSON and resolved inputs under
[chapter 11](11-plan-lock-fixtures.md).

## Known gaps of this draft

- Terms that the rules use without fixing their meaning are listed in the
  section "Terms whose meaning the rules do not yet fix" of
  [00-terms.md](00-terms.md). Until each is settled, "a term is defined
  before a rule uses it" does not hold for it.
- I24 enumerates the required deterministic operations for I20. The
  declaration and binding of foreign-operation replacements in differential
  fixtures remain open.
- The minimum deployments of G2 are proposals. No compatibility is claimed
  before they are confirmed against real SDKs, runners at the floor and C
  fixtures.
- Neither X22 nor V9 says whether a separately supplied sysroot has an
  identity of its own or is covered by the identity of the SDK, and the lock
  file does not pin it.
- V9 fixes the form of the identity record of an SDK, a linker and a driver but
  leaves how each obtains its identity text open. V24 defines the query row
  envelope. V32–V36 specify the witness rows. Other query kinds still lack
  complete definitions of the members of `data`.
- The numeric defaults of J11 and J14 are binding as defaults; no rule claims
  that they are optimal, and nothing has been measured.
- [Stage-0 target files](../docs/target-files.md) describe the implemented
  JSON descriptor and binding subset. The portable file formats,
  including the representation of the G12 descriptor data and complete
  pinned signature evidence under G13, remain open (G11, G12, G13).
