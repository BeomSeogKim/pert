# 01. Source text and names

This chapter specifies source files, the forms of declarations and statements,
names, modules, operators and the attributes of a declaration.

## Source text

- **S1.** Source is well-formed UTF-8 without a byte order mark; LF and CRLF
  are both accepted; an isolated CR or a NUL is an error; spans are half-open
  byte offsets in the original file.
- **S2.** An identifier matches `[A-Za-z_][A-Za-z0-9_]*`, is case-sensitive and
  is not a keyword; a bare `_` is reserved for discard and wildcard.
- **S3.** No naming case is enforced: the capitalization of an identifier
  imposes no restriction on its declaration kind or its visibility, and name
  lookup compares spelling case-sensitively (S2).
- **S4.** Spaces, tabs and newlines between tokens are whitespace, and a
  formatting difference alone never makes `check` fail, with the one exception
  of M30.
- **S5.** `fmt` is total on syntactically valid source, idempotent and has no
  options, and [chapter 18](18-formatting.md) gives its output; it emits LF,
  four-space indentation, one trailing newline and no trailing whitespace
  outside literals; `fmt --check` reports differences without modifying source;
  every `check` result carries `format: canonical | not_canonical |
  unavailable`, the last when the source does not parse.
- **S6.** A comment starts with `//` and ends at the line end; consecutive
  `///` lines immediately before a declaration or its attributes are its
  documentation; there are no block comments.

## Declarations and statements

- **S7.** Top-level declarations are `import`, `fn`, `extern(C, "symbol") fn`
  (A13), `struct`, `enum` and `const`; parameters, return types, struct fields
  and constants require explicit types; a function that returns unit omits its
  return type, and an explicit `-> ()` is accepted as non-canonical formatting.
- **S8.** `let name[: Type] = expr;` declares an immutable local and `var` with
  the same syntax a reassignable one; both require an initializer.
- **S9.** Simple statements — local declarations, assignments, expression
  statements, `return`, `break`, `continue`, and the top-level `import` and
  `const` — end with `;`; braced declarations and control statements do not.
- **S10.** Statements execute in braced blocks, and a block is a lexical scope.
- **S11.** A function with a non-unit return type must `return` explicitly on
  every path that can complete normally; a block has no implicit tail value.
- **S39.** A `return` without an expression returns the unit
  value, with `TYPE.0001` at the return when the enclosing
  function's result type is non-unit (T24, S11, S33, Q3).
- **S12.** At statement position `if` and `match` take the statement form; the
  expression form appears only where a value is required (F3); the statement
  forms are `if c { statements }` (S13) and `match k { pattern => { statements
  }, ... }`, arms separated by commas (B6); a statement `match` diverges when
  every arm diverges; in the expression form every arm is exactly one
  expression, `if c { a } else { b }` and `match k { Kind::A => 1, Kind::B => 2
  }`, or instead `return`, `break` or `continue` where that statement is legal
  (S33); such an arm has type `never`, and the other arms determine the type.
- **B6.** S12 and the productions `stmtArm`, `block` and `stmt` of [chapter
  02](02-grammar.md) state this provision; the identifier is kept so that a
  reference to it resolves.
- **F3.** S12 states this provision; the identifier is kept so that a reference
  to it resolves.
- **S13.** `if` and `while` take a `bool` condition; `else if` and `else` are
  permitted.
- **S14.** `for name in expr` evaluates `expr` once and traverses an array,
  slice or view in increasing index order, holding a shared loan of the
  traversed storage through loop exit; the loop variable is a copy when the
  element type copies implicitly and otherwise a shared loan of the element
  scoped to that iteration; `for name in a..b` takes two bounds of the same
  integer type, evaluates them once left to right, and yields the ascending
  half-open range, which is empty when `a >= b`.
- **S15.** `break` and `continue` target the nearest enclosing loop in the same
  function; there are no labels, no fallthrough and no `defer`.
