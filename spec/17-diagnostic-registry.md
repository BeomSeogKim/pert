# 17. Diagnostic registry

This chapter is the registry of built-in diagnostic codes, version 1.0, for the
contracts of the other chapters.

## Domain order

| D7 order | Domain | Coverage |
|---:|---|---|
| 1 | PLAN | Plan, lock, pin resolution and declared package inputs |
| 2 | LEX | Pert source bytes, tokens, escapes and literal spelling |
| 3 | SYN | Pert expression, statement, pattern and declaration grammar |
| 4 | NAME | Resolution, visibility, module imports and unused names |
| 5 | ATTR | Attribute spelling, arguments and attachment |
| 6 | TYPE | Value and function types, constructors, layouts and intrinsic domains |
| 7 | FLOW | Completion, transfer of control, exhaustiveness and discard |
| 8 | CONST | Required constant evaluation and evaluator limits |
| 9 | OWN | Moves, initialization, duplication and cleanup state |
| 10 | LOAN | Borrow modes, conflicts, mutable places and view origins |
| 11 | RESULT | Propagation and normal-path Result obligations |
| 12 | AUTH | Entry grants, capabilities and trusted-call restrictions |
| 13 | ABI | Foreign signatures, bindings and external linkage |
| 14 | THREAD | Scoped workers, joins, thread sharing and atomics |
| 15 | TARGET | Per-target availability, branch coverage and native stages |
| 16 | COST | Allocation contract failures and resource reports |
| 17 | RULE | Policy syntax, evaluation, baseline verification and exemptions |
| 18 | FIXTURE | Validity of fixture expectations and fixture evidence |
| 19 | TEST | Test signatures, selection, grant delivery and execution |
| 20 | BENCH | Benchmark protocol, checksum and comparative evidence |
| 21 | IR | Internal IR verifier rejections |
| 22 | TOOL | Invocation, lookup, execution, formatting and tool failures |

## Codes

| Fixture class | Meaning in a completed J25 negative check |
|---|---|
| M | A source/policy primary in the fixture uses a J26 marker in that file at its matching span. |
| J | Only the J25 `spanless` expectation can represent its primary: in plan or lock JSON, in bytes that a marker cannot quote, or genuinely absent. |
| N | Outside the negative fixture's expected-error multiset, including reports, incomplete checks, outer harness failures, link/launch/command results and compiler faults. |

