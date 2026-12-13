# 11. Build plan, lock file and fixtures

This chapter gives the schemas of the build plan and the lock file, and the
form of fixtures and exemptions.

## Notation

`{ "k": T }` is a JSON object, `[T]` an array, `{ K: T }` an object with
arbitrary keys of form `K`. After each key: `required`, or its default.

```
version   := DIGITS "." DIGITS                      e.g. "1.0"
ident     := identifier of S2
name      := [a-z][a-z0-9_-]*
mpath     := ident ("::" ident)*                    module path (S19)
dpath     := mpath "::" ident                       declaration path
path      := component ("/" component)*             relative, constraints of G25
dep-path  := ("../")* path
target-id := one of the three IDs of G1
dotted    := DIGITS ("." DIGITS)*
digest    := "sha256:" 64 lowercase hex digits      (X28)
code      := DOMAIN "." 4 DIGITS                    (D1)
int       := JSON number token of form [1-9][0-9]* with value at most 2147483647
u64       := decimal text of 0 to 18446744073709551615, no leading zero
```

## `build.plan.json`

```
plan := {
  "schema":           version                      required
  "package":          ident                        required
  "source_root":      path                         "src"
  "products":         [product]                    []
  "targets":          [target]                     required, 1 or more
  "dependencies":     { ident: { "path": dep-path } }   {}
  "toolchain":        name                         required
  "bindings":         [path]                       []
  "policy":           [path]                       []
  "fixtures":         { ident: rule-fixture }      {}
  "compile_fixtures": [compile-fixture]            []
  "tests":            tests                        {}
  "benchmarks":       [benchmark]                  []
}
product  := { "kind": "executable" | "static_library",
              "name": name, "entry": mpath }       all required
target   := { "id": target-id                      required
              "min_os": dotted                     floor of J7
              "min_libc": dotted                   Linux only, floor of J7
              "features": [name] }                 []
rule-fixture    := { "pass": path, "fail": path, "witness": anchor }  required
compile-fixture := { "path": path                  required
                     "spanless": [spanless] }      []
spanless := { "code": code                         required
              "rule": ident, "target": target-id } both optional
tests    := { "max_parallel": int                  1
              "deadline_ms": int                   10000
              "deadlines": { ID: int }             {}
              "inputs": [path] }                   []
benchmark := { "id": name, "function": dpath, "fixture": path,
               "fixture_digest": digest, "checksum": u64,
               "unit": name, "units": int          all seven required
               "warmup": int                       10
               "samples": int                      100
               "batch": int                        1
               "margin": NUMBER }                  absent (C28)
```

- **J1.** The plan and the lock are UTF-8 JSON (RFC 8259) without a byte-order
  mark whose top-level value is an object; a duplicate key at any depth, a key
  the schema does not name, a value of another type and `null` are errors, in
  the lock as in the plan (G4).
- **J2.** `"schema": "1.0"` names the schema of this document; a toolchain
  rejects a major it does not implement, and a minor above the one it
  implements, before it reads another key.
- **J3.** A `path` is relative to the directory of its plan and names an
  existing file or directory with exactly that spelling; only a `dep-path` may
  leave that directory; a path listed twice in one array is an error.
- **J40.** In resolving a required non-pinned input of a validated
  plan under J3, the absence of an exact-spelling directory entry is
  `PLAN.0022` even if another spelling would match on the host, and
  an exact entry that violates an applicable path constraint is
  `PLAN.0008`, with either resolution failure yielding
  `missing_prerequisite` unless a more specific input rule applies
  (G25, J21, J38, Q2, V4).
- **J4.** `package` is the package's local name (S20), and each key of
  `dependencies` is the local name of the package whose plan lies at `path` and
  equals that plan's `package`; over the resolved plan one name denotes one
  directory and conversely, and a dependency cycle is an error (G7).

  A dependency edge that reaches an exact directory with a validated
  plan declaring the edge's name provides that package claim for the J4
  identity diagnostic when the edge is reached from the root through
  edges meeting the same conditions, including through a package whose
  identity is disputed. When two such claims associate one name with
  different directories, the diagnostic identifies the conflicting
  claims. Diagnostic reach alone does not establish a J16 supplier.
- **J44.** For any two distinct packages in the resolved dependency graph,
  neither package directory may equal or lie below the other's source root or a
  fixture directory listed by the other, and neither source root may overlap
  the other's source root or any fixture directory listed by the other, with
  `PLAN.0008` and `invalid_invocation` for a violation after resolving
  directory identities and comparing listed fixture paths relative to their
  declaring packages without opening their contents (J3, J4, J21).
