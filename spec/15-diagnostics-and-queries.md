# 15. Diagnostics and queries

This chapter specifies diagnostics, mechanical fixes, their rendering, and
queries.

## Codes and occurrences

- **D1.** A built-in code has the form `DOMAIN.NNNN` with an immutable
  documented meaning and is never reused after retirement; the offline registry
  keeps retired codes and their successors, and [chapter
  17](17-diagnostic-registry.md) is registry 1.0.
- **D2.** An occurrence records code, severity, plan, target and configuration,
  source snapshot, message, a primary span or the reason it is absent, related
  spans each labelled with a role, typed facts, an ordered witness, the rule ID
  if one applies, advice and fixes.
- **D3.** A span is a logical file (G25) plus half-open original byte offsets;
  a display may add one-based lines and columns, which never replace byte
  coordinates in an edit.
- **D4.** Every advice or fix declares its cost impact as unchanged, changed
  (naming the affected resource) or unknown, and never turns an estimate into
  measured evidence.
- **D5.** Severity is `error` or `report`; a completed semantic check succeeds
  exactly when it has no error; a project rule produces its own error under its
  own rule ID, and nothing else promotes a report to an error.

## Cascades, order, limits

- **D6.** A failed premise is marked unknown, and a message whose only evidence
  is a failed premise is suppressed; independent errors are kept, and related
  evidence links to its root.
  A constant value established by successful I19 evaluation remains available
  to references on that target despite a check error in an I2-skipped part of
  its initializer if establishing the value did not depend on the failed
  premise.
- **D7.** Diagnostic families are grouped in the fixed registry order of
  [chapter 17](17-diagnostic-registry.md) and sorted within a family by target,
  primary path, offset, code and stable witness ID (J32); policy violations
  follow P9.
- **D8.** A display limit applies only after full evaluation; the result states
  total, shown and omitted counts and a reference for retrieving the omitted
  items; interrupted analysis is reported separately as incomplete coverage.

## Fixes

- **D9.** A mechanical fix is a set of non-overlapping replacements with the
  original file digests and byte ranges; it applies atomically and only to
  matching snapshots, and a preview recheck must show that it removes the cited
  cause without a new error in the checked plan; the verified preview records
  the plan and target coverage it checked, and a stale snapshot invalidates the
  fix before it is applied.
- **D10.** A mechanical fix is offered only when exactly one rewrite expressly
  specified for the cited diagnostic applies, all its stated source and
  coverage conditions hold, bindings of retained references outside the change
  keep their denotations, D9's preview succeeds and cost is unchanged, while
  every other repair is advice and no fix is applied automatically.

## Text rendering

- **D11.** The text of X17 begins with `result MAJOR.MINOR COMMAND OUTCOME`;
  each following record is a tag followed by tab-separated `key=JSON-value`
  fields on one physical line, with control characters escaped, unique ASCII
  keys and a fixed field order per tag, which [chapter
  16](16-result-schemas.md) gives.
- **D12.** The text ends with an `end` record that carries evidence
  completeness and counts; a field shared with the JSON decodes to the
  identical value; a compact span is `[path, start, end]` against the result
  snapshot.
- **D13.** A primary span is also rendered as `at`, the logical path (G25) with
  a one-based line and a one-based column counted in Unicode scalars, a tab
  counting as one; an occurrence without a span omits `at` and gives its D2
  reason; byte offsets stay authoritative.

## Lookup

- **D14.** `explain CODE` reads the pinned offline registry and returns the
  meaning, the trigger, a minimal failing and a minimal passing example, and
  the relevant specification rules; `explain OCCURRENCE` adds the recorded
  evidence under its original identity.
- **D15.** `guide` shows the short language guide shipped with and matched to
  the toolchain version; each release publishes an upper bound on the guide's
  size in a reproducible unit (total UTF-8 bytes of the canonical text across
  all sections), and a conformance test enforces it.
- **D16.** `query std` takes a qualified name and returns declarations,
  signatures, contracts, documentation and examples from the pinned standard
  library, offline.
- **D17.** Wrong-analogy advice for habits such as `x.len()`, `&x`, `let mut`
  or a missing `move` requires an unambiguous recognized context, a tested
  counterexample that prevents a misleading suggestion, an existing semantic or
  syntax code to attach to, and a recorded instance of that analogy in a trial
  in which a fresh agent uses Pert; until then the ordinary syntax and semantic
  diagnostics apply.

## Queries

