# 12. Project rules

This chapter specifies the rules that a project declares about its own code,
the facts they are evaluated over, and their verification.

## Files and grammar

- **P1.** The package plan lists its policy files and fixture mappings by
  root-relative path; all listed files form one package-qualified ID namespace;
  a missing file or a duplicate ID is an error.
- **P2.** A policy file begins with `schema MAJOR.MINOR;`, naming the fact
  schema it is written against; an unsupported or unavailable schema version is
  rejected before any evaluation.
- **P3.** The grammar is `file := schema (selector | rule | exemption)*`;
  `selector := "select" ID "=" relation ["where" pred] ["optional"] ";"`;
  `relation := "Module" | "Decl"`; `rule := "rule" ID ["exemptible"] "every" ID
  "must" pred "because" STRING ["repair" STRING] ";"`.
- **P4.** A predicate admits parentheses, then `not`, `and`, `or` in descending
  precedence, typed field equality and set membership, `under(path)`,
  `in_selector(ID)` and `exists(edge, pred)`; `exists` binds the row of the
  edge, and `under` without a field tests the owning module of the current
  subject.
- **P5.** Declaration IDs, logical module paths and enum constants are typed
  literals; subtree matching includes its root and compares whole
  package-qualified segments; selector references are type-checked and acyclic.
- **P6.** `under(field, path)`, `true` and Boolean fields are typed predicate
  atoms; a declaration path names an ordinary project declaration; a comparison
  with an unknown indirect call target yields unknown except for the equality
  test for `Unknown` in P27.

The predicate grammar uses the notation of [chapter 02](02-grammar.md) and
the policy tokens of Y25; `id` is a policy identifier.

```ebnf
pred     = orPred ;
orPred   = andPred { "or" andPred } ;
andPred  = notPred { "and" notPred } ;
notPred  = "not" notPred | atom ;
atom     = "(" pred ")"
         | "true"
         | "under" "(" [ field "," ] qpath ")"
         | "in_selector" "(" id ")"
         | "exists" "(" edge "," pred ")"
         | field "==" value
         | field "in" "{" list(value) "}"
         | field ;
edge     = "imports" | "params" | "calls" | "contract" | "sites" ;
field    = id ;
value    = qpath ;
qpath    = id { "::" id } ;
```

- **P27.** A predicate follows `pred`: `or` and `and` fold left, `not` binds
  tighter than both, and parentheses group; `field == value` and `field in
  { value, ... }` compare one field with typed literals (P5), the set having
  at least one member and no repeated member; a bare `field` is an atom only
  when the field is Boolean (P6); a field names a column of the current row,
  which is the subject outside `exists` and the edge row inside it (P4);
  `under(qpath)` without a field tests the owning module of the subject even
  inside `exists`; `{`, `}` and `==` are policy punctuation (Y25); on a `Call`
  row, `to == unknown` is true exactly when `Call.to` is `Unknown` (P11).

## Meaning

- **P7.** A rule checks its predicate on every selected subject; zero subjects
  is an error unless the selector is `optional`; an empty, complete edge set
  satisfies a negated `exists`.
- **P8.** Incomplete facts use three-valued logic (P23 to P25); an unknown
  selector predicate yields uncertain membership, which is neither discarded as
  a non-match nor waived by `optional`; a rule stays indeterminate, and blocks
  success, unless it is proven for every possible member.
- **P9.** Evaluation is per selected target and configuration; test
  declarations are facts only in test plans; every violation of every rule is
  kept in the full result, ordered by rule ID, target, subject and stable
  witness ID (J31, J32); a diagnostic occurrence is retrievable by ID in the
  result that holds it (D14, V15), a covered witness is recorded under V12 and
  V17, and a bounded presentation states its exact omission count.
- **P10.** Results track the positive, negative and unknown facts they read,
  and after a fact or rule input changes, give the same result as an evaluation
  with an empty cache on the same inputs (X25).
- **P23.** Predicates use Kleene's strong logic over `true`, `false` and
  `unknown`: `not unknown` is `unknown`; `false and unknown` is `false` and
  `true or unknown` is `true`, in either order; every other combination with
  `unknown` is `unknown`, a comparison that reads an unknown value included,
  except for the equality test for `Unknown` in P27.
- **P24.** `exists(edge, p)` is `true` if `p` is `true` for a known row,
  otherwise `unknown` if `p` is `unknown` for a known row or the edge set is
  incomplete, otherwise `false`; an edge set is incomplete when a possible row
  for the selected target and configuration could come from code that failed
  checking (D21) or from unavailable signature evidence (G13); in particular,
  a declaration fails checking when it contains the primary span of a check
  error (D21), a failed declaration retains its known rows, its edge sets
  and its module's `imports` and `sites` edge sets are incomplete, and its
  allocation status is `unknown` if it is a function, and an unresolved
  import makes its module's `imports` incomplete; an arm that G10 excludes
  for a target contributes no row and no incompleteness for that target.