- **J47.** The exact names `target` and `thread` are forbidden as the `package`
  value and as keys of `dependencies` (S21, B3), with `PLAN.0005` at the
  offending value or key.
- **J5.** Validate the whole dependency plan under J1 and J2 but use only
  `schema`, `package`, `source_root`, `dependencies`, `bindings` and its
  targets, plus declared fixture paths solely for J44, with the root targets,
  floors, features and toolchain governing every package and an error for a
  dependency missing a root target, requiring a higher floor or naming a
  feature the root target does not enable.
- **J42.** Fields ignored under J5 receive only J1 and J2 validation, with no
  loading of dependency policy or fixture files, evaluation of their rules,
  execution of their fixtures or enforcement of J10 on those fields.
- **J6.** Product names are unique in a plan; the `entry` of an `executable` is
  a module of the plan's own package that declares `fn main` (S32); a
  `static_library` holds the `@export` functions of its entry module and
  everything they reach.
- **J43.** A product's entry module must belong to the root package
  (`PLAN.0014`), and a dependency's `@export` declaration has `exported`
  true under P11 and is checked under C8 when annotated with `@noalloc`
  regardless of reachability, with its A18 external definition contributed
  to the product if and only if the declaration belongs to the least set
  of function declarations, computed per product and target and used in
  both `debug` and `release`, that contains the entry module's `fn main`
  for an `executable` (J6, S32) or every `@export` function of the entry
  module for a `static_library` (J6) and, when following all paths from the
  entry of every member body in the target's pre-optimization I7 typed IR,
  omitting exactly the successors excluded by G10 or left unselected by
  successful I19 evaluation or I2 short-circuiting under G30 (C33),
  includes each reached direct call's resolved callee, each named
  function whose T25 value is formed by a reached operation, and each H1
  named worker dispatched by a reached operation after successful
  reservation and argument evaluation (H2),
  and duplicate external definitions of the same name in one link are
  reported as `ABI.0005` (A18).
- **J7.** The default `min_os` is `13.0` on `aarch64-apple-darwin`, `5.15` on
  `x86_64-unknown-linux-gnu` and `10.0.19041` on `x86_64-pc-windows-msvc`;
  `min_libc` exists only on the Linux target and defaults to `2.35`; a value
  below its default is an error, dotted versions being compared component by
  component as integers with a missing component read as zero; the floors keep
  the provisional status of G2.
- **J8.** Each `features` entry is a CPU feature that the pinned target
  descriptor lists beyond the baseline of G24; an unknown or repeated name is
  an error.
- **J9.** `toolchain` is a key of `toolchains` in the lock (B12); `bindings`
  lists the package binding files of G11.
- **J10.** The keys of `fixtures` are exactly the rule IDs that the listed
  policy files declare, written without the package qualifier; a rule without
  an entry and an entry without a rule are errors (P16); a plan is free of this
  requirement only while it is checked as a fixture through its owner's
  `fixtures` or `compile_fixtures` mapping.
- **J11.** `max_parallel` bounds the concurrently running test processes (X11);
  the deadline of a test or fixture is `deadlines[ID]` when present and
  `deadline_ms` otherwise, in milliseconds of monotonic time; a key that is no
  discovered test ID (X2) or fixture ID (J21) is an error.
- **J12.** `tests.inputs` lists declared data files, each entering the resolved
  plan by logical path and digest (X3); the list confers no authority by
  itself; a `FilesRead` grant supplied to a test opens no file outside this
  list; [chapter 09](09-intrinsics-and-attributes.md) gives `FilesRead` no
  standard operation yet (K21).
- **J13.** `benchmarks[].id` is unique; `function` names a `@bench` function of
  the plan's own package (C18); `fixture_digest` equals the digest of the file
  `fixture`, and a difference is an invalid protocol (C25); `checksum` is the
  expected return value; one call of the function processes `units` workload
  units of the kind `unit`.
- **J14.** `warmup` is the number of unmeasured calls per arm, `samples`
  the number of measured samples and `batch` the calls per sample (C20,
  C21), and a `margin` supplied by the plan must be a JSON number whose
  decimal value rounded to IEEE 754 binary64 to nearest with ties to
  even (T3) is finite and greater than zero, with that rounded value
  supplying the `m` of C28 exclusively from the plan.

## `build.lock.json`