- **D18.** Each `query` takes a resolved plan, target and configuration and
  rejects stale or ambiguous selectors, using an exact ID under D23 or a
  logical path with source digest and UTF-8 byte offset subject to the
  kind-specific forms below.

| Kind | Selector |
|---|---|
| `test-ids` | No selector, enumerates the plan (X29) |
| `std` | Qualified name only (D16) |
| `trusted-sites` | ID or position under D24 |
| `symbol-at`, `callee-at`, `type-at` | Source position only |
| `ir`, `asm` | Exact function ID (C15, D23) |
| `trap-witness` | ID only (D25–D27) |
| `noalloc-witness` | ID or position (D28) |

- **D23.** A module ID is its S19 module path, a module-level declaration ID is
  that path followed by `::` and the declared name as in X2, the ID of a field
  or variant is its containing type's declaration ID followed by `.` and the
  member name, and a function identity in C15 is its declaration ID,
  independent of line, source digest, lexical alias or build.
- **D19.** The query kinds are exactly `symbol-at`, `definition`, `references`,
  `callers`, `type-at`, `callee-at`, `view-loans`, `releases`, `trusted-sites`,
  `test-ids`, `facts`, `noalloc-witness`, `trap-witness`,
  `parameter-authority`, `std`, `ir` and `asm`.
- **D24.** A bare ID selector for `trusted-sites` denotes either the
  declaration with exactly that D23 ID or the subtree of modules whose D23
  IDs equal it or start with it followed by `::`, and the query rejects the
  selector with `TOOL.0003` if it matches more than one declaration or
  matches both a declaration and a nonempty module subtree, while a
  source-position selector that resolves to one declaration selects that
  declaration directly (D18, V4).
- **D25.** The singleton `trap-witness` takes exactly one ID of the form
  `dpath` in chapter 11 and rejects a missing, malformed or position selector
  with `TOOL.0001` and an ambiguous selection with `TOOL.0003`
  (`invalid_invocation`, exit 2).
- **D26.** Subject to the earlier outcomes of V4, `trap-witness` searches
  ordinary-view Pert function definitions in every resolved package regardless
  of visibility and gives `absent` (exit 1) on a complete lookup with no such
  definition, including an ID naming only a module, non-function, `extern`
  declaration or X1 test (D23, X29).
- **D27.** With the same V4 precedence `trap-witness` gives `unavailable` (exit
  2) if checking did not reach the selected target or cannot establish the
  definition or its analyzed body, and otherwise gives `answered` (exit 0) with
  one V32 row even for `unknown` or errors confined to other definitions.
- **D28.** For a D18 ID or position the singleton `noalloc-witness` searches
  the same ordinary view for a function definition or foreign declaration and
  gives `absent` on complete lookup without one, `answered` with one V34 row
  for a computed C9 status including `unknown`, and `unavailable` if lookup or
  analysis cannot complete (D21, V4).
- **D29.** For a function selected under D18 the collection
  `parameter-authority` returns its P11 `Param` rows in index order with every
  A5 authority in A1 order and the P14 flag, preserving incompleteness under
  P24 and V24.
- **F5.** The query kind `references` returns every reference to a declaration
  — function, type, variant, field or constant — and each row carries its role:
  call, construction, pattern, comparison, type use, `read`, `write` or
  `read_write`; a named function in direct callee position is a call; the final
  field of the destination of a simple assignment is `write`, and that of a
  compound assignment or of a place lent with `write` is `read_write`; a field
  selected directly as a comparison operand is a comparison, a field label in a
  construction is a construction, and every other selection of a field,
  constant or function value is `read`.
- **D20.** A query response uses the standard envelope and typed rows with
  identities, spans, evidence scope and explicit completeness; direct callers
  exclude unproven indirect edges and report that uncertainty separately.
- **D21.** An exact singleton lookup distinguishes found, absent and
  unavailable (the outcomes `answered`, `absent` and `unavailable`, [chapter
  16](16-result-schemas.md)); a complete collection may be empty; a fact from
  an ill-typed region carries its uncertainty.

## Tool failures

- **D22.** An internal failure exits with status 3 (X14) and reports the stage,
  an opaque nonempty fingerprint that within one reporting tool build is the
  same for repeated failures of the same internal check or failure class in
  that stage and differs between the classes the tool distinguishes, the tool
  and input identities, target, effective flags and a replay invocation when
  known, with incomplete partial results labelled and no silent source upload
  on replay.
