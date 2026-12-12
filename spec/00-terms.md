# 00. Terms

This chapter collects the meanings needed to read the language and toolchain
chapters. Entries are grouped by topic and may refer to one another. Each
technical definition restates its cited provisions; those provisions govern in
case of disagreement. The edition and milestone entries identify scope. The
final sections distinguish unresolved meanings, notation defined in its
chapter, and assumed vocabulary.

## Edition and scope

- **v0** — v0 is the designation of the intended first edition of the Pert
  language and toolchain specification.
- **Milestone** — The first milestone is a bounded, length-prefixed binary
  record decoder callable from C, with a hot path under `@noalloc` and fixtures
  for truncated and oversized inputs; it requires native linking, C-harness and
  execution evidence on `aarch64-apple-darwin`, and each further native target
  earns those claims independently. (G3, B5, I20, K25)
- **Deterministic milestone subset** — The typed operations and boundary
  values for which I20 requires reference execution on
  `aarch64-apple-darwin`, as enumerated by I24. (G3, I20, I24)

## Source and names

- **Source file** — A Pert source file has the extension `.pert` and contains
  well-formed UTF-8 without a byte order mark, an isolated CR or a NUL, with LF
  and CRLF both accepted. (S1, S19)
- **Token** — A token is one lexical unit of Pert source, such as a keyword,
  identifier, numeral, quoted literal or punctuation, recognized under the
  longest-match and type-closer rules after intervening whitespace and comments
  are skipped. (S2, Y1, S36, chapter 02 lexical grammar)
- **Literal** — The grammar production `literal` denotes an integer, float,
  character, text or Boolean literal, while an array literal lists element
  expressions, so in `[x, "x"]` the first element can contain a local reference
  under S37 and the text of the second cannot. (Chapter 02 lexical grammar, T9,
  S37)
- **Keyword** — A keyword is one of the reserved words in the source grammar
  and cannot be used as a name. (S2, Y1)
- **Identifier** — An identifier starts with an ASCII letter or underscore,
  optionally followed by ASCII letters, digits or underscores, and excludes
  both keywords and the single underscore. (S2, Y1)
- **Package** — A package is the unit named by one `build.plan.json`, with one
  local name and directory in the resolved plan and one source root under which
  each `.pert` file defines one of its modules. (S19, S20, G4, J4, J21, J22)
- **Source root** — The source root is the directory selected for the package
  by `source_root` (default `src`) from which the file components of a module
  path are taken, while a file's logical path uses the package name and its
  path relative to the directory holding the plan. (S19, G5, chapter 11 plan
  schema, G25)
- **Module** — Each `.pert` file under a source root defines one module named
  by the package followed by the relative path components, separated by `::`,
  with the final `.pert` removed. (S19)
- **Logical path** — The logical path of a package file begins with the
  package's local name and a slash, followed by the file's path relative to its
  `build.plan.json` directory with the spelling of each component preserved.
  (G25)
- **Source span** — A source span identifies a logical file and two byte
  offsets in its original bytes, including the start and excluding the end.
  (S1, D3, G25)
- **Declaration** — A declaration introduces a name, including an import or a
  definition of a function, foreign function, struct, enum or constant at top
  level and a `let` or `var` local in a block, with the P11 `Decl` table
  covering the five kinds of definition. (S7–S9, S21, S25, P11)
- **Visibility** — A declaration is visible in its own module by default,
  throughout its package with `pub(package)`, or to every importer with `pub`.
  (S22)
- **Qualified name** — A qualified name has at least two identifiers separated
  by `::`, as in a path to a module or the name of a member preceded by its
  imported module name or alias. (S19, S21, Y12)
- **Leaf name** — The leaf name is the final component of a qualified name and
  can coincide with a built-in name on a package-qualified member. (S21, B3)
- **Lexical scope** — A lexical scope is a region of source in which a declared
  name can be used, such as a braced block or the success block that introduces
  a `split_write` name. (S10, S25, S35)
- **Name lookup** — Lookup uses the case-sensitive spelling of a name to find
  the declaration visible at its use, independently of declaration order within
  the module. (S2, S3, S22, S24)
- **Binding** — A lexical binding associates a name in scope with what it
  denotes, and a pinned platform or package ABI binding supplies the external
  signature against which a reachable `extern` declaration is checked for a
  target. (S8, S10, S21, S25, G6, G11, G12, J9)
- **Shadowing** — Shadowing occurs when a declaration would hide another
  binding of the same name in overlapping scopes. (S25, B3)
- **Import-cycle witness** — A cyclic-import error identifies a chain of direct
  imports leading back to a module already on that chain. (S21, S23, D2)
- **Prelude** — The prelude consists of the built-in function, type and module
  names that a declaration may not shadow in unqualified lookup. (B3, K26)
- **Build plan** — A package's `build.plan.json` names the package, its inputs,
  its products and the platforms and toolchain with which they are built. (G4,
  G5, J1, J2)
- **Declared target** — A declared target is an architecture, operating system
  and ABI combination listed by ID in the build plan. (G1, G5, J5, J7)
- **Checked arm** — An `if` or `match` arm is checked for a declared target
  unless the arm or an enclosing arm is excluded because successful evaluation
  of a target-dependent constant condition or subject selects another arm, with
  target dependence determined from pinned target constants and layout queries
  as G10 specifies. (G9, G10) Thus ordinary `if false` alone excludes nothing
  from checking, and evaluation that traps excludes nothing.
- **Resolved use** — A resolved use is a reference that checking binds to an
  import or a named local on at least one declared target, including in test
  code. (S21, S25, S27, S37)
- **Incomplete coverage of uses** — Checking reports incomplete coverage when
  code checked on no declared target could contain a use relevant to the
  unused-name or test-only-import rule. (S27, S37, X26)
