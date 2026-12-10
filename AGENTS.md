# Pert - agent guide

Rules for AI coding agents working in this repository. `CLAUDE.md` is a symlink
to this file; edit `AGENTS.md` only.

## Status

Implementation started: the stage-0 compiler is a Go module at the root of
this repository (`cmd/pert`, `internal/...`); on the milestone subset of the
language it checks, builds and formats a package and writes its lock
(`pert check`, `build`, `fmt`, `plan --write-lock`), as `README.md` describes.
`README.md` says what Pert is. `spec/` holds the specification, with the
status Draft; `spec/README.md` says how to read it and what is still open.

`spec/` is the source of the rules: a rule is changed by editing its chapter
here, and nowhere else. The rules were first agreed in a design record
outside this repository. The original rule texts in that record are frozen,
and the record continues to hold review history. `LOCAL.md`, which is never
committed, says where that record is on this machine; read it only when the
history of a rule matters.

## Commits

- Every commit has one author, the identity this repository is configured
  with (`git config user.name`, `git config user.email`), and its message
  ends with its body. The same holds for a pull request description. No
  `Co-Authored-By`, no session link, no "generated with" line and no other
  mention of an agent or a tool. This applies to every agent (Claude Code,
  Codex, Antigravity, Grok) and overrides a tool's default attribution.
- Conventional Commits (`feat`, `fix`, `docs`, `chore`, `refactor`, `test`,
  `perf`, `build`): an imperative subject of at most 72 characters, then a
  body wrapped at 72 that says why.
- Push or open a pull request only when the owner asks.

## Public repository

Everything here is public or will be. The operator is written as Adrian
Studio. Personal names, personal addresses, paths on a local machine and the
contents of private repositories stay out of files and commit messages.

## Documents

English throughout. Official documents are formal:

- a rule is one sentence that a compiler or a conformance test can check;
- a term is defined before a rule uses it;
- a provision keeps its identifier for good: a new one takes the next free
  number of its letter, and a withdrawn provision keeps its identifier and
  names its successor or states that it was withdrawn without replacement;
- a statement about speed or size appears only with its measurement and the
  way to reproduce it.

## Checks

- `python3 tools/check-spec.py` after any change under `spec/`: every rule
  identifier and diagnostic code defined once, every reference and link
  resolved, no drafting mark and no local path. It must exit 0.

- `gofmt -l .` prints nothing, and `go vet ./... && go test ./...` passes.
  Golden files under `testdata/` are rewritten with `go test ./... -update`;
  review their diff before committing.

## Code

- Go standard library only, unless the owner approves a dependency.
- A comment cites the provisions it implements by identifier (for example
  `// D13`); a gap or a contradiction in `spec/` is reported, never settled
  in code by guessing.
