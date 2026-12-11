# Stable source identity of a trusted site

Informative. This page records how the stage-0 toolchain identifies a trusted
site, the evidence of what that identity survives, and the reasoning behind
the site ID. The rules are A32 and A33 in
[spec/06-authority-and-c-abi.md](../spec/06-authority-and-c-abi.md), with A17,
J32 and J33; where this page and those provisions differ, the provisions
hold.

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

Two identities other than the site ID exist on top of these rows, and
neither is an identity of one site:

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

## The trusted-sites query

`pert query trusted-sites SELECTOR` (A17, D18, D19) answers with one row per
`Trust` row of the queried target, in the order above, followed by one row of
counts. `internal/driver/query_trusted.go` implements it. The selector is a
declaration ID, a module ID, or a module path prefix such as the package name;
a module or a prefix selects every owner in or under it.

A site row has the V24 keys: `id` is the site ID of A32, `span` the site span
and `scope` the plan, target and configuration. Its `data` holds:

| Key           | Value                                                                    |
| ------------- | ------------------------------------------------------------------------ |
| `kind`        | the P11 trust kind                                                       |
| `owner`       | the D23 ID of the owner                                                  |
| `callee`      | for a `foreign_call` only, the D23 ID of the foreign declaration         |
| `obligations` | the `@trusted` text of a `trusted_fn` (A11), the `@unsafe_call` text of the callee of a `foreign_call` (A13); empty for an `unchecked_op` |
| `assumptions` | the P26 text of the row                                                  |

The last row has the selector as its `id`, an unavailable `span`, and in
`data` the keys `unique_sites`, the number of distinct site spans among the
site rows, and `unknown_foreign_bodies`, the number of distinct foreign
declarations that those rows call; stage 0 knows no foreign body.

The index of a site ID counts the distinct site spans of its owner and kind
over every declared target of the plan, ordered by start offset and then by
decreasing end offset, so an operation that encloses another precedes it
(A32, J33). When a declared target was not checked, or the owner fails
checking on some declared target, a site that would precede another could be
missing; the query then reports that owner's indexed site IDs as unavailable,
a `trusted_fn` site ID staying known, and marks the collection incomplete
(A33, P24).

## Evidence

`TestSiteIdentity` in `internal/driver/site_identity_test.go` runs the check
pipeline of the driver on the packages under
`internal/driver/testdata/site-identity/` and reads, for every `Trust` row,
its witness ID, its span and the site ID that the trusted-sites query
reports. `base` holds one
module, `app::os::io`, with a foreign declaration `c_tick`, a trusted
function `poke` whose body has one `raw_store` and one call to `c_tick`, and
an ordinary function `zero`. Each other variant makes one change:

| Variant         | Change against `base` (or `second`)                                                   | Witness ID                | Span    | Site ID                   |
| --------------- | ------------------------------------------------------------------------------------- | ------------------------- | ------- | ------------------------- |
| `reformat`      | whitespace, line breaks and comments                                                  | kept                      | changed | kept                      |
| `move-in-file`  | `poke` below `zero`, `c_tick` to the end of the file                                  | kept                      | changed | kept                      |
| `move-callee`   | `c_tick` to another module, `app::os::clock`                                          | kept                      | changed | kept                      |
| `move-file`     | `poke` to another module, `app::os::poke`                                             | owner `app::os::poke::poke` | changed | owner `app::os::poke::poke` |
| `second`        | a second, identical `raw_store` and call to `c_tick` after the first                  | one ID for both           | distinct | `#0` and `#1`            |
| `second-edited` | against `second`: the operands of the first of each pair changed                      | kept                      | kept for the unedited site | kept for both |
| `renamed`       | `poke` renamed `poke_byte`                                                            | owner `app::os::io::poke_byte` | changed | owner `app::os::io::poke_byte` |

Read against `base`, `second-edited` also shows the limit of an index: it
inserts an operation of each kind before the original one, whose text is
unchanged and whose site ID moves from `#0` to `#1`.

Two more variants exercise the declared targets. In `target-union`, the
trusted function `tick` makes a foreign call in an arm that only Linux
selects, before a second foreign call that every target selects
(`TestSiteIdentityTargetUnion`). With Linux and Darwin declared, the second
call is `foreign_call #1` also on Darwin, which excludes the arm; with Darwin
alone it is `foreign_call #0`. In `failed-arm`, `poke` fails checking inside
an arm that only Linux selects (`TestSiteIdentityUnavailable`). With Linux
and Darwin declared, a Darwin query reports `poke trusted_fn` and the sites
of another function, `tock`, with their IDs, the two indexed sites of `poke`
as unavailable, and an incomplete collection; with Darwin alone every ID is
known.

What the evidence supports:

- A reformat and a move inside the module keep the witness ID. The span does
  not survive either, so a span cannot be the stable source identity.
- Moving the trusted function to another module or renaming it changes its
  D23 declaration ID, and with it every identity derived from the owner. This
  is the result to keep: D23 defines a declaration ID as independent of line
  and source digest but not of module or name, and a site belongs to its
  owner. A tool that wants to follow a site across such a move has to follow
  the declaration first, which A32 does not cover.
- Moving the foreign declaration that a call names keeps the identity of the
  call site, because the callee is not part of it.
- Two identical operations of one kind in one function cannot be told apart
  by a witness ID, so the witness ID cannot be the stable source identity of
  A17, which lists sites and counts unique sites separately.

A further limit of the witness ID follows from the J32 text rather than from
a fixture: its suffix depends on the other edges of the same owner and kind,
so adding a foreign call to a callee with different assumptions changes the
witness ID of an unchanged call in the same function.

## Why an index

A32 identifies a primitive unchecked operation or a foreign call site by its
owner, its kind and its index among the sites of that owner and kind. Within
these limits the site ID of a site is unchanged:

- any edit outside the body of its owner, including a reformat, comments, a
  move of the owner within its module and a move or rename of a callee;
- any edit inside the body that changes no site of the same owner and kind
  before it, including an edit of its own operands and an edit, insertion or
  removal of a site of another kind or after it.

It changes when the owner is renamed or moved to another module, when a site
of the same owner and kind is inserted before it or removed from before it,
when sites of the same kind are reordered, and when a change of the declared
targets adds or removes a site before it.

Alternatives considered:

- **A digest of the operation's tokens**, which survives an insertion before
  it, gives two identical operations one ID; disambiguating them by an index
  among equal digests renumbers the second when the first is edited, which
  `second-edited` shows must not happen.
- **An index per intrinsic or callee** instead of per kind would also survive
  an insertion of an operation on another intrinsic or callee. A `Trust` row
  does not record the intrinsic, so this needs a field that P11 does not
  have. Adopting it later would change every site ID; A32 counts per kind.

The site ID does not replace the witness ID: exemptions keep covering edges
(J33), and an edge lists the sites that the site ID tells apart.