- **Command** — A toolchain command is an operation invoked as `pert
  <command>`, such as `check` to validate the program and `fmt` to format or
  check formatting. (X12, X13, X27)
- **Result envelope** — A command's result envelope records its outcome,
  identities, diagnostics and evidence, rendered as one JSON result with
  `--json` or as compact text by default. (X15, X16, X17, X18, V1)
- **Diagnostic error** — An error is a diagnostic whose severity prevents
  semantic success. (D2, D5)
- **Diagnostic report** — A report is a diagnostic whose severity permits
  semantic success even when it describes an unused local or an estimated cost.
  (D5, S27, Q11, Q12)
- **Configuration** — A build configuration is `debug` or `release`, which may
  differ in optimization and symbols while preserving the specified behaviour.
  (C16)
- **Project rule** — A project rule has a package-qualified ID and a predicate
  checked on every selected subject for a given target and configuration. (P1,
  P3, P7, P9)
- **Policy violation** — A project rule is violated for a certain member of its
  selection when its predicate is false. (P7, P19, P25)
- **Indeterminate rule** — Unknown facts can leave a rule undecided, for
  example when its predicate is unknown for its only certain subject, and the
  checker reports an error under the rule's ID. (P8, P22, P23, P24, P25)
- **Mechanical fix** — A unique specified rewrite satisfying D10 is offered
  after its D9 preview removes the cited cause without a new error and is
  applied atomically to matching snapshots (V18).
- **Canonical source** — A parseable source file subject to formatting is
  canonical when formatting it produces identical bytes, with marked fixture
  files handled separately as verbatim. (S5, M27, M28, M30)
- **Attribute** — An attribute is a built-in annotation written `@name` or
  `@name(arguments)` at a permitted declaration or function-type position.
  (S31, Y7, K22, K24)
- **Match subject (scrutinee)** — The expression examined by a `match` is
  evaluated once to select its arm. (S16, F1)
- **Pattern binding** — When an enum alternative carries values, a name in its
  pattern binds the corresponding value inside the selected arm, with shared
  arms requiring identical binding names, types and ownership modes across
  alternatives. (S16, F1, F4, Y14)
- **Exhaustive match** — An exhaustive match covers every possible subject
  value, listing every variant explicitly for an enum and permitting several
  variants to share an arm. (S16, S17, Y14, Y15)
- **Wildcard** — As a whole pattern, `_` can match the values left unmatched
  after literal arms and is an error as an arm of a match on an enum. (S2, S16,
  S17)
- **Discard** — The statement `_ = expr;` explicitly sets aside the value of an
  expression where that value may legally be ignored. (S28, F8, E5, E6)
- **Discard binding** — In `for`, a variant payload, `split_write`, `as task`
  or `else (err)`, the bare `_` may occupy a binding position only where the
  value may legally be ignored and all handling and join obligations are
  preserved. (F4, F8, F12)
- **Test-only import** — An import preceded by argumentless `@test` binds its
  module only inside the test functions of the module that contains the import
  and contributes an import fact only in test plans. (Y7, X26)
- **Entry module** — A product's entry module declares `fn main` for an
  executable or supplies the exported functions and what they reach for a
  static library. (S32, J6)
- **Complete normally** — A path reaching the end of a non-unit function body
  cannot supply the required return by fall-through, while normal exits from a
  scope include fall-through, return, propagation, break and continue and carry
  the handling and cleanup obligations that apply to that exit. (S11, S15, E2,
  E4, O22)
- **Diverges** — An arm diverges at a control-flow join when it cannot continue
  there with a value, as with a legal `return`, `break` or `continue` arm of
  type `never`, while divergence of an execution denotes nontermination. (S12,
  S33, T24, I9, I18)
- **Value position** — A name is in value position when it occurs as a
  reference to a value in an expression, as with the element `x` in `[x]`,
  while the operand parsed as a type in `sizeof(x)` is a type position. (S37,
  T9, Y19, chapter 02 expression grammar)

## Grammar

- **Trivia** — Space, horizontal tab, LF, CRLF and line comments, including
  documentation comments, are trivia between source tokens. (S4, S6, Y1, Y2)
- **Contextual word** — A contextual word has identifier spelling and takes its
  special meaning in a specified grammatical position, as `from` does in a
  function result. (S2, Y9, Y12, Y18, Y25)
- **Identifier terminal (`id`)** — The grammar's `id` matches an identifier
  token. (S2, Y1)
- **End terminal (`EOF`)** — The `EOF` terminal marks the end of the input
  after the file's declarations. (S7, Y1, Y2)
- **Type argument** — A type argument supplies a type in angle brackets to a
  parameterized built-in type or to an unqualified built-in call whose
  signature takes an explicit type argument. (Y8, B4, Y18, K3)
- **Parameterized call head (`genericHead`)** — This grammar terminal matches
  exactly one of the unqualified built-in names whose signature takes an
  explicit type argument. (B4, Y18, K3)
- **Place** — A place has the form of a path or parenthesized place with
  optional field or indexing selections and must identify storage when used
  for an assignment, a loan or an explicit move, with O38 specifying the
  additional move-operand requirements. (Y13, Y23, O10, O18, O38)
- **Place projection** — A place projection selects storage through a place, as
  in a stored field, an indexed element, the whole-array form `a[..]` or a
  buffer's byte-storage form `b.bytes`. (Y23, O14, O18)
- **Parameter mode** — A plain parameter receives a value, a `read` parameter
  borrows shared access and a `write` parameter receives exclusive access to
  storage the caller may lend for writing. (O8, O9, O10, Y10)
- **Function signature** — A function signature gives the parameters and their
  types and modes, the result type, and any required result origin and
  contracts. (S7, T25, Y9, Y10)