```
lock := {
  "schema":       version                                     required
  "toolchains":   { name: { "version": TEXT,
                            "components": { name: digest } } }  required
  "targets":      { target-id: { "descriptor": digest } }     required
  "dependencies": { ident: { "path": dep-path, "digest": digest } }   {}
  "bindings":     { path: digest }                            {}
}
```

- **J15.** Only the `build.lock.json` beside the root plan is read; the lock of
  a dependency or of a fixture is never read.

  Ordinary `pert plan` acquires the exact `build.lock.json` entry
  beside the root plan as a regular file, reporting `PLAN.0022`
  for no exact entry and `PLAN.0008` for an exact symbolic link or
  other non-regular entry, both with `missing_prerequisite` (V4).

  Pin verification (J17, J41) reports `PLAN.0020` and
  `missing_prerequisite` for an absent root lock.

  Ordinary `plan` validates the root lock document under J1–J2,
  checks its established entry inventory under J9, J16 and J46 and
  the required `compiler` component key under J18, checks the
  written forms in J16, and uses the acquired lock bytes for V6
  and V23 without looking up dependency paths from the lock,
  comparing installed component names with locked names, or
  recomputing and comparing pins under J17.

- **J16.** A reachable non-root package supplies a dependency key when its
  exact directory and validated `build.plan.json` establish its
  matching name and directory under J4, even if acquisition of its
  source root, sources or binding files later fails.

  For this rule, include the validated root's name and exact directory
  among the established J4 identity claims. A route from the root is
  independent of a disputed identity when the name and directory of
  each package after the initial root and before the endpoint identify
  each other uniquely among those claims.

  For lock inventory under this rule, a non-root package establishes
  the matching name and directory in the opening paragraph and is
  resolved and reachable for the supplier table if and only if an
  established J4 claim identifies its exact directory, the validated
  `build.plan.json` in that directory declares the incoming dependency
  key as its package name, that name differs from the root's, the claim
  has a route independent of a disputed identity, and its name and
  directory identify each other uniquely among the non-root claims
  with such routes whose names differ from the root's. No package
  supplies a dependency key under the root name. Only the validated
  root plan can supply a binding key under that name.

  Apply the required and surplus tests separately to each key. A route
  with a conclusively barred prefix and an endpoint conclusively
  excluded by the supplier conditions are ruled out for the key.
  A key with no established supplier remains unresolved while a
  route can still establish a legal supplier of that key.

  Each lock key is required when a legal supplier in the table below
  establishes it and is surplus when every possible legal supplier
  of that kind and key has been ruled out.

  | Kind and key | Legal supplier |
  |---|---|
  | `toolchains[NAME]` | The validated root plan, solely for its selected toolchain name (J9). |
  | `targets[ID]` | The validated root plan, solely for its declared target IDs. |
  | `dependencies[NAME]` | A resolved reachable non-root package with that name. An unread reachable plan can hide a declaration for a name other than the root's. An unresolved named edge can still become a supplier once its package identity is known. |
  | `bindings[PKG/PATH]` | The validated root or the resolved reachable package named `PKG`, solely for a binding it declares at the exact logical path (J9, G25). |

  A lock row provides no plan edge or package identity. A dependency row's
  `path` is relative to the root plan directory.

  On reading a lock, validate dependency row paths against `dep-path`
  and binding keys against the G25 logical path form, reporting
  `PLAN.0008` and `invalid_invocation` for invalid written paths.

  A successful lock-path lookup that identifies a different directory
  from the J4 package is inconsistent under J46, irrespective of
  file contents or path spelling.
- **J17.** Before any other stage `check`, `build`, `run`, `test` and `bench`
  recompute every pinned digest from local inputs; a digest that differs or an
  input that is absent is a missing prerequisite: it prevents every stage that
  depends on it and the command exits with status 2 (X14), while the checks of
  unaffected targets and the unavailable stages are recorded separately (G13,
  G14); none of these commands writes the lock (G6).
- **J41.** After argument validation every `query` including `std` and
  `test-ids` verifies the root lock as `check` does under J15–J17, even with no
  dependencies, and applies the same V4 failure outcomes before selector lookup
  without fetching inputs or rewriting the lock.
- **J38.** For a package binding path with a valid written form (J3,
  G25), pin verification (J17) and lock creation (J36) resolve each
  component below the package directory by exact directory-entry
  spelling, report `PLAN.0020` when such an entry is absent and
  `PLAN.0008` when the exact entry is a symbolic link, an intermediate
  entry other than a directory, or a final entry other than a regular
  file, and treat either kind of filesystem resolution failure as a
  missing prerequisite (V4).

  In a single pin verification for one target and configuration, report
  separate acquisition occurrences for failed exact lookups under this
  provision of established required binding paths that seek distinct
  terminal entries, even when the lookups fail at the same component.