| Code | Severity | Fixture | Trigger or report meaning | Source rules |
|---|---|---|---|---|
| PLAN.0001 | error | N | A plan or lock input is not a UTF-8 JSON object without BOM. | G4, J1 |
| PLAN.0002 | error | J | A JSON object repeats a key. | G4, J1 |
| PLAN.0003 | error | J | An object contains a key outside its schema. | G4, J1 |
| PLAN.0004 | error | J | A required key is missing. | G4, G5, J1 |
| PLAN.0005 | error | J | A field has the wrong JSON type, spelling, range or permitted value. | G4, J1, J7, J11, J14, X28, J47 |
| PLAN.0006 | error | N | The plan or lock schema version is unsupported. | J2 |
| PLAN.0007 | error | J | A list repeats a target, path, product name, feature or benchmark ID that must be unique. | G4, J3, J6, J8, J13 |
| PLAN.0008 | error | J | An input path violates its written form, allowed root, component or kind constraints. | G5, G7, G25, J3, J15, J16, J38, J44, J45 |
| PLAN.0009 | error | J | A dependency name differs from its package name or one resolved name and directory do not identify each other uniquely. | S20, G7, J4 |
| PLAN.0010 | error | J | Package dependencies contain a cycle. | G7, J4 |
| PLAN.0011 | error | J | A dependency does not support a requested root target. | G1, J5 |
| PLAN.0012 | error | J | A target floor or CPU feature set conflicts with the required root or dependency minimum. | G2, G24, J5, J7 |
| PLAN.0013 | error | J | A requested CPU feature is absent from the pinned descriptor. | G24, J8 |
| PLAN.0014 | error | J | An entry module is absent, belongs to a different package or lacks the required main declaration. | S32, J6, J43 |
| PLAN.0015 | error | J | The fixture mapping and the policy rule ID set differ. | P1, P16, J10 |
| PLAN.0016 | error | J | A deadline override names no discovered test or fixture. | X2, J11, J21 |
| PLAN.0017 | error | J | A benchmark names no qualifying benchmark function of the root package. | C18, J13 |
| PLAN.0018 | error | J | The root lock lacks the requested immutable toolchain, dependency, binding or target entry, or contains an extra or inconsistent entry, or its selected toolchain entry has a present `components` object without `compiler`. | B12, G6, J9, J15, J16, J18, J41, J46 |
| PLAN.0019 | error | J | A pinned toolchain manifest or dependency tree enumerates incompatible components, or a decoded installed toolchain manifest has no `compiler` entry. | G7, J18, J19, J37 |
| PLAN.0020 | error | N | A required input to a pin cannot be obtained locally, including when an exact directory entry is absent under J38 or when a required parent step cannot be taken or an exact entry is absent under J45. | G6, J17, J36, J38, J41, J45 |
| PLAN.0021 | error | N | The recomputed digest of a pinned local input differs from its lock. | G6, J17, J41, J46 |
| PLAN.0022 | error | N | A required plan, policy, data file or declared input outside the pin check cannot be obtained, or the exact root lock entry is absent during ordinary `plan`. | G5, J3, P1, J15, J40 |
| PLAN.0023 | error | J | A fixture plan uses a prohibited key, incompatible package, target, grant of inputs or toolchain. | G5, J22, J23 |
| PLAN.0024 | error | J | Fixture location, identity, isolation or uniqueness requirements fail. | J21 |
| PLAN.0025 | error | N | The installed toolchain's `components.json` cannot be decoded as the J37 UTF-8 object with unique component names and directory-path values. | J17, J37 |
| LEX.0001 | error | J | Source contains an invalid UTF-8 byte sequence. | S1, Y1 |
| LEX.0002 | error | J | Source begins with a UTF-8 BOM. | S1, Y1 |
| LEX.0003 | error | J | Source contains a raw NUL byte. | S1, Y1 |
| LEX.0004 | error | J | Source contains a CR without the following LF. | S1, Y1 |
| LEX.0005 | error | M | A character sequence starts no permitted token. | S2, Y1, Y2 |
| LEX.0006 | error | M | A numeric token has a malformed digit, separator, exponent or suffix. | T2, Y3, Y4 |
| LEX.0007 | error | M | A quoted literal is unterminated or contains a forbidden raw control character. | Y1, Y6 |
| LEX.0008 | error | M | A literal uses an unrecognized escape or a Unicode escape outside the scalar range. | T8, Y6 |
| LEX.0009 | error | M | A character literal does not decode to exactly one Unicode scalar. | T8, Y6 |
| SYN.0001 | error | M | A token or end of file does not fit the applicable [chapter 02](02-grammar.md) production, absent a more specific trigger. | S7, S8, S9, S10, S12, S13, S18, S29, S33, S34, S35, S36, Y1, Y12, Y17, Y18, Y19, Y20 |
| SYN.0002 | error | M | A declaration or binding requires an identifier but has a reserved word or a bare discard there. | S2, S7, S8, F8 |
| SYN.0003 | error | M | A comparison is chained without parentheses. | S30, Y16 |
| SYN.0004 | error | M | A pattern has a bare top-level name, an unsupported nested payload pattern or a literal in a payload position. | S16, F4 |
| SYN.0005 | error | M | A literal kind has no v0 pattern form. | Y24, S16 |
| SYN.0006 | error | M | The assignment destination or write operand is not a storage place. | S18, Y13, Y23 |
| SYN.0007 | error | M | A comma is used in an empty list or to turn a parenthesized expression into a tuple. | S34 |
| SYN.0008 | error | M | A scoped split or spawn lacks its prescribed bindings or blocks, or is used as a value. | S35, K18 |
| SYN.0009 | error | M | The operand of explicit move lacks place syntax or fails the move storage requirement. | O4, O38, K11 |
| NAME.0001 | error | M | A name or qualified member has no binding in this scope, or a path has no value binding in an ordinary value expression under A36 or Q35. | S21, S24, S26, S41, B3, A36, X30, Q35, S42 |
| NAME.0002 | error | M | A cross-module use lacks a direct import required by S21 in the plan being checked, or uses a test-only import outside the functions that X26 permits. | S21, X26 |
| NAME.0003 | error | M | A declaration, variant or struct field is inaccessible at this use. | S22 |
| NAME.0004 | error | M | A name is declared twice in one scope. | S25 |
| NAME.0005 | error | M | A declaration shadows a name in an overlapping scope. | S25 |
| NAME.0006 | error | M | A declaration would shadow an unqualified prelude binding. | B3, K26 |
| NAME.0007 | error | M | Direct module imports form a cycle. | S23 |
| NAME.0008 | error | M | An import has no resolved use and coverage excludes a possible unchecked use. | S27, F11, S37, S42 |
| NAME.0009 | report | N | A named local has no resolved use, with incomplete coverage recorded when applicable. | S27, F11, S37 |
| NAME.0010 | report | N | An unresolved possible use leaves import-use coverage incomplete. | S27, S37, F11, X26 |
| NAME.0011 | error | J | A module path is invalid or duplicates another after the required case folding. | S19, S20, G25 |
| NAME.0012 | error | M | A visibility modifier is applied to an enum variant. | S22 |
| NAME.0013 | error | M | A call is ambiguous or its resolved callee is not a callable declaration or typed function value. | S26 |
| NAME.0014 | error | M | An import without `@test` has at least one resolved use, all its resolved uses are inside `@test` functions, and coverage rules out any unchecked use outside them. | X26, S37 |
| ATTR.0001 | error | M | An attribute name is unknown. | S31, K22 |
| ATTR.0002 | error | M | An attribute occurs more than once on a single attachment. | S31, K22 |
| ATTR.0003 | error | M | An attribute is attached to the wrong declaration or type form. | S31, C5, X26, Y7, K22 |
| ATTR.0004 | error | M | An attribute's arity, argument kinds, keys, literal constraints or permitted values are invalid. | K22, K23, K24, A14 |
| ATTR.0005 | error | M | A declaration carries `@test` and `@bench`, whose required signatures cannot both hold. | X1, C18 |
| TYPE.0001 | error | M | A context requires one type and the supplied expression has another, including a mismatched initializer. | T1, T4, T27, T31, S7, S13, S26, E25, E26, T37, S39, O40, Q37, S40 |
| TYPE.0002 | error | M | Context does not determine the type of an unsuffixed numeric literal or an inferred intrinsic type variable. | T2, K3 |
| TYPE.0003 | error | M | A numeric literal is outside its contextual or suffixed type's range after the immediately preceding minus. | T2, Y5 |
| TYPE.0004 | error | M | The operator is undefined on the supplied types, equality on views included. | T3, T4, T8, E16, E20, E21, E23, E25, E26, S30, Q37 |
| TYPE.0005 | error | M | An explicit conversion is outside the source/destination domains or width relationship on this target. | T5, T6, T7, T21, E15, K3, K5 |
| TYPE.0006 | error | M | A type constructor or intrinsic has the wrong type-argument arity or inadmissible type arguments. | T28, B4, K3, Y8, Y18 |
| TYPE.0007 | error | M | A call has the wrong number of value arguments. | S26, K3, Y21 |
| TYPE.0008 | error | M | The element of a repeated array initializer does not copy implicitly, also when the length is zero. | T9, O1 |
| TYPE.0009 | error | M | A borrow, slice, view or sequence projection has an inadmissible source type or lacks the explicit array-to-slice form. | T11, T12, O17, O18, B7, K6 |
| TYPE.0010 | error | M | An index has the wrong type or indexes a non-indexable type, including Text. | T1, T13, T14 |
| TYPE.0011 | error | M | A repr(C) struct contains a field without a C-compatible layout. | T16, A19 |
| TYPE.0012 | error | M | A layout query requires a sized type or, for offsetof, a struct with the named direct field. | T17, T32, K12 |
| TYPE.0013 | error | M | Struct construction lacks a field. | T18, Y21 |
| TYPE.0014 | error | M | Struct construction specifies a field twice. | T18, Y21 |
| TYPE.0015 | error | M | A constructor names an undeclared field or uses a constructor form incompatible with its resolved declaration. | T18, Y21 |
| TYPE.0016 | error | M | An explicit enum representation is invalid for this kind of enum, or an explicit discriminant lacks a permitted representation. | T21, Y8 |
| TYPE.0017 | error | M | A repr enum omits a discriminant. | T21 |
| TYPE.0018 | error | M | A repr enum repeats a discriminant. | T21 |
| TYPE.0019 | error | M | A discriminant is outside the backing unsigned type. | T21 |
| TYPE.0020 | error | M | A first-class reference type is required where only a borrow mode or view is supported. | T23 |
| TYPE.0021 | error | M | A function value's parameter modes, return type or origin disagree with the required function type. | T25, Y10 |
| TYPE.0022 | error | M | An iteration source or range bound type is inadmissible. | S14 |
| TYPE.0023 | error | M | A pattern names a variant of a different type or has the wrong payload arity. | Y14, S16, T20 |
| TYPE.0024 | error | M | An enum match contains a wildcard arm. | S17 |
| TYPE.0025 | error | M | A named payload binding is unused. | F12, S16 |
| TYPE.0026 | error | M | Shared-arm alternatives are not variants or disagree on binding names, types or ownership modes. | Y14, Y15 |
| TYPE.0027 | error | M | A resolved intrinsic has operands outside its declared domain, absent a more specific trigger. | K3, K12, K14 |
| TYPE.0028 | error | M | The destination of a simple or compound assignment has slice type, including Bytes. | S38, T10, T32, Y23 |
| TYPE.0029 | error | M | A write parameter in a source function declaration or function type has a view-bearing type under O39. | O8, O39 |
| FLOW.0001 | error | M | A non-unit function has a normally completing path without a returned value. | S11, S12, S33 |
| FLOW.0002 | error | M | A break or continue has no enclosing loop in this function. | S15, S33 |
| FLOW.0003 | error | M | A match fails to cover a possible value or required variant. | S16, S17 |
| FLOW.0004 | error | M | Match arms overlap. | S16 |
| FLOW.0005 | error | M | A non-unit, non-diverging expression is implicitly discarded without the required explicit discard. | S28, F8, E6 |
| CONST.0001 | error | M | A constant depends cyclically on itself. | T29, I19 |
| CONST.0002 | error | M | A required constant uses an operation, subject or dependency outside the constant evaluator. | T9, T21, T29, I19 |
| CONST.0003 | error | M | An operation actually evaluated in a required constant overflows or otherwise has invalid evaluation. | T29, I19, B10 |
| CONST.0004 | error | N | The evaluator reaches its finite resource limit, independently of the validity of the expression. | I19 |
| OWN.0001 | error | M | A named value of a moving type is passed or assigned by value without explicit move. | O1, O4, O10 |
| OWN.0002 | error | M | A read reaches a moved place before whole reinitialization. | O4, O6, T30, O41, Q36 |
| OWN.0003 | error | M | A read lacks definite initialization on every reaching path. | T30, O6, O41, Q36 |
| OWN.0004 | error | M | A field or element is moved out of a still-owned aggregate. | O5 |
| OWN.0005 | error | M | A control-flow join mixes initialized and uninitialized cleanup states. | O7, O34 |
| OWN.0006 | error | M | Explicit copy would duplicate a nonduplicable component or a pending obligation. | O2, H14, K11 |
| OWN.0007 | error | M | Static data requires dynamic initialization, allocation or intrinsic cleanup. | O32 |
| OWN.0008 | error | M | An operation takes ownership from a borrowed binding whose owner retains the value. | O5, O8, S14, F1 |
| LOAN.0001 | error | M | A write or exclusive access overlaps storage covered by a live view. | O13, O14, O21, I5, I6 |
| LOAN.0002 | error | M | An assignment or exclusive argument selects storage that is immutable. | O8, O18, O35, Y23 |
| LOAN.0003 | error | M | A supplied argument mode does not match the required borrow mode. | O8, O9, O10 |
| LOAN.0004 | error | M | A loan is named outside an allowed binder, stored, returned or captured. | O11, O12 |
| LOAN.0005 | error | M | A view-bearing result lacks one valid declared origin or an origin annotation is misplaced. | O16, O19, O20, T12, B1, Y9 |
| LOAN.0006 | error | M | A returned view does not derive from the declared origin, or a trusted-invocation view escapes. | O19, O20, B1, A29 |
| LOAN.0007 | error | M | A live view or derived loan outlives its origin or survives a move, release, replacement or reallocation of that origin. | O3, O12, O20, O21 |
| LOAN.0008 | error | M | An exclusive parent loan touches a part during its live reborrow. | O13, O15 |
| LOAN.0009 | error | M | Computing a right operand invalidates the reserved destination before the write. | I3, I6 |
| LOAN.0010 | error | M | Live loans or accesses overlap incompatibly, absent a more specific view, reborrow or reserved-destination trigger. | O13, O14, I5, I6 |
| RESULT.0001 | error | M | A pending Result is discarded, overwritten or abandoned on normal exit, directly or inside another value. | E4, E5, E28, F1, F2, I5, E30, E31, Q38 |
| RESULT.0002 | error | M | Propagation is applied to a non-Result or outside a function returning Result. | E2, E6 |
| RESULT.0003 | error | M | Propagation cannot preserve the enclosing Result's identical error type. | E2, E3 |
| AUTH.0001 | error | M | A capability is fabricated or widened without an authorized input. | A1, A3 |
| AUTH.0002 | error | M | A constant, static or initializer obtains, constructs or holds authority. | A6, O32 |
| AUTH.0003 | error | M | A privileged operation or foreign adapter lacks a covering grant or permitted host obligation. | A1, A4, A10, A14 |
| AUTH.0004 | error | M | A main or test grant parameter has an inadmissible type, optional form or mode. | A7, A9, A27, S32, X1 |
| AUTH.0005 | error | M | A grant kind occurs more than once in an entry signature. | A7, A27 |
| AUTH.0006 | error | M | The language main has a return type other than u8. | A7, E12, S32 |
| AUTH.0007 | error | M | A raw pointer occurs outside an allowed declaration or a raw primitive is used outside a trusted body. | A11, A16, B9, K15 |
| AUTH.0008 | error | M | An unsafe-call or foreign function is called from an untrusted body. | A12, A13 |
| AUTH.0009 | error | M | A foreign declaration is missing the required unsafe-call obligation. | A13 |
| AUTH.0010 | error | M | A foreign declaration is missing an explicit authority declaration. | A14 |
| ABI.0001 | error | M | A C parameter/result has no allowed ABI representation or uses a Pert borrow mode. | A19, A20, Y11 |
| ABI.0002 | error | M | A callback declaration or call confuses C callback, data pointer or Pert function conventions. | A23, Y11 |
| ABI.0003 | error | M | An extern signature or calling convention disagrees with the pinned binding for a reachable target. | G11 |
| ABI.0004 | error | M | A project-defined extern has no binding supplying its signature on a reachable target and lacks the required `@assume_abi` mark. | A15, G11 |
| ABI.0005 | error | N | Two external definitions collide in the same link. | A18, J43 |
| THREAD.0001 | error | M | A spawn worker is not a named free function with compatible arguments. | H1, H2, S35 |
| THREAD.0002 | error | M | A non-unit handle lacks an explicit join on a normal exit or is dropped or ignored instead. | H3, H4, F2, F8, H22 |
| THREAD.0003 | error | M | A scope-bound handle would escape, enter an aggregate, be copied or cross threads. | H3, H8 |
| THREAD.0004 | error | M | A worker argument or component cannot transfer by ownership. | H7, H8, H11, H12 |
| THREAD.0005 | error | M | A worker's shared referent or grant cannot be shared across threads. | H7, H8, H9, H11 |
| THREAD.0006 | error | M | A loan or view passed to or returned by a worker lacks a sufficient lifetime through join and subsequent use. | H9, H10 |
| THREAD.0007 | error | M | An atomic order is not a permitted constant of AtomicOrdering for this operation. | H15, K16 |
| THREAD.0008 | error | M | An access to a live atomic representation bypasses its atomic operations, or concurrent conflicting accesses cannot meet H13. | H9, H13, H14, H16, K17 |
| THREAD.0009 | error | M | A consumed join handle is joined again. | H3, H4, O4 |
| TARGET.0001 | error | M | A target-specific operation occurs in code checked under G9 and G10 on a target where that operation is unavailable. | G9, G10 |
| TARGET.0002 | report | N | A parsed arm was checked on no declared target. | F13, G9 |
| TARGET.0003 | error | N | Pinned signature evidence is unavailable for an affected target check. | G13 |
| TARGET.0004 | error | N | Native link cannot proceed because its required SDK, linker or sysroot is unavailable. | G13, G20, G22 |
| TARGET.0005 | error | N | The requested target execution has no usable compatible runner. | G14 |
| TARGET.0006 | error | J | The requested product or linkage mode is unsupported on the specified target. | G22 |
| TARGET.0007 | error | N | Object emission or linking fails after its prerequisites were resolved, with originating tool evidence. | G20, G22 |
| COST.0001 | error | M | A declared noalloc contract reaches an allocation request, including covered cleanup or spawn. | C1, C3, C4, C8, C9, C10, C27, H18, C46, C48 |
| COST.0002 | error | M | A declared noalloc contract reaches an operation with unknown allocation status. | C4, C7, C8, C9, C10, C27, C46, C48 |
| COST.0003 | error | M | Conversion to a noalloc function type lacks a verified or explicitly trust-dependent guarantee. | T25, C5, C6 |
| COST.0004 | report | N | Per-target struct layout padding is reported. | T19, C12, C14 |
| COST.0005 | report | N | Static allocation site count or size estimate is reported. | C11, C14 |
| COST.0006 | report | N | A release site or static release count is reported. | O26, F2, C11, C14 |
| COST.0007 | report | N | A copy-size estimate is reported. | O2, C11, C14 |
| COST.0008 | report | N | A residual bounds or overflow check is reported with its reason or explicit uncertainty. | C12, C14, F14 |
| COST.0009 | report | N | A missed-vectorization item or its unknown attribution is reported. | C12, C13, C14 |
| COST.0010 | report | N | Native frame size is reported with its attribution and precision. | C12, C14 |
| COST.0011 | report | N | Native machine-code size is reported with its attribution and precision. | C12, C14 |
| COST.0012 | report | N | A function's allocation proof status is reported with reachable assumptions as applicable. | C9, C14, C27, C47, C48, C52, C53 |
| COST.0013 | report | N | Instrumentation reports allocation attempts, successes, requested/granted bytes or unknown measurement coverage. | C23, C24 |
| RULE.0001 | error | M | A project rule is violated by a non-exempt witness, including the prohibited direct-import example. | P7, P9, P20, J31, J32, P29, P30, P31 |
| RULE.0002 | error | M | A required policy outcome is indeterminate because facts or selector membership are insufficient. | P8, P19, P22, P24, P25, P30, P31 |
| RULE.0003 | error | N | The effective policy digest differs from the externally supplied baseline. | P18, P19, P22 |
| RULE.0004 | error | M | An exemption is stale because its site no longer identifies a violating witness. | P17, J34 |
| RULE.0005 | error | M | An exemption site matches more than one witness. | P17, J32, J33 |
| RULE.0006 | error | N | A rule's required passing or failing fixture was run and failed its contract. | P16, J24, J25, J30, P32 |
| RULE.0007 | error | M | A nonoptional selector is certainly empty for this rule. | P7, P25, J31 |
| RULE.0008 | error | M | The named rule does not permit exemption. | P17, J34 |
| RULE.0009 | error | M | Multiple exemptions of one rule resolve to the same witness. | P17, J34 |
| RULE.0010 | error | M | A wildcard or malformed exemption site is used. | P17, J32 |
| RULE.0011 | error | M | A policy file names an unsupported fact schema. | P2, P15, Y25 |
| RULE.0012 | error | M | A policy file does not parse as the specified tokens and productions. | P3, P4, P5, P6, P27, Y25 |
| RULE.0013 | error | M | A package repeats a selector or rule identifier in its policy namespace. | P1 |
| RULE.0014 | error | M | A policy relation, field, edge, predicate, selector or typed literal is unknown or ill-typed. | P3, P4, P5, P6, P12, P14, P27 |
| RULE.0015 | error | M | Policy selectors form a reference cycle. | P5 |
| RULE.0016 | error | M | An exemption names no declared rule. | P17 |
| FIXTURE.0001 | error | N | The expectations of a negative fixture contain a malformed or misplaced marker, a duplicate field, a missing required rule ID, an unknown target, an unknown or retired code, a report or N-class code used as an expected error, or a locator for the wrong kind of primary. | J25, J26, J29, Q19 |
| FIXTURE.0002 | error | N | A fixture locator has no marked line or identifies zero, several or an out-of-range occurrence. | J26, J27, J28 |
| FIXTURE.0003 | error | N | A negative fixture has no expected error or its required failing witness label is missing, duplicated or points to the wrong rule. | J21, J25, J30 |
| FIXTURE.0004 | error | N | A completed fixture check differs from the expected error multiset, marker constraints or designated witness. | X8, J25, J28, J30 |
| FIXTURE.0005 | error | N | A passing rule fixture did not demonstrate satisfaction on a nonempty certain subject set without errors. | P16, J24, P32 |
| TEST.0001 | error | M | A test declaration has a wrong return type or other invalid test signature, absent a more specific grant or attribute error. | X1, A9 |
| TEST.0002 | error | N | An explicit test or fixture selector matches no exact ID. | X9 |
| TEST.0003 | error | N | Default test discovery yields an empty suite. | X9 |
| TEST.0004 | error | N | A required declared launcher or test grant is missing. | A8, A9, X4, H20 |
| TEST.0005 | error | N | A test trapped when normal completion was required. | X5, X7, E13 |
| TEST.0006 | error | N | An expected-trap test lacks the matching trap kind, termination or post-entry evidence. | X7, E13 |
| TEST.0007 | error | N | A selected test or fixture exceeded its recorded deadline. | X5, X10, X11, H19, H20 |
| TEST.0008 | error | N | A test terminated abnormally without the required language-trap evidence. | X5, X10, E14 |
| TEST.0009 | error | N | A selected item was skipped or unavailable, or could not be launched by its runner. | X5, X10, X11 |
| TEST.0010 | error | N | A test that expects ordinary completion was reported as completed without the evidence that its body was entered. | X10, V20 |
| BENCH.0001 | error | M | A benchmark function does not accept exactly one read Bytes input and return a u64 checksum. | C18, J13 |
| BENCH.0002 | error | N | The benchmark fixture does not match its declared digest. | C18, C25, J13 |
| BENCH.0003 | error | N | The measured checksum differs from the registered expected checksum. | C19, C25 |
| BENCH.0004 | error | N | The invocation specifies an invalid benchmark protocol or replaces a plan-owned margin. | C18, C20, C25, J14 |
| BENCH.0005 | report | N | A valid comparison is inconclusive, including when it lacks a preregistered margin. | C21, C25, C28 |
| BENCH.0006 | report | N | Required comparative measurement evidence has no matched arms, defined ratio or adequate sample coverage. | C20, C21, C22, C24 |
| IR.0001 | error | N | An edge in generated IR disagrees with the destination block parameter types. | I7, I8, D22 |
| IR.0002 | error | N | An IR value is used without a dominating definition. | I7, I8, D22 |
| IR.0003 | error | N | A generated IR place operation is invalid. | I7, I8, D22 |
| IR.0004 | error | N | Generated IR contains incompatible loans. | I7, I8, D22 |
| IR.0005 | error | N | Generated IR control-flow edges have inconsistent cleanup state. | I7, I8, D22 |
| TOOL.0001 | error | N | A command, option, selector form or required argument is invalid. | X12, X13, X14, X27, D18, D25 |
| TOOL.0002 | error | N | A supplied source snapshot, fix preview or query selector is stale. | D9, D18 |
| TOOL.0003 | error | N | The selector is ambiguous where an exact singleton is required. | D18, D25 |
| TOOL.0004 | error | N | An explain request names no code or available occurrence under the selected identity. | D1, D14 |
| TOOL.0005 | error | N | A launched program returns a nonzero normal exit value. | X24, E12 |
| TOOL.0006 | error | N | A launched program terminates with an evidenced language trap. | X24, E9, E11, B10 |
| TOOL.0007 | error | N | A launched program terminates abnormally without an evidenced language trap. | X24, E14 |
| TOOL.0008 | error | N | A launched program times out. | X24 |
| TOOL.0009 | error | N | A requested executable could not be launched. | X14, X24 |
| TOOL.0010 | error | N | A compiler IR verification stage fails internally before it can deliver an I8 verifier verdict. | D22, I8 |
| TOOL.0011 | error | N | An internal tool or worker failure prevents completion, absent a more specific internal-failure code. | D22, X14 |
| TOOL.0012 | error | N | Required result evidence is missing, truncated or undecodable at the consumer. | X10, X16, X21 |
| TOOL.0013 | error | N | A completed differential fixture found different specified observations or typed results. | I20, I22, I23 |
| TOOL.0014 | report | N | fmt --check found a noncanonical source with a canonical rendering. | S4, S5 |
| TOOL.0015 | error | N | A construct the specification defines is not supported by this toolchain. | V4, X14 |

