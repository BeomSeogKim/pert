# Stable source identity of a trusted site

Informative. This page records how the stage-0 toolchain identifies a trusted
site, the evidence of what that identity survives, and a proposal for the
open term "Stable source identity of a trusted site" in
[spec/00-terms.md](../spec/00-terms.md) (A17, J32, J33). Nothing here changes
a rule: the proposed texts at the end are for review, and `spec/` changes only
when they are adopted.

## What identifies a site today

A trusted site is a trusted declaration, a primitive unchecked operation or a
foreign call site (A17). The checker records each as a `Trust` row of the fact
tables (P11), built in `internal/check/facts.go`:

| Kind           | Site span                                                        | Owner                          |
| -------------- | ---------------------------------------------------------------- | ------------------------------ |
| `trusted_fn`   | the declaration, from its first attribute to the end of its body | the declaration itself         |
| `unchecked_op` | the call of an intrinsic whose privilege is trusted (B9): `raw_read_bytes`, `raw_data`, `raw_store` | the enclosing function |
| `foreign_call` | the call whose callee is an `extern(C, ...)` declaration         | the enclosing function         |

The owner is a D23 declaration ID, the module path followed by `::` and the
function's name. A row also carries an authority set, which stage 0 leaves
empty for every `Trust` row, and the assumptions of P26, which are `null`
unless the callee of a foreign call declares `@assume_noalloc` or
`@assume_abi`. The rows are ordered by owner and then by the start offset of
the site. A site inside an arm that a target excludes has no row for that
target (G10, P24).

Two identities exist on top of these rows, and neither is an identity of one
site:

- **The site span.** `pert query facts ID` lists the `Trust` rows of a
  declaration with their `site`: a logical path and two byte offsets (O9).
  This is a location. It changes with every edit before the site in its file.
- **The witness ID.** The policy evaluator (`internal/policy/eval.go`) names a
  `Trust` row by the J32 text `trust OWNER KIND`, followed by the authority
  set when edges of that owner and kind differ in it, and by the assumptions
  as a JSON string when edges differ only in those. J33 makes every row that
  agrees in all fields but `site` one edge, so all sites of one kind in one
  function, with equal assumptions, share one witness ID. That is by design:
  an exemption covers an edge, not a site.

The query that A17 requires, `pert query trusted-sites`, answers
`unavailable` with the reason `not_observable` (D21): stage 0 has no
individual site identity to report.

## Evidence

`TestSiteIdentity` in `internal/driver/site_identity_test.go` runs the check
pipeline of the driver on the packages under
`internal/driver/testdata/site-identity/` and reads, for every `Trust` row,
its witness ID, its span and the site ID proposed below. `base` holds one
module, `app::os::io`, with a foreign declaration `c_tick`, a trusted
function `poke` whose body has one `raw_store` and one call to `c_tick`, and
an ordinary function `zero`. Each other variant makes one change:

| Variant         | Change against `base` (or `second`)                                                   | Witness ID                | Span    | Proposed site ID          |
| --------------- | ------------------------------------------------------------------------------------- | ------------------------- | ------- | ------------------------- |
| `reformat`      | whitespace, line breaks and comments                                                  | kept                      | changed | kept                      |
| `move-in-file`  | `poke` below `zero`, `c_tick` to the end of the file                                  | kept                      | changed | kept                      |
| `move-callee`   | `c_tick` to another module, `app::os::clock`                                          | kept                      | changed | kept                      |
| `move-file`     | `poke` to another module, `app::os::poke`                                             | owner `app::os::poke::poke` | changed | owner `app::os::poke::poke` |
| `second`        | a second, identical `raw_store` and call to `c_tick` after the first                  | one ID for both           | distinct | `#0` and `#1`            |
| `second-edited` | against `second`: the operands of the first of each pair changed                      | kept                      | kept for the unedited site | kept for both |
| `renamed`       | `poke` renamed `poke_byte`                                                            | owner `app::os::io::poke_byte` | changed | owner `app::os::io::poke_byte` |

Read against `base`, `second-edited` also shows the limit of the proposal: it
inserts an operation of each kind before the original one, whose text is
unchanged and whose proposed site ID moves from `#0` to `#1`.

What the evidence supports:

- A reformat and a move inside the module keep the witness ID. The span does
  not survive either, so a span is not a candidate for the term.
- Moving the trusted function to another module or renaming it changes its
  D23 declaration ID, and with it every identity derived from the owner. This
  is the result to keep: D23 defines a declaration ID as independent of line
  and source digest but not of module or name, and a site belongs to its
  owner. A tool that wants to follow a site across such a move has to follow
  the declaration first, which is outside this term.
- Moving the foreign declaration that a call names keeps the identity of the
  call site, because the callee is not part of it.
- Two identical operations of one kind in one function cannot be told apart
  by a witness ID, so the witness ID cannot be the stable source identity of
  A17, which lists sites and counts unique sites separately.

A further limit of the witness ID follows from the J32 text rather than from
a fixture: its suffix depends on the other edges of the same owner and kind,
so adding a foreign call to a callee with different assumptions changes the
witness ID of an unchanged call in the same function.

The test computes the proposed site ID from the rows of one target; the
fixtures have no target-dependent arm, so the clause of the proposal about
excluded arms is not exercised.

## Proposal

**Site ID.** A trusted declaration is identified by `OWNER trusted_fn`. A
primitive unchecked operation or a foreign call site is identified by
`OWNER KIND #INDEX`, where `OWNER` is the D23 ID of the enclosing function,
`KIND` is `unchecked_op` or `foreign_call`, and `INDEX` counts from 0 the
sites of that owner and kind in the order of their start offsets in the
function's source. An operation that encloses another precedes it. Sites in
arms that a target excludes are counted, so that one site has one ID over all
declared targets, as J33 counts it once.

Within these limits the site ID of a site is unchanged:

- any edit outside the body of its owner, including a reformat, comments, a
  move of the owner within its module and a move or rename of a callee;
- any edit inside the body that changes no site of the same owner and kind
  before it, including an edit of its own operands and an edit, insertion or
  removal of a site of another kind or after it.

It changes when the owner is renamed or moved to another module, when a site
of the same owner and kind is inserted before it or removed from before it,
and when sites of the same kind are reordered.

Alternatives considered:

- **A digest of the operation's tokens**, which survives an insertion before
  it, gives two identical operations one ID; disambiguating them by an index
  among equal digests renumbers the second when the first is edited, which
  `second-edited` shows must not happen.
- **An index per intrinsic or callee** instead of per kind would also survive
  an insertion of an operation on another intrinsic or callee. A `Trust` row
  does not record the intrinsic, so this needs a field that P11 does not
  have. Adopting it later would change every site ID, so the choice belongs
  to the decision that closes the term.

The site ID does not replace the witness ID: exemptions keep covering edges
(J33), and an edge lists the sites that the site ID tells apart.

### Proposed text for spec/00-terms.md

Remove the entry "Stable source identity of a trusted site" from "Terms whose
meaning the rules do not yet fix", and add to the defined terms:

> - **Site ID** — The site ID is the stable source identity of a trusted site:
>   its owner and kind, followed for an operation in a body by the index of
>   the site among the sites of that owner and kind in source order. (A17,
>   A32)

### Proposed provision for spec/06-authority-and-c-abi.md

> - **A32.** The stable source identity of A17 is the site ID: `OWNER
>   trusted_fn` for a trusted declaration, and `OWNER KIND #INDEX` for a
>   primitive unchecked operation or a foreign call site, where `OWNER` is the
>   D23 ID of the enclosing function, `KIND` is the P11 trust kind and `INDEX`
>   counts from 0 the sites of that owner and kind in the order of their start
>   offsets in the function's source, arms that a target excludes included.

### Proposed text for spec/README.md, "Known gaps"

Replace the last item with:

> - These need an implementation and are not part of this draft: a golden
>   corpus for the parser and the formatter, the format of a binding file
>   (G11) and of a target descriptor (G12), and machine-readable schema files
>   for the plan and the lock.

If the review keeps the term open instead, replace "the limits within which a
semantic site identifier is stable" with "a site identity that tells apart
two identical operations of one kind in one function (A17)", and the
open-term entry's text with: "The trusted-site query requires a stable
identity; the witness ID of J32 is stable under a reformat and a move within
a module but names an edge, not a site, and the rules do not specify an
individual site identity. (A17, J32, J33)"
