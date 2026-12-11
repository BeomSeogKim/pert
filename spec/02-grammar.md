# 02. Grammar

This chapter gives the lexical grammar and the syntactic grammar of a source
file.

## Reading the grammar

EBNF uses quoted terminals, sequence by adjacency, `|` for alternatives,
brackets for optional material and braces for repetition. `list(X)` expands to
`X { "," X } [ "," ]`; `items(X)` expands to `[ list(X) ]`. An empty list has
no comma. Lexical productions have no intervening trivia. Syntactic terminals
written as words match an entire token.

## Tokens

| Class | Members |
|---|---|
| Reserved words | `as break const continue else enum extern false fn for if import in let match move pub read return static struct true var while write` |
| Discard or wildcard | A single `_` |
| Identifier | S2 ASCII letter or underscore, then zero or more ASCII letters, digits or underscores, excluding reserved words and bare `_` |
| Literal tokens | Integer, float, character, text |
| Punctuation | `( ) [ ] { } , ; : :: . .. @ -> => ? = ! ~ + - * / % << >> & ^ \| == != < <= > >= && \|\| += -= *= /= %= <<= >>= &= ^= \|=` |
| Trivia | Space, horizontal tab, LF, CRLF, S6 line comments and documentation comments |
| End | End of file |

| Identifier spelling | Position with special meaning |
|---|---|
| `package`, `from`, `C` | Inside `pub(package)`; after a data type to introduce an origin; inside an external ABI header or as the argument of `@repr(C)`, respectively |
| `sizeof alignof offsetof` | Unqualified layout query in primary-expression position |
| `split_write`, `thread::spawn` | Exact unqualified name or exact two-component path, respectively, introducing an S35 statement |
| `Some None Ok Err` | The only permitted unqualified variant heads in patterns |
| Attribute names, argument keys and enum-like arguments | After `@`, before argument `=`, or in an argument position of the attribute signature table, respectively |
| Other prelude names | Identifiers resolved under B3, including types, intrinsic calls and the reserved modules; only the B4 intrinsic heads select angle arguments in expressions |

- **Y1.** The lexer validates the original bytes under S1, consumes the longest
  token at each position except for S36 at a type closer, discards whitespace
  and comments between tokens, and retains documentation and byte spans under
  S1 and S6.
- **Y2.** Outside quoted literals, `//` consumes all characters before LF, CRLF
  or EOF, including further slashes, and a line beginning with `///` after
  optional indentation is eligible for documentation under S6.

## Literals

```ebnf
dec       = "0" … "9" ;
bin       = "0" | "1" ;
oct       = "0" … "7" ;
hex       = dec | "A" … "F" | "a" … "f" ;
digits(D) = D { [ "_" ] D } ;
intSuffix = "i8" | "i16" | "i32" | "i64" | "isize"
          | "u8" | "u16" | "u32" | "u64" | "usize" ;
fltSuffix = "f32" | "f64" ;
int       = (digits(dec) | "0b" digits(bin) | "0o" digits(oct)
          | "0x" digits(hex)) [intSuffix] ;
exponent  = ("e" | "E") ["+" | "-"] digits(dec) ;
float     = digits(dec) ( "." digits(dec) [exponent] [fltSuffix]
          | exponent [fltSuffix] | fltSuffix ) ;
char      = "'" (charScalar | escape) "'" ;
text      = '"' {textScalar | escape} '"' ;
escape    = backslash (backslash | "'" | '"' | "n" | "r" | "t" | "0"
          | "u" "{" hex1to6 "}") ;
literal   = int | float | char | text | "true" | "false" ;
```

| Lexical symbol | Meaning |
|---|---|
| `charScalar`, `textScalar` | One Unicode scalar other than the respective closing quote, backslash, or a raw control character (U+0000 to U+001F, U+007F) |
| `backslash`, `hex1to6` | U+005C; one to six adjacent hex digits |
| Simple escape results in grammar order | U+005C, U+0027, U+0022, LF, CR, TAB, NUL |

- **Y3.** An identifier-start character or a decimal digit immediately after an
  otherwise complete numeric literal is a lexical error; an invalid digit or
  suffix is diagnosed at the numeral; a minus sign outside an exponent is a
  separate token interpreted under T2.
- **Y4.** A period enters a numeral only when immediately followed by a decimal
  digit, so `1..2` contains the range delimiter and `1.f` contains a field
  selection.
- **Y5.** Numeric values use mathematical integers or exact decimal
  significands and exponents before conversion to the T2 type, with floats
  rounded once under T3 and a finite literal outside the finite range of that
  type rejected.
- **Y6.** The Unicode escape decodes only scalar values in U+0000–U+10FFFF
  excluding surrogates, a character decodes to exactly one scalar, and text
  encodes the resulting scalars as UTF-8 without normalization or line
  continuation.

## Files, declarations and types