## Selecting and rendering an occurrence

- **Q1.** A built-in occurrence uses exactly the active code and severity of
  its row and carries the D2 evidence, including the relevant rule or contract
  detail when one code covers several operand or schema forms.
- **Q2.** For one failed premise emit the most specific matching row, using a
  generic grammar, name, type, schema or internal-tool code only if no more
  specific trigger covers that premise, and retain independent errors under D6.
- **Q36.** When a read fails the initialization requirement of O4,
  O6 or O41, the checker reports `OWN.0002` if the selected place
  is moved on every reaching path with no whole reinitialization
  after the move, and otherwise reports `OWN.0003` (T30, I2, G30,
  D6, Q2).
- **Q3.** Given a visible resolved value, a contextual type mismatch is
  TYPE.0001, a disallowed operator is TYPE.0004, an inadmissible explicit
  conversion is TYPE.0005 and a noncopying named argument needing transfer is
  OWN.0001.
- **Q37.** For a binary operator whose operands must have identical
  types under T4 or T31, if the operator admits two operands of the
  left operand's established type and the right operand's established
  type differs, the checker reports `TYPE.0001` at the right
  operand (T2, E20, E25, E26, Q2, Q3, Q6).
- **Q35.** In an ordinary value expression the checker reports
  `NAME.0001` at a path that names only a type, a module or a
  built-in operation without a value form, or whose member is
  absent from a built-in module, with a more specific call or
  syntax diagnostic selected under Q2 where it applies (B3, S21,
  S26, T25, Y18, G8, G27, K26).