- **J45.** For pin verification and lock creation (J17, J36, J41) a dependency
  directory, its `build.plan.json` and its source root are pin inputs, with
  `PLAN.0020` for an absent exact entry, `PLAN.0008` for a symbolic link or an
  entry of the wrong kind, and `missing_prerequisite` for either resolution
  failure.

  In a single pin verification for a target and configuration, report
  one occurrence for an acquisition failure shared by the dependency's
  `build.plan.json` and a binding to that same exact terminal input
  when both input roles have been established. The occurrence uses the
  applicable acquisition code under J38 and J45. This rule adds no
  acquisition or reread requirement.

  Identify the failed input and both established roles in its
  occurrence. Retain representable declaration or lock-entry evidence
  for each role, with a role label on each related span (D2, D3, V14).

  For pin verification only (J17, J41), resolve the valid written
  path of each established required dependency row from the root
  plan directory, taking each leading `../` as one actual parent
  step and looking up each remaining directory component by exact
  entry spelling without following symbolic links.

  In this lookup a required parent that cannot be reached, including
  a parent step beyond the filesystem root, or an absent exact entry
  gives `PLAN.0020`, while a symbolic link or exact wrong-kind entry
  gives `PLAN.0008`, with `missing_prerequisite` for either failure
  (J45, V4).
- **J46.** An established missing, extra or inconsistent lock entry under
  J16, or the absence of `compiler` from the selected toolchain
  entry's present `components` object under J18, gives `PLAN.0018`
  and `invalid_invocation`.

  A changed set of `.pert` files in a readable source tree with a matching
  lock entry is checked by recomputing the J19 digest (`PLAN.0021` on mismatch).
- **J18.** The selected toolchain entry's `components` object maps component
  names to their tree digests (J20) and contains a `compiler` entry,
  and its `version` is informational and never selects or accepts
  a component (B12).
- **J37.** The locally selected toolchain root is `$PERT_TOOLCHAIN_ROOT` when
  set to a nonempty value, otherwise `$HOME/.pert/toolchains/<name>`, where
  `<name>` is the plan's toolchain name.

  At that root, `components.json` is a UTF-8 JSON object mapping
  unique component names of the lock schema to their directories
  in the chapter 11 `path` form relative to that root.

  When an installed manifest is needed, failure to decode its
  contents as that object gives `PLAN.0025`, and absence of
  `compiler` from a successfully decoded object gives
  `PLAN.0019`, both with `missing_prerequisite` (V4).

  Only pin verification (J17, J41) compares the component-name set
  of a valid installed manifest with that of a structurally valid
  lock, reporting `PLAN.0019` and `missing_prerequisite` if they differ.

  J17 compares local tree digests with their locked counterparts,
  and J36 uses the installed manifest's names and directories to
  compute the tree digests and write the new lock.
- **J19.** `descriptor` is the tree digest of `targets/<id>/` in the pinned
  toolchain (G12); a dependency's `digest` is the tree digest over its
  `build.plan.json`, every `.pert` file under its source root and its binding
  files.

## Digests

- **J20.** The digest of a file is the SHA-256 of its bytes; a tree digest is
  the SHA-256 of the lines `file DIGEST PATH`, each ended by LF and sorted
  bytewise, one per file of the tree, where `PATH` is the logical path (G25) of
  a package file and otherwise the `/`-separated path relative to the tree's
  root (X28, and the fixture digest of P18).

## Fixtures

- **J21.** A fixture is a directory of its owning package, outside that
  package's source root, that holds a `build.plan.json` (the fixture plan) and
  its sources; its fixture ID is the logical path (G25) of the directory, such
  as `app/fixtures/layers/fail`; a file of a fixture, its fixture plan and
  sources included, is a file of the owning package, and its logical path
  (G25) is relative to the directory of the owning package's plan, such as
  `app/fixtures/layers/fail/build.plan.json`; a directory listed twice in
  `fixtures` and `compile_fixtures` together is an error.
- **J22.** A fixture plan has no `dependencies`, `bindings`, `products`,
  `fixtures`, `compile_fixtures`, `tests` or `benchmarks`; its `toolchain`
  equals the owner's and each of its targets is a target of the owner; it
  inherits the owner's pinned toolchain, target settings and bindings and
  resolves against the owner's lock, whose entry set is validated against the
  owner's plan alone (J16); nothing under a fixture directory is a module, a
  test or a policy file of the owner.