- **S16.** `match` evaluates its subject once; its arms are exhaustive and do
  not overlap; a pattern is an enum variant with payload bindings, a literal
  (Y24), the unit pattern `()`, or `_`; a variant pattern is always qualified
  (`Kind::A`) except the built-in `Some`, `None`, `Ok` and `Err`; a bare
  identifier at the top of a pattern is an error; a final `_` after literal
  patterns matches only values not matched before it.
- **S17.** When the subject is an enum, every variant is listed (several
  variants may share an arm) and a `_` arm is an error.
- **F15.** S17 governs `match` only; `==` on a fieldless enum (E25) tests for
  one value.
- **F4.** A payload position holds only `_` or a binding name; nested patterns
  and literals in a payload are deferred, and nested matching is written as a
  nested `match`, which gives each enum its own exhaustiveness diagnostic.
- **F12.** An unused named pattern binding at any depth is an error; `_`
  ignores a payload, subject to E4 and E5; when the payload's type is an enum,
  the diagnostic states that a payload position takes no variant and never
  advises `_` alone.
- **S18.** Assignment and compound assignment (`+=` and the like) are
  statements, not expressions; there is no `++` or `--`.
- **S38.** The checker rejects a simple or compound assignment whose
  resolved destination place has type `Slice<T>`, including `Bytes`,
  with `TYPE.0028` at the destination (T10, T11, T32, Y13, Y23, O18,
  O35, I3, I4).
- **S33.** Where a value is required, the braces of an `if` branch and the
  right side of a `match` arm hold exactly one expression, or one of `return
  [expression]`, `break` or `continue` written without `;` and subject to S11
  to S15; `else if` is `else` followed by another `if` expression, and an `if`
  expression ends in a required `else` branch.
- **S34.** A non-empty comma-separated list inside paired delimiters may end in
  one comma, match arms, call arguments and type arguments included; a
  parenthesized expression is not a list, and `(x,)` is an error.
- **S35.** The constructs of O15 and H1 are statements, written
  `split_write(write place, expr) as name, name { statements } else {
  statements }` and `thread::spawn(grant, worker(args)) as name { statements }
  else (name) { statements }`, with both blocks required and no final `;`; the
  split names and the task name are in scope in the first block and the error
  name in the second, and each name may be `_` under F8.
- **F8.** `_` may replace a binding in `for`, a payload, `split_write`, `as
  task` and `else (err)` only where the value can legally be ignored and every
  handling and join obligation is preserved: `as _` is valid for a unit worker
  with its implicit join, and a non-unit handle needs a name and an explicit
  join; `let _ = e;` is an error in favour of `_ = e;`.

## Names and modules

- **S19.** A package has one source root; each `.pert` file under it defines
  one module, whose path is the package's unique local name (S20) followed by
  the file's root-relative path components, joined by `::` with only the final
  `.pert` removed; every component is an identifier (S2); there are no
  directory-index files.
- **S20.** The build plan rejects duplicate module paths, including paths that
  collide after ASCII case folding, and gives the package and each dependency a
  unique local name.
- **S21.** `import pkg::path::module [as alias];` binds only the module, under
  its last component or the alias; a member of another module is always written
  qualified, `module::name`; every reference to another module needs a direct
  import, except references to the built-in modules `target` and `thread`,
  which are always in scope and are not imported (B3); there are no glob
  imports, item imports or re-exports.
- **S41.** A module import resolves only within the importing package or a
  package named directly in its own plan's `dependencies`, with any other
  package name unbound (NAME.0001).
- **S42.** For a package name unbound under S41, as an exception to S27, report
  one `NAME.0001` on the complete imported module path excluding `import`, the
  alias and the semicolon, with no unused-import diagnosis under S27 or further
  name errors due solely to the missing binding (D6).
- **S22.** A declaration is private to its module by default, visible to its
  package with `pub(package)` and visible to every importer with `pub`; struct
  fields carry their own visibility with the same keywords, and constructing a
  struct from another module requires access to every field; an enum variant
  has exactly its enum's visibility for construction and pattern matching, and
  a visibility keyword on a variant is an error.