- **Policy file** — A policy file is a file listed by a package's plan that
  begins with its fact-schema version and contains selectors, project rules or
  exemptions. (P1, P2, P3, J35)
- **Policy witness** — A policy violation is witnessed by a distinct edge whose
  row makes a top-level negated existence test false or by the subject for a
  false conjunct that no row explains. (P9, J31, J33)
- **Witness ID** — The stable ID of a policy violation is the canonical text
  naming its edge or subject, with the assumptions appended as a JSON string
  when otherwise identical trust edges differ in those assumptions. (P9, J31,
  J32, J33)
- **Required contracts of a function type** — A required contract is a
  guarantee demanded by the destination function type, written `@noalloc
  fn(...)` for the allocation guarantee, whose conversion requires verified or
  explicitly trust-dependent evidence. (Y10, T25, C5, C6)

## Types and layout

- **Unit** — Unit, written `()`, has exactly one value and size zero. (T24)
- **Never** — The type `never` has no values and can end any expression path,
  including an arm that transfers control instead of yielding a value. (T24,
  S12, S33)
- **Fixed-width integer** — A fixed-width integer has the signed or unsigned
  type indicated by `i` or `u` and a width of 8, 16, 32 or 64 bits. (T1, E16)
- **Pointer-width integer** — The types `isize` and `usize` have the target's
  pointer width, and lengths and indices have type `usize`. (T1, T5)
- **Literal suffix** — An explicit suffix fixes the type of a numeric literal,
  while an unsuffixed numeric literal needs a unique type from its context.
  (T2, Y3, Y5)
- **Nominal type** — Each struct or enum declaration introduces its own
  distinct type. (T20, T27, T31)
- **Enum variant** — A variant is one of the alternatives declared by an enum,
  exactly one of which is active in a value of the enum. (T20, T22)
- **Payload** — A payload consists of the values carried by an enum variant and
  can be bound when that variant is matched. (T20, T22, S16, F1)
- **Fieldless enum** — A fieldless enum has no variant with a payload and may
  specify an unsigned integer representation assigning a distinct representable
  value to each variant. (T20, T21)
- **Discriminant** — In structural equality the discriminant distinguishes
  which variant of an enum value is active, and in a fieldless enum with an
  explicit unsigned integer representation each variant has a unique,
  explicitly assigned integer discriminant representable by that type. (T20,
  T21, E26, E27)
- **Option** — `Option<T>` represents the presence of a value as `Some(T)` and
  its absence as `None`. (T6, T22, E6)
- **Result** — `Result<T, E>` carries either a success value as `Ok(T)` or an
  error value as `Err(E)`. (T22, E1)
- **Array** — An array `[T; N]` owns a sequence of elements of type `T` whose
  length `N` is a constant of type `usize`. (T9)
- **Slice** — `Slice<T>` is a dynamically sized contiguous sequence of elements
  of type `T`, and `Bytes` is the built-in spelling for `Slice<u8>`. (T10, T26)
- **Text** — `Text` consists of valid UTF-8, with no implicit normalization,
  and a text literal supplies immutable bytes with program lifetime. (T8, T14,
  B1)
- **View** — A `View<S>` is an immutable validated borrow of a sequence whose
  backing storage must remain valid through its last dependent use. (T12, O16,
  O20, O21)
- **UTF-8 boundary** — A valid start or end offset for a text slice lies
  between complete UTF-8 encodings of Unicode scalar values or at either end of
  the text. (T8, T13, T14, B7, Y6)
- **Storage origin** — A view's origin identifies the storage from which it was
  derived, including when a further view is made by slicing it. (B1, O16, O19)
- **Static origin** — The origin `static` denotes storage, such as a text
  literal, whose contents cannot change and whose lifetime is that of the
  program. (B1, O32)
- **Return origin** — A result containing views declares one parameter or
  `static` as its origin, and a view from static storage also satisfies a
  declared parameter origin. (T12, B1, Y9, O19)
- **Function value** — A named free function supplies a value of a matching
  function type that includes parameter modes, return origin and required
  contracts. (T25, Y10)
- **Layout query** — `sizeof(T)`, `alignof(T)` and `offsetof(T, field)` give
  target-specific `usize` constants for size, alignment and accessible field
  offset where their type requirements hold. (T17, K12)
- **Pinned target constant** — The built-in constants `target::os`,
  `target::arch` and `target::abi` have the enum values fixed for the target
  being checked. (G8, G27, I19)
- **Constant expression** — A constant expression uses the forms permitted for
  evaluation at compile time, evaluated on the declared target with its
  constants, widths, layout and arithmetic. (T29, I19)
- **Definitely initialized** — A local is definitely initialized at a read when
  it is initialized on every path reaching that read, including loop
  back-edges. (T30, O6)
- **Cost report** — A cost report records a static estimate, a measured event
  or an unknown quantity together with its target, configuration and evidence.
  (T19, C11, C12, C13, C14)
- **Constructor** — A value constructor forms a struct from its fields or an
  enum variant from its declared payload, and a type constructor such as
  `Result<T, E>` forms a type from its arguments. (Y14, Y21, T20, T22, T28,
  T29) E8 uses "constructor's signature" for the operation that acquires
  storage.
- **Aggregate** — An aggregate groups values as struct fields, array elements
  or the active payload of an enum, including the `Option` and `Result`
  variants. (T9, T20, T22, O20, O34, E4)
- **Required constant evaluation** — Required constant evaluation computes an
  expression where the rules demand a compile-time value, such as an array
  length, under the target's widths and layout, and diagnoses an invalid
  evaluated operation at that operation. (T9, T29, I19, B10, Q5)
- **Sized type** — A type with a finite size and alignment for a declared
  target under T32.