- **J23.** The fixture plan of a rule fixture has the owner's `package` and no
  `policy`; during the fixture check, the checker evaluates the owner's listed
  policy files on the fixture's facts for the one rule under test and the
  selectors it uses, without exemptions, and evaluates no other rule; an error
  whose primary span would lie in the owner's policy file, such as a
  zero-subject error (P7) or an indeterminate rule (P22), is expected in a
  compile fixture with its own policy instead.
- **J24.** A `pass` fixture passes exactly when, on every target of the fixture
  plan, checking completes without an error and the rule under test is
  satisfied with at least one certain member (P16, P25).
- **J25.** A negative fixture — the `fail` fixture of a rule, or a
  `compile_fixtures` entry — expects at least one error, and passes exactly
  when, on every target of the fixture plan, checking completes and the
  multiset of its error occurrences, each taken as code, rule ID where one
  applies and primary span, equals the multiset that its markers and its
  `spanless` entries expect (X8), a marker with `..` constraining only the
  start of the span and that it ends beyond the marked line (J28); a `spanless`
  entry expects one error that has no primary span, or whose primary span lies
  in a JSON file or in bytes that a marker cannot quote (Q17), and gives its
  code, its rule ID where one applies and optionally one target, with the
  meanings of J29; reports are not compared, and no fixture code is executed.
- **J39.** If source acquisition for an attempted rule fixture fails
  with `PLAN.0022` after validation of its plan and source root
  (J21–J23), every affected item has `entered: true`, outcome
  `unavailable` and reason `missing_prerequisite` and keeps that
  occurrence among its own diagnostics (V20), and the result has
  `end.complete: false`, with neither a J24 or J25 verdict nor a
  `RULE.0006` occurrence for that item (Q9, V4).

Marker syntax, in a `.pert` file or a policy file of a negative fixture:

```
marker  := "//~" SP code { SP field } SP locator
field   := "rule=" ident | "target=" target-id | "as=" anchor
locator := quoted [ "#" N ] [ ".." ]
         | "^" quoted [ "#" N ]
         | quoted [ "#" N ] "^"
quoted  := '"' { CHAR except '"' and '\' | '\"' | '\\' } '"'
anchor  := [a-z][a-z0-9_]*
```

- **J26.** A marker is a comment (S6) in a `.pert` file or in a policy file of
  the fixture, preceded on its line only by spaces or tabs and followed by
  nothing; it expects one error on the marked line, the nearest earlier line of
  the file that is not itself a marker; a comment that starts with `//~` and
  does not match the grammar is a fixture error.
- **J27.** `quoted` denotes its `N`-th occurrence in the marked line, counted
  from 1 over non-overlapping matches from the left; its decoded text is not
  empty and `N` is a positive decimal integer; without `#N` the text must occur
  exactly once; no occurrence or an ambiguous one is a fixture error; the
  quoted text and the marked line are compared token by token under [chapter
  02](02-grammar.md), or under Y25 in a policy file, when both tokenize and the
  occurrence begins and ends at token boundaries, and byte by byte otherwise;
  tokens match by kind and exact spelling, and a quoted text that holds no
  token is compared byte by byte.
- **J28.** The expected primary span is the occurrence itself; with `..` it
  starts at the occurrence and must end beyond the marked line, at an offset
  that is not compared; with a leading `^` it is the empty span before the
  occurrence, and with a trailing `^` the empty span after it.
- **J29.** `rule=` gives the rule ID without the package qualifier and is
  required exactly when the expected occurrence carries a rule ID, a
  zero-subject error (P7) and an indeterminate rule (P22) included; `target=`
  restricts the expectation to one target of the fixture plan, and without it
  the error is expected on every target; each field appears at most once.
- **J30.** `as=NAME` labels the violation a marker expects; the `witness` of a
  `fixtures` entry equals the label of exactly one marker of its `fail`
  fixture, and that marker's `rule=` is the rule under test; a `fail` fixture
  whose labelled violation does not occur fails, whatever else it reports.

## Exemption site

`exempt RULE at SITE because STRING;` (P17), with

```
SITE := "import" mpath "->" mpath
      | "call" dpath "->" ( dpath | "unknown" )
      | "param" dpath INDEX
      | "trust" dpath kind [ authority ]
      | "contract" dpath
      | "decl" dpath
      | "module" mpath
kind := "trusted_fn" | "unchecked_op" | "foreign_call"
authority := "{" [ ident { "," ident } ] "}"     kinds of A1, in that order
INDEX := a decimal integer from 0   (P11)
```

