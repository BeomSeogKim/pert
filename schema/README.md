# Schema files

Machine-readable schemas, in JSON Schema 2020-12, of the build plan and the
lock file of [chapter 11](../spec/11-plan-lock-fixtures.md):

- `plan-1.0.schema.json` validates a `build.plan.json` of schema `1.0`;
- `lock-1.0.schema.json` validates a `build.lock.json` of schema `1.0`.

The normative text is the schema blocks and the J rules of chapter 11; these
files restate them and give way to that chapter where the two differ. A
document that one of these files rejects is invalid. A document that a file
accepts can still be invalid under a rule listed below, which the toolchain
checks and the file does not.

## What the files express

- Every key of each object, whether it is required, and no other key (J1).
- The JSON type of every value, `null` nowhere (J1).
- The forms of the notation: `version` (with major 1 and minor 0, J2),
  `ident` (S2), `name`, `mpath`, `dpath`, `path` and `dep-path` (G25, J3),
  `target-id` (G1), `dotted`, `digest` (X28), `code` (D1, the domains of
  registry 1.0), `int`, `u64` and the `anchor` of a rule fixture's `witness`.
- At least one target in a plan, and no `min_libc` on a target other than
  `x86_64-unknown-linux-gnu` (J7).
- No repeated entry in `bindings`, `policy`, `tests.inputs` (J3) or a
  target's `features` (J8).
- A `margin` whose decoded value is greater than zero (J14).

## What the files leave to the toolchain

These rules cannot be stated in JSON Schema, or need another file, the file
system or the toolchain; the loader in `internal/plan` and the commands check
them.

- J1: the encoding of the document (UTF-8, no byte-order mark) and a key
  repeated in one object; a JSON Schema validator sees the decoded value, in
  which a repeated key has already been dropped.
- The written form of an `int`: the notation of chapter 11 defines it by the
  number token, digits only, and the loader accepts only that, while JSON
  Schema accepts `1.0` and `1e3` as integers.
- J14: the margin is the binary64 rounding of the decimal value, which must
  be finite and greater than zero; `1e-999` rounds to zero and `1e999` to
  infinity, so the loader rejects both, while their decoded values are
  greater than zero.
- J2: that the version is checked before any other key, and the diagnostic
  that a version other than 1.0 gets.
- Uniqueness inside arrays of objects: target IDs (G4), product names (J6),
  compile fixture paths (J21) and benchmark IDs (J13).
- J7: the floors of `min_os` and `min_libc`.
- J3, J38: that a path names an existing file or directory with exactly that
  spelling, and that only a `dep-path` leaves the plan's directory; a
  package binding path also must not pass through a symbolic link.
- J4, J5: dependency names, the dependency graph and the rules on a
  dependency's plan.
- J6: that an entry module exists and declares `fn main`.
- J8: that a feature is listed by the pinned target descriptor.
- J9, J16, J18, J19: the agreement of the plan, the lock and the installed
  toolchain, including the number of `toolchains` entries and the
  `compiler` component.
- J10, J11: the keys of `fixtures` and of `tests.deadlines` against the
  policy files and the discovered tests and fixtures.
- J13: the `@bench` function and the digest of the benchmark fixture.
- J17, J20: the digests themselves.
- J21, J22, J23: the shape of a fixture plan relative to its owner, and a
  directory listed in both `fixtures` and `compile_fixtures`.

## Tests

`internal/plan/schema_test.go` evaluates both files with a small evaluator
of the keywords they use and compares the result with the loader on every
plan and lock file under `internal/`, on every single change of a full plan,
a minimal plan and a full lock, and on one case of each rule above that a
decoded value still shows.