- **Scalar** — A language scalar is an integer, float, Boolean, character or
  unit value; A31 and the intrinsic signatures give their own operand sets
  (T33).
- **C-compatible field type** — A type permitted in a target's C-layout struct
  by T16.

## Ownership

- **Implicit copy** — An ordinary use by value copies a Boolean, numeric
  scalar, character, unit, fieldless enum, function value, view, raw data
  pointer or C function pointer without a `copy` call. (O1)
- **Move** — Passing or assigning a named value that does not copy implicitly
  uses `move(place)` and makes the original place unreadable until wholly
  reinitialized. (O4, O5, O6)
- **Shared loan** — A shared loan borrows storage for reading and may overlap
  other live loans only when all are shared. (O8, O12, O13)
- **Exclusive loan** — An exclusive loan lends writable storage to one
  borrower, and a parent loan cannot access a part while it is lent again. (O8,
  O10, O13, O15)
- **Mutable storage** — Mutable storage is a `var` local, storage lent through
  a `write` parameter or a name bound by `split_write`, or a field, element or
  buffer-byte place within any of these. (O15, O35)
- **Loan lifetime** — A loan lasts through its last reachable use, including
  uses through loans derived from it and uses of copies of a view. (O3, O12,
  I5)
- **Overlapping places** — Distinct struct fields are independent places, while
  the checker treats independently computed slice indices as overlapping. (O13,
  O14)
- **Buffer** — A `Buffer` uniquely owns a fixed-length sequence of bytes and
  exposes its storage as `b.bytes`. (T28, O18, O27)
- **Allocation failure** — A failed request for positive-size buffer storage
  returns `Err(AllocError::Unavailable)`, with `copy_bytes` preserving its
  source. (E8, O27, O30, K10)
- **Allocator identity** — A nonempty buffer carries the identity of the
  allocator and the metadata needed to release its storage exactly once through
  that allocator, without granting permission to allocate. (O28, G19, F6)
- **Type with cleanup** — For scope exits, replacement and control-flow joins,
  a type has cleanup if it is a `Buffer`, a handle used to wait for a spawned
  thread, a native handle with intrinsic release, or a struct, positive-length
  array or enum recursively containing such a type. (O7, O22, O23, O24, O34)
- **Owner** — An owner holds a value, including a whole aggregate or a `Result`
  whose handling obligation it carries (O5, E4, E30), with the narrower meaning
  of an initialized value of a type with cleanup in the release rules (O34),
  while a fact row's `owner` identifies its module or declaration (P11) and a
  fixture's owner is its package (J21, J22).
- **Normal scope exit** — Falling through, returning explicitly or through `?`,
  breaking and continuing are normal scope exits that release initialized
  owners after transferring any outgoing value. (O22)
- **Release site** — A release site is a point at which the program may release
  an initialized value implicitly or performs its cleanup immediately by an
  explicit `drop(move(x))`. (O22, O24, O25, O26, F2)
- **Duplicable** — Explicit `copy` duplicates a value recursively only when
  every component of every variant permits it and none is an owner, an
  exclusive loan, a host-issued permission or a `Result` still requiring
  handling. (O2, E4, A3)
- **Ownership mode** — For a payload binding the ownership mode is how the
  selected arm receives it, by implicit copy or shared loan when a named place
  is matched without `move`, and by transfer when a moved value or fresh
  temporary is matched. (Y14, F1, O5)
- **Borrow** — A borrow lends shared or exclusive access to a value without
  transferring ownership, with the access tracked as a loan through its last
  reachable use, including derived loans, and stored or escaping access subject
  to the view rules. (O8, O9, O12, O13, T23)
- **Escape** — A value escapes when it can be used outside its originating
  scope or invocation, as with a returned view whose origin must support its
  uses, while a join handle is confined to its parent scope. (T23, O19, O20,
  O29, H2, H3)
- **Derived loan (reborrow)** — A reborrow takes borrowed access to all or part
  of an already borrowed place, keeping the original loan live through the
  derived uses and preventing an exclusive parent from touching the reborrowed
  part while the reborrow is live. (O12–O15)
- **Fresh temporary** — An owned result created during expression evaluation
  that can transfer directly under O4 and O36.

## Errors and arithmetic

- **Recoverable error** — A function returns a recoverable error as the `Err`
  variant of its `Result<T, E>`, with the original error value of type `E`
  unless it explicitly constructs a different one. (T22, E1, E2, E3)
- **Handling obligation** — On each normally completing path, a received or
  constructed `Result` must be handled by an exhaustive match on the owned
  value, returned on its error path using `?`, or transferred with the
  obligation to another owner, including inside an aggregate. (E4, E5, E30)
- **Propagation** — For `x?`, the function evaluates `x` once and either
  continues with its `Ok` payload or immediately returns its original `Err`
  payload in a `Result` of the same error type. (E2)
- **Trap** — A trap is an executed language failure of a specified kind that
  terminates the process without unwinding or cleanup and has a build-linked
  kind and source span. (E9, E11, B10)
- **Abnormal host outcome** — Stack exhaustion, a host kill, a fault in trusted
  code or external resource termination is an abnormal host outcome with no
  portable source location or cleanup guarantee. (E14, X24)
- **Standalone execution ABI** — For a standalone executable, `main` returns a
  `u8` process status and a trap terminates through `SIGABRT` on Linux or macOS
  or the reserved process code `0xE0000001` on Windows. (E12, A7, G21)
- **External test runner** — The external test runner creates a separate
  process for each runtime test and supplies only the host permissions that the
  test declares. (X4, X11, A9)
- **Build-linked trap evidence** — Data associated with the compiled build
  identifies the executed trap kind and its source span even in optimized code.
  (B10, E11, X7)