- **Q28.** For a broken declared noalloc contract, C27's decisive status
  selects COST.0001 for may_allocate or COST.0002 for unknown, with the
  shortest C10 witness for that status and no failure for verified or
  trust_dependent.
- **Q4.** A write overlapping a live view is LOAN.0001, another conflicting
  access uses its specific LOAN row when available, and a second join of an
  already consumed handle uses THREAD.0009 with the first consumption as
  related evidence.
- **Q33.** When one operation satisfies both `LOAN.0007` and
  `LOAN.0009` by invalidating the same storage, emit `LOAN.0007`
  for that invalidation with its O33 evidence and optionally the
  reserved destination as D2 related evidence, retaining
  independent errors under Q2 and D6 (I3, I6, O21).
- **Q5.** Report a literal's range error at the literal, a failed required
  evaluation at the evaluated operation, and an ordinary executed trap with its
  B10 kind and site as runtime evidence under E9–E14.
- **Q32.** Within each check of a program or fixture for one plan,
  target and configuration, the checker emits one `CONST.0003`
  per distinct defining operation reached with invalid constant
  evaluation, with the evaluated expression as the primary span
  under T29 and Q5 and with references that depend on the failure
  treated under D6 and optionally attached as related spans under
  D2 (I19, V16, V20).
- **Q34.** Within each check of a program or fixture for one plan,
  target and configuration, the checker emits one `CONST.0001`
  for each constant that depends on itself through references
  followed by required constant evaluation, using its initializer
  as the primary span for a cycle through initializers and treating
  references that reach the cycle from outside it as dependent
  failures under D6 with optional D2 related spans (T29, T34, I19,
  V16, V20).
