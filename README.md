# Pert

Agents write lean, fast systems code under compiler-enforced rules.

Pert is a systems programming language designed for a time when AI coding
agents write most production code. It is free and open source.

## Status

Pre-implementation. There is no compiler. The specification in
[`spec/`](spec/README.md) is a draft: its chapters are written and checked
against one another, and the points that are still open are listed there.
The draft can be checked with `python3 tools/check-spec.py`.

Work starts on arm64 macOS. Linux and Windows follow.

## Goals

1. **Clear for an agent to work in.** A problem shows up as fast as a compile
   error, and the toolchain enforces many rules the way lints do.
2. **Lean and fast.** Compiled programs need no mandatory runtime. Rust is the
   reference point: the target is equal or better speed and resource use.
   Nothing has been measured yet.
3. **Project rules break the build.** A project writes its own rules, and a
   violation fails at compile or build time instead of in a hook or a test.

Planned for later: building applications without a heavy framework, and a
compiler written in Pert itself.

## License

Apache License 2.0 with LLVM Exceptions (SPDX identifier
`Apache-2.0 WITH LLVM-exception`). See [`LICENSE`](LICENSE).