- **S23.** A cyclic import is an error reported with a cycle witness.
- **S24.** Declaration order within a module does not affect binding.
- **S25.** Two declarations of one name in a scope, and shadowing in
  overlapping lexical scopes, are errors; disjoint scopes may reuse a name.
- **B3.** The built-in function, type and module names of this specification
  form the prelude and are reserved wherever a declaration would shadow
  unqualified lookup; `target` and `thread` are always in scope and are not
  imported; a package-qualified member may share a built-in's leaf name.
- **S26.** A call names one visible function declaration or evaluates one
  explicitly typed function value; field access never searches for a method;
  there is no overloading.
- **S27.** An import or a named local is used when a resolved use of it exists
  on at least one declared target, test code included (F11); an import with no
  resolved use is an error, unless unchecked code could contain a use of it
  (S37): then no error is raised and the result reports incomplete coverage;
  removing an unused import is offered as a mechanical fix only when D9 and D10
  hold and the recheck introduces neither a policy violation nor an
  indeterminate rule on any applicable target or configuration; an unused named
  local is a report, never an error, and states incomplete coverage in that
  same case.
- **S37.** Parsed code that no declared target checked could contain a use of
  an import exactly when an in-scope reference in it starts with the import's
  bound name followed by `::`, and of a local exactly when it contains an
  in-scope unqualified reference of that spelling in value position; comments,
  literals and declaration names never count; where a region cannot be parsed,
  or the evidence needed to find references in it is unavailable, the absence
  of a use is unknown; S27 and X26 each say when the question is asked.
- **F11.** S27 and X26 state this provision; the identifier is kept so that a
  reference to it resolves.
- **S28.** An expression statement whose value is neither unit nor `never` is
  an error unless written `_ = expr;`; a `Result` cannot be discarded this way
  ([chapter 05](05-errors-and-arithmetic.md)).
- **S40.** For O40, `_ = expr;` requires `expr` to supply a
  value, and a `match` whose subject denotes a named place
  inspects the place under F1 without requiring it to supply
  a value (S12, S16, S28, O36, Y23).

## Operators

- **S29.** Precedence, highest first: postfix call, index, field and error
  propagation `?`; prefix `!`, `~`, `-`; `*`, `/`, `%`; `+`, `-`; `<<`, `>>`;
  `&`; `^`; `|`; comparisons `==`, `!=`, `<`, `<=`, `>`, `>=`; `&&`; `||`.
- **S30.** Binary operators associate left; comparisons do not chain; `&&` and
  `||` short-circuit and take `bool`; no operator accepts user overloads or
  implicit truthiness.
- **S36.** Where the type grammar expects a closing `>`, it takes one `>` from
  a `>>`, `>=` or `>>=` token and leaves the rest to the enclosing grammar; in
  the operator position of an expression `>>` is the right shift of S29.

## Attributes and the entry point

- **S31.** An attribute is written `@name` or `@name(arguments)` before its
  declaration, or before a function type (C5); the set is built in (`@noalloc`,
  `@test`, `@export`, `@repr`, `@trusted`, `@unsafe_call`, `@assume_noalloc`,
  `@assume_abi`, `@authority`, `@bench`); an unknown, duplicate or misplaced
  attribute is an error.
- **S32.** An executable build plan designates one module that contains `fn
  main`; its parameters and return type are fixed in [chapter
  06](06-authority-and-c-abi.md); a library needs no `main`.

## Examples (informative)

The example assumes an imported module `app::wire` that exports `header_size()
-> u32` and an accessible enum `Kind` with the variants `Small` and `Large`.

```
import app::wire as w;

fn size() -> u32 {
    return w::header_size();
}

@noalloc
fn valid(n: u32) -> bool {
    return n >= 4 && n <= 256;
}

fn weight(k: w::Kind) -> u32 {
    return match k { w::Kind::Small => 1, w::Kind::Large => 8 };
}
```

With package `app` and source root `src`, the module `app::codec::hot` is the
file `src/codec/hot.pert` (S19).