- **Q38.** When an owned temporary is abandoned under E31 with one
  or more pending `Result` obligations, the checker reports one
  `RESULT.0001` for that abandonment at the expression that
  produced the temporary, retaining independent errors under D6
  (D2, O36, Q2, Q6).
- **Q6.** An occurrence points at the offending expression, token, attribute,
  declaration or plan field as applicable, a conflicting loan points at the new
  access with O33's surviving use attached, and a rule violation points at the
  violating fact or subject with the policy declaration recorded separately
  under P20.
- **Q31.** The primary span of `NAME.0014` is the import declaration, from the
  `import` keyword through its semicolon, and its related span is the first
  resolved use of that import inside a `@test` function on any declared target,
  in the order of logical path and start offset.
- **Q7.** RULE.0001 carries the actual package-qualified rule ID, conflicting
  fact or edge of P20, exemption status and J31/J32 witness, with one
  occurrence per distinct unexempted witness in its target and configuration;
  its `witness` is the full witness ID of J32, the assumptions included where
  J32 adds them, and for an edge with several sites its primary span is the
  first site in the order of logical path and start offset, the other sites
  being related spans.
- **Q8.** RULE.0002 and RULE.0006 carry their rule ID and missing evidence or
  fixture ID and outcome respectively, RULE.0007 carries the rule ID with no
  invented subject, and RULE.0003 carries both digests without inventing a rule
  ID.