- **J31.** A violation has one witness per distinct edge (J33) with a row that
  makes at least one top-level conjunct `not exists(edge, p)` of the rule's
  predicate false; a false conjunct that no row explains has the subject as its
  witness; each witness is one violation (P9, P20); the zero-subject error of
  P7 has no witness and is an occurrence of the rule itself.
- **J32.** A `SITE` names a witness by the fields that its rows share: `import
  OWNER -> TO`, `call OWNER -> TO`, `param OWNER INDEX` with `Param.index`,
  `trust OWNER KIND` with an optional authority set, `contract OWNER`, or the
  subject as `decl` or `module`; the canonical `SITE` text, single spaces
  between its parts, is the stable witness ID of P9 and D7; two edges share
  that text only when they are `trust` edges that differ in `assumptions`, and
  the witness ID of each is then the text followed by a space and its
  assumptions as one JSON string, while no exemption can name either (J33).
- **J33.** Rows of one table that agree in every field other than `site` are
  one witness, the edge, which lists every site span, each site counted once
  over all declared targets; an exemption covers the edge; a `trust` `SITE`
  gives the authority set, `{Kind, ...}` in the order of A1, exactly when edges
  of its owner and kind differ in it; edges that differ only in `assumptions`
  cannot be told apart by a `SITE`, and a `SITE` that matches two of them is
  ambiguous (P17); the primary span of the occurrence of an edge is its first
  site in the order of logical path and start offset, and its other sites are
  related spans; the site of an `Import` row is its import declaration, from
  the `import` keyword through its semicolon; the site of a `foreign_call` or
  `unchecked_op` row is its call expression, and the site of a `trusted_fn`
  row is the whole declaration, from its first attribute, otherwise its `pub`
  if present, otherwise the declaration keyword, through its end, with
  documentation excluded.
- **J34.** An exemption is valid only when its `SITE` resolves to one witness
  that, on at least one declared target, violates `RULE`, and `RULE` is
  `exemptible`; a `SITE` that resolves to nothing or to a non-violating row is
  stale, two exemptions of one rule with the same resolved witness are a
  duplicate, and each fails verification (P17).

For an exemption of an edge, changing the locations of its sites does not by
itself make the exemption stale. While the exemption still resolves under
J34, a further identical site is covered by it and appears among its spans
(V12).

## What P18 takes from the plan

- **J35.** The "listed policy files" of P18 are the `policy` entries of the
  plan being checked, never those of a dependency or of a fixture plan; `RULE`
  is `package`, `::` and a key of `fixtures`; `ANCHOR` is the `witness` text;
  the input paths of a rule fixture are its `build.plan.json`, the `.pert`
  files under its source root, and the inherited inputs it is checked with: the
  owner's `build.lock.json`, listed policy files and binding files;
  `compile_fixtures` do not enter the identity.
- **J36.** `pert plan --write-lock` writes `build.lock.json` from the resolved
  inputs, and no other command writes it.

  For each resolved dependency, derive candidate root-relative
  spellings from all successful lookups of reachable plan edges to
  that dependency by removing the longest common prefix of the exact
  root and dependency directory entry chains that leaves a nonempty
  dependency suffix, then emitting one `../` for each remaining root
  component followed by that exact dependency suffix, and write the
  bytewise first of the valid candidates.

  Creation derives a fresh lock from the resolved inputs and J37
  manifest without reading or validating previous lock contents,
  and the resulting view uses the bytes just written (V6, V23).

## Example (informative)

Suppose package `app` has target `aarch64-apple-darwin`, a verified lock for
toolchain `stable`, and the entry `{"path":"fixtures/wrong-type"}` in
`compile_fixtures`. The fixture ID is `app/fixtures/wrong-type`. The
following are its two files.

`fixtures/wrong-type/build.plan.json`

```
{
  "schema": "1.0",
  "package": "app",
  "targets": [{"id": "aarch64-apple-darwin"}],
  "toolchain": "stable"
}
```

`fixtures/wrong-type/src/check.pert`

```
const bad_type: usize = false;
//~ TYPE.0001 "false"
```

The marker expects `TYPE.0001` at bytes 24 through 28, the five bytes
spelling `false`. The fixture uses the owning plan's lock and passes when
checking yields exactly the expected error on its target (J22, J25 to J29).
No fixture program is executed.
