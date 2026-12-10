# 18. Canonical formatting

This chapter specifies the output of `fmt`.

## Input and token preservation

- **M1.** Given a syntactically valid `.pert` file, `fmt` renders its [chapter
  02](02-grammar.md) parse including comments, without looking up names,
  checking types, consulting a target, reading a policy, or executing a
  program.
- **M2.** The renderer retains all source tokens in their original order and
  spelling except for the two erasures below and the contextual rendering of
  closing angles under S36.

| Input feature | Canonical rendering |
|---|---|
| Optional terminal comma allowed by S34 | Erase it in flat and broken forms, retaining all separators between elements; never insert a comma. |
| Explicit result whose entire type is the unannotated unit type `()` | Erase `-> ()` on a function declaration, external declaration or function type; retain the result in `-> Result<(), E>` and retain unit expressions, unit patterns and other unit types. |
| Adjacent type closers | Render the closing characters consecutively when on the same line without an intervening comment, e.g. `RawPtr<RawPtr<u8>>`; each character retains its grammatical role under Y17. |
| Grouping and order | Retain every grouping parenthesis, including redundant ones, and retain attribute, import, declaration, field, arm and argument order. |
| Literal and name spellings | Copy each token's original UTF-8 bytes, including numeric base, separators, suffix, escape spelling and identifier case. |
| Semantically invalid but parsed source | Format the same parse, preserving e.g. an unknown attribute, empty attribute parentheses, an unused local, or an incorrect type argument count. |

## Layout notation and width

```text
T(x)    exact text x
A B     concatenate A then B (no implicit space)
H       forced LF
S       one ASCII space when flat, otherwise LF
Z       no bytes when flat, otherwise LF
I(d)    indent lines broken inside d one level further
G(d)    group with a flat or a broken layout
join(s, xs)   concatenate elements of xs with s between them
```

- **M3.** Indentation starts at zero and increases by four ASCII spaces per
  level, is emitted only before content on a new line, and never aligns to the
  column of an opening delimiter.
- **M4.** Starting at the current column, `G` selects flat exactly when its
  whole flat rendering has no forced break and its width plus the following
  same-line suffix fits within 100 Unicode scalar values counting indentation,
  with tab counting as one scalar and LF resetting the column.
- **M5.** To measure the suffix, continue through the pending output up to its
  first line break or EOF using enclosing group modes already selected and
  broken mode for each as-yet undecided group in the suffix; in a flat group
  flatten all descendants, and in a broken group decide each nested group
  independently when reached.
- **M6.** Only the breaks specified below are available, and a token, comment,
  or run with no remaining permitted break may extend past column 100 without a
  diagnostic.
- **M7.** Normalize all line endings to LF, strip trailing spaces and tabs
  outside literals, discard leading and trailing blank lines, and end even an
  empty or whitespace-only file with exactly one LF.

## Spaces and separators

| Context | Flat gap |
|---|---|
| Words next to words, a word and its operand, visibility before a declaration, keyword before a block | One space, e.g. `pub fn`, `return (x)`, `write a`, `else {`, `else (err)`. |
| Name and its call, type parameters or matched payload; attribute and arguments; `pub(package)`, `extern(C, "symbol")`, `fn(...)` types | Tight. |
| Within `::`, a path, around `.` or `..`, between a postfix suffix and its receiver, after `@`, after prefix operators | Tight, except that two consecutive unary minus tokens are separated by one space. |
| `=`, compound assignment, binary operators, pattern alternative `\|`, `=>`, `->`, `from` | One space on either side when both neighbours are present. |
| Type or field colon | Tight before, one space after. |
| Comma or semicolon | Tight before; one space after an internal comma or array `;` on a flat line; no space after a statement terminator at line end. |
| Ordinary `() [] <>` delimiters | Tight inside; expression grouping, indexing, calls and type application have no leading space before their opener when following a receiver. |
| Remaining adjacent punctuation | Tight unless an explicit template supplies a gap. |

- **M8.** Before emitting a tight gap insert one space if concatenation would
  change the intended [chapter 02](02-grammar.md) tokenization, allowing only
  the type-closer join of M2.
- **M9.** A forced line break or the LF selected for `S` or `Z` in a broken
  layout replaces the entire flat gap and emits no trailing space.

## Lists, declarations and blocks

In the table, `o` and `c` are the opening and closing delimiters and `xs` is
the ordered sequence of rendered elements. A literal comma in a template is a
retained separator.