- **Expected-trap test** — A test designated to expect a trap passes only when
  its child process supplies the matching termination and compiler-identified
  evidence of the trap kind and site after test entry. (E13, X7, X11)
- **No-allocation contract** — `@noalloc` promises that no covered execution
  requests fresh dynamic storage, including on failure, in cleanup or in work
  done before a trap terminates the process. (C1, C2, E7)
- **Structural comparison** — Structural comparison is `==` or `!=` on a
  struct, enum, array, `Option` or `Result` whose parts all support equality,
  borrowing both operands, comparing discriminants before active payloads,
  short-circuiting in declaration or index order and ignoring padding. (E26,
  E27)
- **BoundsError** — `BoundsError::InsufficientRange` is the sole variant of the
  error returned when an endian load or store cannot fit its full width at the
  given offset. (E29, B11)

## Authority and the C boundary

- **Grant** — A grant is the immutable permission a host-issued capability
  carries for operations and resources, and the term also denotes the
  capability value supplied to an entry point or an operation requiring that
  kind. (A3, A4, A7–A9, A27, H1)
- **Authority kind** — An authority kind names a distinct opaque built-in type
  and is named in the signature of a privileged standard operation that
  requires it. (A1, A27)
- **Capability** — A capability is an opaque, host-issued value with an
  immutable grant that safe code may borrow, move or store under the ordinary
  ownership rules. (A3)
- **Reachable authority** — The authority reachable through a parameter
  includes the kinds held through its fields, every possible variant and its
  resource handles, including behind private types or views. (A5, A26, P11)
- **Launcher** — The launcher is the role that supplies the grants declared by
  `main` by type, with an unavailable optional grant supplied as `None` and a
  missing required grant causing launch failure before entry. (A7, A8, A27)
- **Optional grant** — A grant declared by value as `Option<K>` in `main` or a
  test is supplied as `None` when unavailable. (A7, A9, A27)
- **Trusted body** — A function body marked `@trusted` may perform raw-memory
  and unchecked operations under its declared obligations and otherwise retains
  ordinary evaluation, arithmetic, trap and cleanup rules. (A11, A16, I12)
- **Caller obligation** — A call of an `@unsafe_call` function requires its
  declared precondition, which a Pert caller must satisfy in a trusted body or
  a foreign caller must satisfy at an exported entry. (A12)
- **Safe signature** — A safe signature lets a caller invoke a wrapper that
  itself establishes the preconditions of the unchecked or foreign operation
  inside it. (A11, A12)
- **Foreign declaration** — An `extern(C, "symbol") fn` declaration gives the
  signature, caller obligations and required authority of a function called
  through the C ABI. (A13, A14, A19)
- **Trusted site** — A trusted site is a trusted declaration, primitive
  unchecked operation or foreign call site for which the query gives the kind,
  stable source identity, obligations and assumed contracts. (A17, D19, P11)
- **Site ID** — The stable source identity of a trusted site is its owner
  and kind, with an index for a primitive unchecked operation or foreign
  call site. (A17, A32, A33)
- **Trust assumption** — A declared basis such as `@assume_noalloc` on a
  foreign function contributes a named assumption to dependent proofs. (A15,
  C4, C8, C9, I11)
- **Raw data pointer** — `RawPtr<T>` is a nullable data pointer confined to the
  signatures and bodies of `@trusted`, `@unsafe_call` and `extern`
  declarations. (A16, A19)
- **Allocation provenance** — A pointer supplied under a foreign obligation
  designates the host allocation it was supplied with and retains that
  allocation across a copy or offset. (A28, A30, I10)
- **Memory validity** — Memory validity requires the allocation liveness,
  range, alignment, provenance and initialization appropriate to the trusted
  operation being performed. (I10, A28, B9) B9's separate read, write and
  exclusivity preconditions still apply.
- **Borrowed output** — A borrowed byte-range output at the C boundary is
  represented by a pointer and a `usize` length and has a documented storage
  origin, invalidation conditions and permitted aliasing. (A21)
- **C export** — A function marked `@export("symbol")` exposes exactly that
  unmangled C name and receives no implicit authority. (A10, A18)
- **C callback** — A callback uses an explicit C function-pointer signature and
  a separately supplied context pointer with documented lifetime, threading and
  authority. (Y11, A19, A23)
- **Scalar identity leaf** — This C export takes exactly one permitted integer,
  float, data pointer or callback pointer by value and does nothing but return
  the parameter with the identical type. (A19, A25, A31)
- **Trusted boundary** — A trusted boundary is a point where safe execution
  relies on a declared trusted obligation, such as a body permitted to perform
  unchecked operations, a precondition placed on its caller or a foreign call's
  ABI obligations. (T22, A11–A14, A16, I9–I12, H13)
- **Safe code** — Safe code uses the checked language operations and may invoke
  a safe signature whose wrapper establishes the preconditions of its unchecked
  operations, with the execution guarantees depending on trusted dependencies
  meeting their declared obligations. (A3, A11, A12, I9, I10, H13)
- **Trusted external ABI assumption** — The explicit basis on a project-defined
  foreign declaration for relying on its C ABI on a target where no binding
  supplies its signature (A15, G11).

## Threads

- **Worker** — A worker is a named free function started on a reserved native
  thread after its arguments have been evaluated and transferred by the
  initiating thread. (H1, H2)
- **Thread reservation** — A spawn reserves one native thread before evaluating
  any worker argument and takes only its failure block if reservation fails.
  (H1, H2)
- **ThreadError** — `ThreadError::Unavailable` is the single variant bound on a
  failed thread reservation. (H1, K26)
- **Join handle** — Successful spawn binds one handle in the parent block that
  can be consumed there to wait for the worker and transfer its exact return
  value once. (H2, H3, H4)