- **Q9.** At the parent of a failed rule fixture P16 produces RULE.0006 and
  links the fixture's own actual diagnoses or harness failure as evidence,
  preserving their identities without inserting them again as independent
  errors of the parent's source.
- **Q10.** Diagnostic families use the domain table's order and D7's
  within-family sort, with non-witness RULE diagnoses first in D7 order and
  RULE.0001 violations in P9 order.
- **Q29.** A mismatch is prioritized in the verification presentation under P19
  without suppressing independent rule failures, while absent baseline alone
  yields no error under P22.
- **Q11.** Every report occurrence carries its listed code in both renderings,
  retaining C14's static/measured/unknown distinction for cost items and F14's
  reason for a residual check whenever those contracts apply.
- **Q12.** A report cannot itself block semantic success or change severity,
  and a project rule that forbids the corresponding fact emits its own
  RULE.0001 with its own rule ID (D5).
- **Q13.** Query rows, successful fixture outcomes, expected traps, typed `Err`
  or `None` values, exempted witnesses and ordinary envelope fields have no
  diagnostic merely because they exist; an occurrence of the `TEST`, `TOOL` or
  `BENCH` domain that states a result is emitted once, by the command whose
  outcome it is, linked from its evidence record (V30), and never inside a
  `check` result.
- **Q30.** A passing test item that lacks its entry evidence is never a pass:
  it is a failed item with `TEST.0006` when a trap was expected and with
  `TEST.0010` otherwise; a skipped or unavailable item alone is `TEST.0009` and
  the outcome `incomplete` ([chapter 16](16-result-schemas.md)).