- **P30.** For P24, `COST.0001`, `COST.0002` and errors from policy and fixture
  evaluation do not themselves mark a declaration as failed or invalidate the
  facts used to derive those errors.
- **P31.** For P23 the P13 enum member `unknown` in a known `Contract.status`
  field compares as a known value, separately from a missing field, an
  unrecognized enum member under P15 or an incomplete edge set under P24.
- **P25.** For a certain member a rule is satisfied, violated or indeterminate
  as its predicate is `true`, `false` or `unknown`; for an uncertain member it
  is satisfied if `true` and otherwise indeterminate; the zero-subject error of
  P7 needs zero members, uncertain ones included, and a selector without
  `optional` that has possible members but no certain one makes its rule
  indeterminate.

## Fact schema 1.0

- **P11.** The schema exposes typed tables per plan, target and configuration:
  `Module(id, path)`; `Decl(id, module, kind, visibility, exported,
  signature?)`; `Param(owner, index, type, authority: Set<Authority>,
  exposes_io: Bool)`; `Import(owner: Module, to: Module, site)`; `Call(owner:
  Decl, to: Decl | Unknown, site)`; `Contract(owner: Decl, declared: Bool,
  status: NoallocStatus)`; `Trust(site, owner: Decl, kind, authority:
  Set<Authority>, assumptions)`; `Decl.kind` is `fn`, `extern_fn`, `struct`,
  `enum` or `const`; `Decl.visibility` is `private`, `package` or `pub`;
  `Trust.kind` is `trusted_fn`, `unchecked_op` or `foreign_call` (A17);
  `Param.index` counts from 0; `exported` is independent of `visibility`.
- **P28.** The P11 tables cover every G26 module, every declaration of a
  listed kind in it and all their applicable rows including cross-package
  edges, subject to P9, P24 and X29, and each unfiltered selector covers its
  entire relation.
- **P29.** A root policy may select and name any P28 subject, edge or exemption
  witness by its package-qualified identity, including private dependency
  declarations, independently of Pert import and visibility restrictions (P5,
  P6, P17, J31–J34).
- **P26.** For each P11 `Trust` row, `assumptions` is the compact JSON text of
  the ordered triple [foreign declaration ID, decoded `@assume_noalloc` basis,
  decoded `@assume_abi` basis], taken only from the declaration directly called
  at a `foreign_call` site, with the ABI basis present only when G11 relies on
  it on this target, the ID present exactly when at least one basis is present,
  and JSON null for each absent item, with no whitespace outside strings, only
  double quote and backslash escaped by a preceding backslash, U+0000–U+001F
  and U+007F written as lowercase four-digit Unicode escapes, and all other
  characters written directly in UTF-8, and J32 encodes that entire text as one
  JSON string using the same escaping.
- **P12.** `imports` takes a `Module` subject; `params`, `calls` and `contract`
  take a `Decl` subject; `sites` takes either, giving the `Trust` rows that a
  `Decl` owns or those that the declarations of a `Module` own; any other
  pairing is a policy type error; every site resolves to a byte span.
- **P13.** `NoallocStatus` is `verified`, `trust_dependent`, `may_allocate` or
  `unknown`, as defined in [chapter 13](13-allocation-and-benchmarks.md).
- **P14.** `io` is `{Stdin, Stdout, Stderr, FilesRead, FilesWrite, Network}`,
  and `Param.exposes_io` is true exactly when `authority` intersects `io`.
- **P15.** A new table or field is a minor version; a new enum value is minor
  only because a consumer must treat an unrecognized value as unknown and
  cannot certify a rule from it; an incompatible meaning requires a new major.

## Fixtures, exemptions, identity

- **P16.** The plan binds each rule ID to a passing fixture, a failing fixture
  and the expected failing witness; both run after a change to the policy or to
  a fixture dependency; the failing one needs the evidence of X8 and the
  passing one needs a non-empty subject set. `check` verifies both fixtures of
  every rule and reuses a result only for identical policy, fixture inputs,
  toolchain, target, configuration and effective checking options; a failing
  rule fixture is an error under its rule ID; `test` runs the selected compile
  fixtures under X8 to X10 ([chapter 11](11-plan-lock-fixtures.md)).
- **P32.** A rule whose selected subjects can belong only to dependencies
  cannot satisfy P16 in v0 because a J22–J24 passing fixture has only the
  owner's package name and no dependencies, and the checker still requires a
  certain member under J24 even for an optional selector.
- **P17.** `exempt RULE at SITE because STRING;` is written in a policy file;
  `SITE` (J32 to J34) resolves to exactly one existing, otherwise violating
  witness of a rule marked `exemptible` on an applicable target; an ambiguous,
  stale or wildcard exemption fails verification.