- **Implicit join** — A remaining worker returning unit is joined before its
  borrowed storage is released on a normal parent exit, or immediately if its
  unjoined handle is explicitly dropped. (H4, H17, H22)
- **Transferable** — A transferable type can cross from one thread to another
  by ownership under the structural classification of its components. (H7, H8,
  H9, H11, H12)
- **Shareable** — A shareable type can be borrowed across threads through
  shared access, with the referent of a loan sent to a worker remaining live
  through its join. (H7, H8, H9, H11)
- **Conflicting access** — The loan rules identify an access incompatible with
  a live loan or view, such as a write overlapping a live view (O13, O21, O33,
  Q4), and the thread rule excludes unordered accesses to overlapping storage
  when at least one writes and either is non-atomic, provided trusted
  boundaries satisfy their contracts (H13).
- **Atomic cell** — `AtomicU32` is a shareable cell created by `atomic_u32`
  whose concurrent accesses use the specified atomic load, store and fetch-add
  operations. (H14, K16, K17)
- **Atomic ordering** — Each atomic operation takes a compile-time
  `AtomicOrdering` constant from that operation's permitted set, with the
  semantics of the C++20 orderings it names. (H15, H16, K16)
- **Test deadline** — A runtime test has a finite recorded deadline enforced by
  the external runner, and a timeout terminates its isolated process without
  returning a live loan. (X11, J11, H19, H20)

## Evaluation and the typed IR

- **Typed intermediate representation** — Before optimization, the
  target-specific representation has typed block parameters, ordered operations
  and explicit terminators and preserves types, storage operations, effects,
  trap sites and their source origins. (I7, I8)
- **Source provenance** — Operations in the typed representation retain their
  source origins so that observations such as an executed trap can identify
  their source site. (I7, I14, I18)
- **Observable behaviour** — Within one thread the implementation preserves
  observable I/O, atomic synchronization, ownership-visible cleanup and the
  first executed trap with its kind and site, with ordering across threads
  governed by the memory model. (I14, I15, F7)
- **Undefined execution** — Only a trusted operation violating a specified
  primitive precondition can introduce undefined execution, including
  violations of memory or value validity, aliasing, synchronization, or the ABI
  and control-transfer obligations of foreign calls and callbacks. (I9, I10,
  I11, I12)
- **Optimization assumption** — Lowering may use an overflow, alignment or
  no-alias assumption only where it is established for that operation. (I11,
  I16)
- **Reference interpreter** — The reference interpreter executes the
  pre-optimization typed representation of the designated deterministic subset
  on explicit inputs. (I20)
- **Differential fixture** — A differential fixture compares typed return
  values, ordered effects, cleanup and the first trap from the I20 reference
  interpreter and from native `debug` and `release` execution on the fixture
  inputs. (I20, I22, I23)
- **Corresponding live region** — In a differential fixture, backing storage
  corresponds across executions when the fixture pairs the input or allocation
  occurrence that supplied it. (I22, I23)
- **Specification fixture** — Until the I20 reference interpreter exists, a
  specification fixture is reported as such and cannot count as a completed
  differential run. (I20)

## Intrinsics and attributes

- **Pinned toolchain** — A plan selects a logical toolchain name whose lock
  entry identifies its components by immutable digests. (G6, B12, J9, J16, J18)
- **Intrinsic** — An intrinsic is a built-in operation whose table entry gives
  its source spelling, signature and applicable execution, allocation and
  authority contracts. (B5, K2, K3, K11)
- **Slice result metavariable (`R`)** — In the checked-slice signature, `R` is
  `Slice<T>` for an array or slice of `T` and `Text` for text, using the
  underlying type and storage origin for a view input. (B7, K6)
- **Raw-data element metavariable (`E`)** — In the `raw_data` signature, `E` is
  the element type of an array or slice or `u8` for text or buffer bytes. (B9,
  K13)
- **Allocation-free summary** — A compiler-specified allocation-free summary
  states that the operation satisfies the no-allocation contract for the
  purposes of static checking. (B8, C1, C3, C7)
- **Constant eligibility** — An intrinsic marked eligible for constant
  evaluation may be used with constant operands under the evaluation rules of
  the declared target. (T29, I19, K2)
- **Standard-library query** — The offline command `pert query std` takes a
  qualified name and returns the pinned declarations, signatures, contracts,
  documentation and examples for it. (X27, D16, K2)
- **Callable standard OS operation** — A standard operating-system operation
  can be claimed as supported only if the tool provides its callable signature
  through `query std`, independently of whether an internal adapter exists.
  (B5, K21)
- **Required observation** — A required observation is the result prescribed
  for a conformance probe, such as the formatter output for the `ping` probe
  including its final LF. (Chapter 18 probe table after M30, specification
  README "Other normative text")

## Targets, plans and inputs

- **target** — An architecture, an operating system and an ABI, named by a
  target ID. (G1)
- **host** — The toolchain host is the machine running the toolchain; the
  program host is the environment that issues capabilities or the process
  embedding an exported call. (G13, V10, A3, A10, A24)
- **dependency** — A package that a plan names under `dependencies` by its
  local name and its path. (G7, J4)
- **lock file** — The `build.lock.json` beside the root plan, which records the
  digests of dependency contents, target descriptors, bindings and toolchain
  components. (G6, J15, J16)
- **digest** — The SHA-256 of the specified bytes, written `sha256:` followed
  by 64 lowercase hexadecimal digits; the digest of a file is that of its
  bytes. (X28, J20)
- **input hash** — The input hash is the J20 tree digest over the root plan and
  lock, each resolved package's plan, Pert source and binding files, and the
  root package's listed policies, files under its listed fixture directories,
  declared test inputs and benchmark fixtures, with each logical path counted
  once. (V6)
