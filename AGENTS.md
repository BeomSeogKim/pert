# Pert - agent guide

Rules for AI coding agents working in this repository. `CLAUDE.md` is a symlink
to this file; edit `AGENTS.md` only.

## Status

Pre-implementation: no compiler and no specification text yet. `README.md`
says what Pert is. The agreed language rules are kept in a design record
outside this repository, and the formal specification is written from it.
`LOCAL.md`, which is never committed, says where the design record is on this
machine; read it before any work on the specification.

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
- a statement about speed or size appears only with its measurement and the
  way to reproduce it.

## Checks

None yet: there is no code. Add the check command here with the first code.