- **P18.** The policy identity is `sha256:` followed by the 64 lowercase
  hexadecimal digits of the SHA-256 of the canonical record: UTF-8 lines each
  ended by LF, fields separated by one space, the last field running to the end
  of its line; first `pert-policy 1`, `evaluator VERSION` and `schema
  MAJOR.MINOR`; then one `file DIGEST PATH` line per listed policy file; then
  per rule ID `fixture RULE pass DIGEST` and `fixture RULE fail DIGEST`; then
  per rule ID `witness RULE ANCHOR`; inside each of these three groups whole
  lines are sorted bytewise; `VERSION` and `ANCHOR` contain no line break;
  `VERSION` is the independently versioned policy evaluator's version string,
  `0` for the evaluator of the first milestone (G3), `MAJOR.MINOR` the fact
  schema version that evaluator implements (P15), and `RULE` the
  package-qualified rule ID (P1); `PATH` is the logical path (G25); the digest
  of a file is the SHA-256 of its bytes, and that of a fixture the SHA-256 of
  one `file DIGEST PATH` line, sorted bytewise, per distinct logical input path
  of its resolved isolated fixture plan: plan, lock, transitive sources,
  policies and declared data; rules, their parameters, selectors and exemptions
  enter only through the bytes of their files.
- **P19.** `--expect-policy DIGEST` supplies the expected identity from outside
  the checkout; the result records separately the baseline comparison
  (`absent`, `differs` or `equal`) and the aggregate rule result (`violated` if
  any rule is violated, otherwise `indeterminate` if any rule is indeterminate,
  otherwise `satisfied`); the verification report is `no_baseline` for
  `absent`, `mismatch` for `differs`, and for `equal` it is `policy_violation`
  when the rule result is `violated`, `indeterminate` when it is
  `indeterminate`, and `clean_match` when it is `satisfied`.
- **P21.** An F13 report of an arm that no declared target checked does not by
  itself withhold `clean_match`: the verification report depends only on the
  baseline comparison and on the policy facts and outcomes of the selected
  targets and configurations.
- **P22.** An indeterminate rule is an error under its rule ID whose facts name
  the missing evidence; with `--expect-policy`, `mismatch` is an error with a
  built-in code that carries both digests, and the request is satisfied (X14)
  only at `clean_match`; without the option, `no_baseline` affects neither
  success nor the exit status.

## Diagnostics

- **P20.** A violation carries the rule ID and the span where the rule is
  declared, the target, the resolved subject, the violating span, the
  conflicting fact or edge, the witness ID of J31 and J32, the shortest witness
  path where one applies (D2), the rationale, the repair advice if any, and the
  exemption status (`no` or `exemptible`, V17; a covered witness is policy
  evidence, V12); a successful result still carries the exemption count.

## Examples (informative)

The policy assumes that the project declares `app::process::exit`; a plan that
verifies it also needs subjects for each selector and the fixtures of P16 for
its five rules.

```
schema 1.0;

select ui   = Module where under(app::ui);
select dom  = Decl where kind == fn and under(app::domain);
select rest = Module where not under(app::os);
select hot  = Decl where kind == fn and visibility == pub
                     and under(app::codec::hot);
select req  = Decl where kind == fn and under(app::request);

rule layers every ui must not exists(imports, under(to, app::storage))
    because "Keep storage behind the interface"
    repair "Import the service API";

rule pure every dom must not exists(params, exposes_io)
    because "Domain signatures exclude IO";

rule trusted_in_os every rest must not exists(sites, true)
    because "Audit privileged operations in os";

rule fast every hot must exists(contract,
        declared and status in {verified, trust_dependent})
    because "Preserve the allocation budget";

rule exits every req must not exists(calls, to == app::process::exit)
    because "The host owns termination";
```

A violation as a `diag` record of the compact text ([chapter 16](16-result-schemas.md)). Fields are
separated by tabs, and the record is one line, wrapped here. It is an
excerpt: the keys `targets` and `id` are not shown. Line 8 of the source file
is `import app::storage::db;` and starts at byte 120:

```
diag	code="RULE.0001"	at="app/src/ui/list.pert:8:1"
    span=["app/src/ui/list.pert",120,144]	msg="Forbidden direct import"
    rule="app::layers"	fact=["imports","app::ui::list","app::storage::db"]
    subject="app::ui::list"
    witness="import app::ui::list -> app::storage::db"
    rule_span=["app/policy/layers.rules",332,487]
    because="Keep storage behind the interface"
    repair="Import the service API"	exempt="no"
```

Not expressible in schema 1.0, by design: "no function under `app::request`
can reach `app::process::exit` through any chain of calls". Rule `exits` above
forbids only the direct call.