- **toolchain identity** — The toolchain identity is the digest of the V8
  record of the names and digests of the pinned toolchain components. (J18, V8)
- **plan ID** — The plan ID is the digest of the V7 record containing the input
  hash, toolchain identity, policy identity or `policy none`, and an ordered
  line for each declared target with its floors, features and descriptor. (V7,
  V11)
- **Toolchain manifest** — The installed component-name-to-directory mapping in
  `components.json` verified under J18 and J37.

## Project rules

- **policy** — The selectors, rules and exemptions of the policy files that a
  plan lists. (P1, P3)
- **project rule ID** — A project rule ID names a rule in its package, is
  qualified as `package::name` in policy identities and violation results, and
  uses the local identifier in that package's fixture mapping and marker
  `rule=` field. (P1, J10, J29, J35, Q7)
- **selector** — A policy selector is a `select` declaration over `Module` or
  `Decl` rows, optionally filtered by a predicate; a command selector is an
  argument identifying what that command acts on. (P3, P8, X9, D18)
- **policy fact** — A policy fact is a row of `Module`, `Decl`, `Param`,
  `Import`, `Call`, `Contract` or `Trust` for a plan, target and configuration.
  (P9, P11)
- **policy subject** — A policy subject is a `Module` or `Decl` row whose
  certain or possible membership matters when a rule checks its selector. (P3,
  P7, P8, P25)
- **certain member**, **uncertain member** — A certain member is a row known to
  belong to the selector's result; an uncertain member is a row whose selector
  predicate evaluates to `unknown`. (P3, P8, P25)
- **site** — A site is a location of an occurrence such as a call, trap or
  release, and the `site` field of an `Import`, `Call` or `Trust` row
  identifies its source occurrence, which resolves to a byte span. (O9, B10,
  O26, P11, P12, J33)
- **policy witness edge** — A predicate traverses a relation named `imports`,
  `params`, `calls`, `contract` or `sites` from a subject to its rows, and for
  a witness the rows of one table agreeing in all fields other than `site` form
  one edge retaining every distinct site span. (P4, P7, P12, P24, J33)
- **`SITE`** — `SITE` is the operand after `at` in an exemption, written in the
  J32 form for an edge or for the subject itself. (P17, J31, J32, J34)
- **exemptible** — Declared so in its `rule` statement; an exemption can cover
  a violation only of an exemptible rule. (P3, P17)
- **fixture** — A rule or compile fixture is a directory outside its owning
  package's source root containing its own plan and sources; a benchmark
  fixture is the benchmark's input file, and a declared test input enters the
  plan by path and digest. (J21, J22, J13, X3, J12)
- **pass fixture**, **fail fixture** — A rule's pass fixture must complete on
  every fixture target without an error, with the rule satisfied and at least
  one certain member, and its fail fixture must complete on each target with
  exactly its expected errors and the violation designated by its witness
  label. (P16, J24, J25, J30)
- **Assumptions of a Trust row** — The directly relied-on foreign declaration
  and allocation or ABI bases recorded per target under P26.

## Costs and benchmarks

- **fresh dynamic storage** — Requests for fresh dynamic storage include
  positive-size allocation attempts, even failed ones, and arena reservations;
  fixed automatic frames, caller-owned storage and the zero-length `Buffer`
  path are among the cases C2 permits. (C1, C2, O27)
- **benchmark equivalence margin** — For a benchmark, the margin is the plan
  ratio `m > 0` for which the two builds count as equivalent when the entire
  95% paired bootstrap interval for time ratio A/B lies in `[1/(1+m), 1+m]`.
  (J14, C21, C28)
- **Effective flags and checking options** — The resolved ordered phase options
  and the settings relevant to checking, respectively (C29, P16, V9).
- **Measured pair** — One timed batch from each build at the same index of the
  two sample arrays after warm-up (C20, C30, V22).
- **Benchmark protocol** — The resolved workload and measurement settings that
  must match under C20, with the paired procedure of C30.
- **Cost-witness site order** — The lexicographic source-site order selecting
  among equal-length cost witnesses (C10).
- **Performance-claim limit** — A preregistered acceptance condition for the
  specified measured throughput or allocation quantity (C26).
- **Trap-site evidence** — A static estimate of the sites in a function and its
  callees that may cause an E9 language trap, with one status and at most one
  witness. (C33–C45, D25, V32)
- **Analyzed definition** — An ordinary-view Pert function definition in a
  resolved package for which checking on the selected target established the I7
  body and which did not fail checking under P24 and P30. (C33, C38, D26, D27,
  X29)
- **Candidate site** — One source operation paired with one applicable B10 trap
  kind before the removals of C35 and C36. (C34, C49)
- **Retained site** — A candidate site remaining after C35 and C36.
- **Unavailable edge** — For trap-site evidence, a reached call with no usable
  Pert body under C38, including a foreign call and an indirect call not
  resolved under C32.
- **Function summary** — For trap-site evidence, the set of retained sites and
  unavailable edges reachable from the definition by zero or more C38 and C44
  call edges. (C37)
- **Terminal** — The last step of a nonempty witness, identifying the site,
  assumption or unavailable guarantee that explains the selected status. (C10,
  C40, C45, C47)
- **Compiler-generated adapter** — Code supplied by the implementation to
  transfer control across an ABI, startup, platform-service or thread boundary,
  excluding the body of a function defined in Pert source. (C8, G15, G21, H19,
  C44)

## Tests, commands and results

- **runtime test** — A runtime test is a uniquely named module-level function
  marked `@test` that returns unit and is compiled only in the test plan. (X1)
- **test ID** — The package, module path and function name of a test, written
  as a declaration path. (X2)