```ebnf
file        = { declaration } EOF ;
declaration = { attribute } (importDecl | [visibility] definition) ;
visibility  = "pub" [ "(" "package" ")" ] ;
importDecl  = "import" qualified ["as" id] ";" ;
definition  = fnDecl | externDecl | structDecl | enumDecl | constDecl ;
fnDecl      = "fn" id params ["->" type] block ;
externDecl  = "extern" "(" "C" "," text [","] ")" "fn" id params ["->" type] ";" ;
params      = "(" items(param) ")" ;
param       = id ":" [mode] type ;
mode        = "read" | "write" ;
structDecl  = "struct" id "{" items(field) "}" ;
field       = [visibility] id ":" type ;
enumDecl    = "enum" id "{" items(variant) "}" ;
variant     = id [ "(" list(type) ")" | "=" expr ] ;
constDecl   = "const" id ":" type "=" expr ";" ;
attribute   = "@" id [ "(" items(attrArg) ")" ] ;
attrArg     = [id "="] (path | literal) ;
path        = id {"::" id} ;
qualified   = id "::" id {"::" id} ;
binding     = id | "_" ;
type        = dataType [ "from" (id | "static") ] | functionType ;
dataType    = path [ "<" list(type) ">" ] | "(" ")" | "[" type ";" expr "]" ;
functionType = [ "@" "noalloc" | "extern" "(" "C" ")" ] "fn"
               "(" items(typeParam) ")" [ "->" type ] ;
typeParam   = [id ":"] [mode] type ;
```

- **Y7.** Attribute names, arguments and placement must match the built-in
  signatures of S31, C5 and X26, and the only attribute of an import is
  argumentless `@test`.
- **Y8.** A type path with angle arguments must resolve to a parameterized
  built-in of the required arity, and a discriminant or array length must
  satisfy T21 or T9 respectively.
- **Y9.** A `from` is permitted only in a function result, on a data type that
  holds a view, also inside a type argument; it binds to the immediately
  preceding data type, and a result that contains views names exactly one
  origin, a parameter of its own signature or `static`, under O19.
- **Y10.** In a function type a parameter can be named so a result origin can
  refer to it; matching compares parameter positions, modes, types, origin
  position or static origin, and required contracts under T25.
- **Y11.** The type `extern(C) fn(...)` denotes an A19 C function pointer,
  distinct from a Pert function value, with A23's context supplied separately
  under the boundary contract; each of its parameters and its result obeys A19,
  and its parameters are passed by value, without a mode.

## Statements and patterns

```ebnf
block       = "{" {stmt} "}" ;
stmt        = local ";" | "return" [expr] ";" | ("break" | "continue") ";"
            | ifStmt | matchStmt | whileStmt | forStmt | splitStmt | spawnStmt
            | "_" "=" expr ";" | expr [assignOp expr] ";" ;
local       = ("let" | "var") id [":" type] "=" expr ;
assignOp    = "=" | "+=" | "-=" | "*=" | "/=" | "%=" | "<<=" | ">>="
            | "&=" | "^=" | "|=" ;
ifStmt      = "if" expr block ["else" (block | ifStmt)] ;
whileStmt   = "while" expr block ;
forStmt     = "for" binding "in" expr [".." expr] block ;
matchStmt   = "match" expr "{" items(stmtArm) "}" ;
stmtArm     = patterns "=>" block ;
splitStmt   = "split_write" "(" "write" place "," expr [","] ")" "as"
              binding "," binding block "else" block ;
spawnStmt   = "thread" "::" "spawn" "(" expr "," path "(" items(arg) ")"
              [","] ")" "as" binding block "else" "(" binding ")" block ;
patterns    = pattern {"|" pattern} ;
pattern     = "_" | patLiteral | "(" ")"
            | variantHead ["(" list(binding) ")"] ;
patLiteral  = ["-"] int | char | "true" | "false" ;
variantHead = qualified | "Some" | "None" | "Ok" | "Err" ;
```

- **Y12.** At the start of a statement `if` and `match` select their statement
  productions even when followed after their closing brace by an operator, and
  each exact S35 head selects its statement production, while a qualified user
  function sharing the leaf name uses ordinary call syntax.
- **Y13.** For an assignment the parser first reads the expression before the
  assignment operator and requires it to have the form of a place, and S28
  checks any expression statement whose value is retained or discarded.
- **Y14.** Each variant alternative in a shared arm matches the same binding
  names with the same types and ownership modes, and a qualified or unqualified
  variant takes exactly the payload count of its declared constructor.
- **Y15.** The parser accepts the alternatives of the `patterns` production,
  and the checker requires every alternative in a shared arm with `|` to
  be a variant pattern under S17 (diagnostic `TYPE.0026` for a non-variant
  alternative), applies S16–S17 to coverage and applies F4 and F12 to
  payload bindings.

## Expressions, places and construction