| Construct | Layout |
|---|---|
| Function parameters and function-type parameters; call, constructor, attribute and intrinsic arguments; variant payloads and payload patterns; type arguments; array element lists | Nonempty: `G(o I(Z join("," S, xs)) Z c)`. Empty: adjacent delimiters. Broken: one element begins per line with the closer at the enclosing indentation. |
| Grouped expression/place, indexed expression, array type and repeat-array expression | Use the same enclosing group, with one child for a group/index and two children joined by `";" S` for an array type or repetition. The semicolon stays attached to the first child. |
| Unit, whole-array projection, fixed atom sequences | `()`, `[..]`, `pub(package)`, `extern(C)` and the parentheses of `else (err)` stay flat except for intervening comments. |
| Struct fields and enum variants | An empty body is `{}`; a nonempty body always uses `"{" I(H join("," H, xs)) H "}"`, even when short. |
| Statement block | Empty `{}`; otherwise `"{" I(H join(H, stmts)) H "}"`, including a one-statement block. |
| Statement match | Its braced list uses the struct-field layout, with elements `patterns => block`; the comma between two arms follows the closing brace of the preceding arm. |
| Expression match | Empty `{}`; nonempty `G("{" I(S join("," S, arms)) S "}")`, so a flat match has a space just inside each brace and a broken match places one arm per line. |
| Expression-if arms | Each branch uses `G("{" I(S armValue) S "}")`; an `else if` continues using the same expression form. |
| Empty delimiter pair containing comments | Print the comments inside the pair before the closer, using the inner indentation for standalone comments, even though the element list is empty. |

- **M10.** In a file use exactly one blank line between top-level declarations
  except between two consecutive imports, where there is none; between two
  statements, fields, variants or arms keep a blank line that the source has
  there as exactly one blank line and insert none; never leave a blank line
  after `{` or before `}`, or between a block's last statement and a trailing
  standalone comment before `}`.
- **M11.** Print each declaration attribute on its own line, without an
  intervening empty line before the next attribute or the declaration, keep a
  function-type attribute inline as `@noalloc fn(...)`, and treat a
  declaration's documentation and attributes as its prefix when placing the
  top-level gap.
- **M12.** An opening body brace follows the completed header after one space,
  a body closer is followed by ` else` on the same line when present, and an
  intervening line comment forces the affected boundary to break under M24.
- **M13.** An omitted function result emits nothing, and a retained result uses
  the independent header group `G(signature I(S "-> " type))` with its
  following body or semicolon outside the group; a data type with an origin
  uses `G(dataType I(S "from " origin))`.
- **M14.** A syntax form with a fixed parenthesized operand list, including
  the `extern(C, "symbol")` header of a foreign declaration, layout queries,
  `move`, the two S35 heads and their nested worker calls, uses the ordinary
  argument-list layout.

| Boundary with intervening comments | Position of the M10 blank line, when required |
|---|---|
| Between declarations | After any trailing comment of the left declaration and before the first standalone comment in that gap, subject to M23. |

## Expressions and control flow

- **M15.** At each precedence level of Y16 render a maximal sequence of binary
  operations as `G(first I({ S operator " " next }))`, giving a broken sequence
  a leading operator on each continuation line without changing precedence,
  grouping or evaluation order.
- **M16.** Treat a postfix expression as an initial primary and successive
  chunks: a dot and field start a chunk, the first call or index following a
  primary or field attaches to it, each further call or index starts a chunk,
  and each `?` attaches to the previous chunk or primary; render `G(initial I({
  Z chunk }))` when at least one further chunk exists.
- **M17.** Call and index chunks retain their internal list or operand groups,
  so a single long call breaks inside its parentheses and a broken chain can
  put a dot, call opener or index opener at the start of a continuation line.
- **M18.** Variant alternatives use M15 with `|`; render an expression match
  arm as `G(patterns " =>" I(S armValue))`, and retain `return`, `break` or
  `continue` without a semicolon inside an expression arm under S33.
- **M19.** Write `split_write(write s, at) as left, right {` and
  `thread::spawn(grant, worker(args)) as task {` using their list groups, with
  an independent break before `as` in `G(head I(S "as " bindings))`, and render
  their failure headers as `} else {` and `} else (err) {` respectively.