- **command outcome** — The value of a result that states how the command ended
  and fixes its exit status; an item and a stage have outcomes of their own.
  (V4, X14, X10, G14)
- **product/target stage** — One of check, object emission, link and execution,
  recorded separately for each product and target. (G14, X23)
- **artifact** — A product/target stage's artifact is the file it produces,
  identified by its file digest when that evidence is available. (G14, V13)
- **Discovered suite** — The runtime tests and listed compile fixtures of the
  plan's own package selectable under X9.
- **Test plan** — The resolved plan with all root-package test declarations and
  test-only imports included for running or discovering tests (X29).

## Diagnostics

- **diagnostic** — A diagnostic records a code, severity, target and message
  for a finding, with a primary span where it exists, related evidence and a
  project rule ID where applicable. (D2, X20, Q13, V30)
- **occurrence** — One recorded diagnostic, for one target and one
  configuration. (D2, V16)
- **code** — The identifier of a built-in diagnostic, of the form
  `DOMAIN.NNNN`, whose meaning never changes. (D1, Q22)
- **domain** — In a diagnostic code the domain is the prefix before the dot,
  while the domain of an intrinsic or attribute table row is the set of types
  or arguments that row admits. (D1, Q22, K3, K22)
- **advice** — Diagnostic advice is guidance attached to an occurrence,
  including a repair that does not qualify as a mechanical fix, with its cost
  impact identified. (D4, D10, D17)
- **Declaration ID and function identity** — The qualified,
  source-location-independent names assigned by D23, with a function identified
  by its declaration ID.
- **Failure fingerprint** — The within-build identifier of an internal failure
  class at a stage (D22).

## Formatting

- **verbatim input** — A file that holds a fixture marker, which `fmt` never
  rewrites. (M30, J26)

## Terms whose meaning the rules do not yet fix

Each entry says what is open. None is defined here: a definition would
decide what the rules leave undecided.

- **Validity of foreign value representations** — Trusted operations must
  preserve value validity, but the rules do not give a universal test for
  arbitrary foreign bit patterns as values of every type. (A19, A20, I10, I13)
- **Foreign-operation test double** — I20 requires a declared
  replacement or an unavailable result for an unsupported foreign
  operation, and the rules leave open how a differential fixture
  declares and binds the replacement for the reference and native
  executions and supplies or replays its typed results, effects on
  corresponding live regions, ordered effects and cleanup. (I20, I22,
  I23)
- **binding file** — Bindings supply target-specific external signatures
  for checking, and the lock pins plan-listed package binding files by
  logical path and platform bindings through their target trees. The
  portable file grammar and encoding of normalized ABI signatures
  remain open, as does how a platform catalog establishes complete
  signature evidence. (G11–G13, J9, J16, J19, J20)

## Defined in their chapter

- Chapter 02: `list(X)` and `items(X)` are expanded in "Reading the grammar"
  before the productions use them; Y11 gives the boundary contract of a C
  callback: its parameters and result obey A19, the parameters are by value,
  and the separately supplied context has the obligations of A23.
- Chapter 03: "Distinct type" is introduced as a single-field struct with
  explicit construction and field access in T27.
- Chapter 05: The `OP` in the wrapping, saturating and checked arithmetic
  notation is instantiated by the operations listed at E17.
- Chapter 06: The bounded foreign byte sequence meant by "C string" is
  specified in A22.
- Chapter 09: The signature legend introduces `I`, `J`, `W`, `Z`, `F`, `T`,
  `S`, the angle-bracket convention and the `Trap`, `Cost`, `Const` and
  `Privilege` columns before their operation rows.

## Assumed vocabulary

Standard terms that this specification uses without defining them, with the
field each comes from and the rules that use it.

- UTF-8, byte order mark, Unicode scalar value and surrogate — Unicode
  Standard, used by S1, Y6 and T8.
- LF, CR, CRLF, horizontal tab and NUL — ASCII and Unicode control characters
  and line-ending conventions, used by S1, S4 and Y2.
- Terminal, nonterminal, production and EBNF — formal-language and parser
  notation, used by Y1, Y8 and Y12.
- Significand, exponent and radix — numeral notation, used by Y3, Y4 and Y5.
- Binary32, binary64, round to nearest even, NaN, signed zero and gradual
  underflow — IEEE 754 floating-point arithmetic, used by T3, E23 and E24.
- Two's complement, representable range and minimum signed value — integer
  representation, used by T1, T5, E16 and E18.
- Alignment, size, field offset, padding and byte order — data layout and
  target ABIs, used by T15, T16, T17, I13 and E29.
- ABI, C calling convention, unmangled symbol, object file and linker — C
  interoperability and platform toolchains, used by A18, A19, A25 and G20.
- Niche — data-type representation terminology for an encoding opportunity,
  used by T20 and I22.
- Control-flow graph, incoming edge, back-edge and dominance — compiler
  control-flow analysis, used by O6, O7 and I8.
- Block parameter, terminator, dominating definition and lowering — SSA-style
  compiler intermediate representations, used by I7, I8 and I16.
- Stack unwinding, process termination and native resource handle — language
  runtimes and operating systems, used by E11, E14, O34 and H11.
- Modification order, release sequence, synchronization, happens-before and
  sequential consistency — the C++20 atomic memory model invoked by H16, with
  Pert's start and join edges specified by H17.
- Little endian and big endian — byte-order terminology, used by E29 and B11.
- SHA-256 — cryptographic hash, named by X28 for every Pert content digest.
- Value type — ordinary type-system terminology for the type of a value, used
  by E1 for the error type `E` of `Result<T, E>`.
- JSON, as J1 and V1 use it for the plan, the lock and results.
- Monotonic time, as J11 uses it for deadlines.