- **Q14.** Missing optional measurement or query evidence retains its
  X19/D20–D21/C21/I23 reason, while a missing prerequisite of the requested
  operation retains its X14 exit classification and a compiler-generated IR
  failure retains its D22 fingerprint.
- **Q15.** Advice under D17 attaches to the diagnosed occurrence and a withheld
  or inapplicable D9/D10 fix adds no second language error.

## Fixture expectations

- **Q16.** J25 compares the multiset of expected and actual error occurrences
  only after the fixture check completes, using the specified target, code,
  rule ID where applicable and the J28 primary-location constraints.
- **Q17.** Choose the fixture representation from the actual primary: a
  markable file uses its marker and a JSON or genuinely absent primary uses the
  J25 object, with any available JSON span retained in the actual D2
  occurrence; a primary span in bytes that a marker cannot quote without
  repeating the error (`LEX.0001` to `LEX.0004`) uses the `spanless` object and
  keeps its span in the actual occurrence.
- **Q18.** A marker includes `rule=` exactly when its occurrence carries a rule
  ID, and a `spanless` entry has the same rule/target requirements without
  becoming a wildcard for arbitrary source spans.
- **Q19.** An expected code unknown or retired in the selected registry, a
  report or N-class code used as an expected error, a locator for the wrong
  primary kind, or an invalid target qualifier is an invalid fixture
  expectation (FIXTURE.0001).