- **M20.** Other headers, simple statements and prefixes use the flat gaps in
  the spacing table and the groups of their child expressions or types, without
  introducing an implicit break after `return`, assignment, a colon or an
  arbitrary token.

## Comments, documentation and fixtures

- **M21.** Preserve comment order and each comment's spelling from its first
  slash through its last non-space/non-tab character, keeping a trailing
  comment on its preceding token's line after one space and putting a
  standalone comment on its own line one indentation level deeper than the
  closer of the innermost parsed delimiter pair enclosing its M22 gap, or at
  column zero when no pair encloses the gap, subject to M23 for documentation
  and M30 for marked files.
- **M22.** Anchor ordinary comments in the gap between their original
  neighbouring tokens; when an optional comma or unit result is erased, keep
  its adjacent comments in their original order in the corresponding gap
  between surviving tokens, retaining the first originally trailing comment
  inline if it is first in the gap and placing the rest on their own lines.
- **M23.** Print a consecutive S6 documentation run on separate lines directly
  before the attributes or declaration it documents, and retain a separating
  empty line wherever its deletion would attach a previously detached `///` run
  or merge it into an attached run; remove blank lines between detached
  comment runs before the first declaration.
- **M24.** A comment dictates the break before or after it before group
  fitting; at the same gap satisfy both syntax and comment breaks with the
  larger required count of LF characters, and print a standalone comment inside
  delimiters one level deeper than their closer; non-comment tokens forced
  onto a new line by a comment use the indentation of their enclosing
  statement or declaration.
- **M25.** In a fixture-comparison rendering only (J25), keep a standalone
  `//~` run immediately after the rendered line containing the last surviving
  token or comment of its originally marked line, preserving a marked empty
  line as one empty line and retaining the locator, ordinal, anchor and
  expected diagnostic text of the marker.
- **M26.** In that fixture-comparison rendering only, if a marker follows a
  line whose tokens were all erased, retain one empty marked line at that
  boundary; a malformed marker remains an ordinary standalone comment for
  formatting purposes and is diagnosed by fixture verification.

## Conformance

- **M27.** For each valid input `s`, formatting its output again yields
  identical bytes, reparsing gives the same syntax modulo the two M2 erasures
  and contextual type closers, and the recognized S6 documentation attaches to
  the same declaration.
- **M28.** `fmt --check` performs the same byte comparison without writing, and
  S5 format status is `canonical` exactly at that fixed point, `not_canonical`
  for other parseable sources and `unavailable` for an unparsable source; for a
  parseable selected file to which M30 does not apply, the per-file status is
  `rewritten` when `fmt` changes its bytes to their canonical rendering,
  `not_canonical` when `fmt --check` detects that difference, and `canonical`
  when the bytes already match.
- **M29.** `fmt` without a path formats the modules of the plan's own package
  (G26) and no file of a fixture; a fixture file is formatted only when it is
  named.
- **M30.** A file that holds a marker (J26) is a verbatim input: it is
  classified before it is parsed for formatting, so that a marked file that
  does not parse is no `syntax_error`; `fmt` never rewrites it, also when it is
  named, reports the status `verbatim` for it and leaves it out of the format
  status; S5 and M7 do not apply to it, M1 to M28 apply to every other file
  within their stated scopes, and the marker-placement rules of M25 and M26
  apply only to fixture comparison; when formatting changes the bytes of
  another file of a rule fixture, the fixture digest and so the policy identity
  change (P18), as with any edit of a policy input; a later check against a
  different expected identity then reports `mismatch` (P22), and S4 has this
  one exception.

| Probe | Required observation |
|---|---|
| `fn ping(x:u8,)->(){_=x;}` | The output below, followed by one LF. |
| Fragment `f(` + a 96-scalar identifier + `);` at column zero | Exactly 100 scalars fits on one line; adding one scalar breaks the argument list. |
| `let n=0x00_FFu16;` and a character spelled with a Unicode escape | The spelling of each literal survives byte-for-byte. |
| `f(m::a < b, c > (d))` and `RawPtr<RawPtr<u8> >` | Two comparison arguments and the parentheses around `d` survive; the type closes with `>>`. |
| `@test()` on a test function | Empty attribute parentheses survive, so K24 can still diagnose it. |
| Empty file and a comment-only file with CRLF | Each ends in exactly one LF; another format pass is byte-identical. |

```pert
fn ping(x: u8) {
    _ = x;
}
```