```ebnf
expr        = orExpr ;
orExpr      = andExpr {"||" andExpr} ;
andExpr     = cmp {"&&" cmp} ;
cmp         = bitOr [("==" | "!=" | "<" | "<=" | ">" | ">=") bitOr] ;
bitOr       = bitXor {"|" bitXor} ;
bitXor      = bitAnd {"^" bitAnd} ;
bitAnd      = shift {"&" shift} ;
shift       = sum {("<<" | ">>") sum} ;
sum         = product {("+" | "-") product} ;
product     = prefix {("*" | "/" | "%") prefix} ;
prefix      = ("!" | "~" | "-") prefix | postfix ;
postfix     = primary {callSuffix | "[" (expr | "..") "]" | "." id | "?"} ;
callSuffix  = "(" [list(arg) | list(fieldInit)] ")" ;
fieldInit   = id ":" expr ;
arg         = expr | "write" place ;
primary     = path | literal | "(" [expr] ")" | array | typedCall | layout
            | "move" "(" place [","] ")" | ifExpr | matchExpr ;
typedCall   = genericHead "<" list(type) ">" "(" items(arg) ")" ;
layout      = ("sizeof" | "alignof") "(" type [","] ")"
            | "offsetof" "(" type "," id [","] ")" ;
array       = "[" [expr (";" expr | {"," expr} [","])] "]" ;
place       = (path | "(" place ")") { "." id | "[" (expr | "..") "]" } ;
ifExpr      = "if" expr "{" armValue "}" "else" ("{" armValue "}" | ifExpr) ;
matchExpr   = "match" expr "{" items(valueArm) "}" ;
valueArm    = patterns "=>" armValue ;
armValue    = expr | "return" [expr] | "break" | "continue" ;
```

- **Y16.** A repeated binary production folds left, a repeated postfix
  production attaches from left to right, and a second unparenthesized
  comparison at the same level is a syntax error.
- **Y17.** At a type closer consume one `>` from `>>`, `>=` or `>>=` and rescan
  the remaining characters as punctuation at their original byte offsets,
  without splitting an operator inside an array length expression (S36).
- **B4.** In v0 only an unqualified reserved parameterized built-in from the B5
  table starts a type-argument call of the form `name<Type>(args)`, and other
  expression names, qualified names included, follow S29.
- **Y18.** In expression position `genericHead` denotes exactly an unqualified
  B4 name marked as taking explicit type arguments in the intrinsic table, and
  only such a head followed by `<` selects `typedCall`.
- **Y19.** An unqualified layout name followed by `(` selects `layout` and
  parses its type operand as a type even if the first token is also an
  expression name.
- **Y20.** In a call suffix initial `id :` selects named fields for the entire
  list, while in an attribute argument `id =` selects a key and in a function
  type parameter `id :` selects a parameter name.
- **Y21.** Named fields require the callee to be a path resolving to a struct
  and initialize every field exactly once in written order with access to every
  field under S22 and T18; empty `Path()` constructs an empty struct when that
  path resolves to one, and other positional calls resolve under S26 or
  construct an enum payload in declared order.
- **Y22.** In `if c { ... }`, the opening brace always starts the branch
  because a struct construction is written `Point(x: 1, y: 2)` or `Empty()`,
  including in a condition or match subject.
- **Y23.** A field or indexed expression used as a place must resolve to
  storage, whole-array `a[..]` and buffer projection `b.bytes` follow O18, and
  a write argument or write target additionally requires mutable storage under
  O35.

- **Y24.** A literal pattern is an integer literal, optionally preceded by `-`,
  a `char` literal, `true` or `false`, and matches a subject by equality; an
  unsuffixed integer pattern requires a subject of an integer type and takes
  that type under T2, and a suffix fixes the type of the pattern, which must
  equal the type of the subject; a `char` literal requires a `char` subject,
  and `true` or `false` a `bool` subject; the pattern `()` matches the one unit
  value; a float or text literal used as a literal pattern is a syntax error
  with `SYN.0005` at the literal token.

## Policy-file tokens
- **Y25.** A policy file uses the text and comment productions and the
  whitespace of this chapter, and the identifier spelling of S2 without the
  reserved words of Pert source, so that `fn` and `pub` are ordinary policy
  constants; its punctuation is that of P3 to P6, P17 and J32, with `{`, `}`
  and `==` for predicates (P27) and `{`, `}` also enclosing the authority set
  of a `trust` site (J33); a schema version is tokenized as decimal digits,
  `.` and decimal digits; its words — `schema`, `select`,
  `where`, `optional`, `rule`, `exemptible`, `every`, `must`, `because`,
  `repair`, `exempt`, `at`, `not`, `and`, `or`, `in`, `true`, `under`,
  `in_selector`, `exists`, `unknown`, and the `SITE` heads of J32 after `at` —
  are recognized only in their grammatical positions and are identifiers
  everywhere else.