- **Q20.** A missing pin, stage/resource failure, invalid negative-fixture
  expectations (J25 to J30, Q19), interrupted check or run of an unexpected
  executable cannot satisfy a negative source fixture, even if its envelope
  contains an expected-looking diagnostic.
- **Q21.** Fixture eligibility does not grant an isolated plan access to a
  prohibited J22 key, and an error validating the enclosing fixture declaration
  cannot be counted as evidence produced by its inner check.

## Publication and retirement

```
Registry = { version, toolchain_identity, ordered_domains, entries }
Entry = { code, severity, status, meaning, trigger, rule_refs, fixture_class,
          example_triggered, example_clear, introduced_in, retired_in?, successors[] }
Example = { inputs, command, target_if_needed, highlighted_primary_or_reason, expected_observation }
status = active | retired
```

- **Q22.** Each published entry belongs to exactly one domain, its code has
  four decimal digits after the domain and dot, and its immutable trigger and
  severity are reserved for that code in every subsequent registry.
- **Q23.** A changed trigger or severity receives a fresh code, and retirement
  retains the old entry, examples, retirement version and zero or more explicit
  successors without redirecting an old occurrence to a new meaning.
- **Q24.** The pinned offline registry supplies D14's minimal triggering and
  clearing examples for each entry, using report-present/report-absent examples
  for reports and controlled invocation or fault fixtures for tool errors
  rather than passing them off as source failures.
- **Q25.** `explain CODE` returns that pinned entry, including retirement state
  and successor codes when applicable, and `explain OCCURRENCE` additionally
  returns the evidence attached under the occurrence's original identity.
- **Q26.** A release check verifies unique codes, valid rule and successor
  references, domain order, and that the paired registry examples trigger or
  clear their own code on the specified observation.
- **Q27.** A consumer encountering an unrecognized code preserves its spelling,
  severity, outcome and evidence, and never infers success solely from failing
  to recognize the code.
