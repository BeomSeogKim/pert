# Pert

Agents write lean, fast systems code under compiler-enforced rules.

Pert is a systems programming language designed for a time when AI coding
agents write most production code. It is free and open source.

## Status

Stage 0. A first compiler, written in Go, lives in this repository
(`cmd/pert`, `internal/...`). It checks a package against the language
rules and the project's own rules, formats sources, and builds a static
library for arm64 macOS. It covers only part of the language; see
[What stage 0 does not do yet](#what-stage-0-does-not-do-yet).

The specification in [`spec/`](spec/README.md) is a draft: its chapters are
written and checked against one another, and the points that are still open
are listed there. The draft can be checked with
`python3 tools/check-spec.py`.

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

## Using the stage-0 toolchain

This section is for people and for coding agents alike. Every command in it
runs as shown from the root of this repository, in one shell, in order.
[`docs/stage0.md`](docs/stage0.md) continues it with a walkthrough of the
complete example package.

### Build

Requirements: Go 1.27 or later. `pert build` also needs the Xcode command
line tools (`xcrun`, `clang`, `ar`) and the macOS SDK; it was tested on
arm64 macOS.

```sh
go build ./cmd/pert
export PATH="$PWD:$PATH"
```

`go build` writes the binary `pert` to the repository root, where git
ignores it.

### The toolchain directory

A package names a toolchain in its plan, and `pert` looks for that toolchain
at `$PERT_TOOLCHAIN_ROOT` when the variable is set, otherwise at
`$HOME/.pert/toolchains/<name>` (spec J37). A toolchain directory holds:

- `components.json`, a JSON object that maps each component name to its
  directory, relative to the toolchain root; `compiler` is required.
- one directory per component, for example `bin/`.
- `targets/<id>/`, one directory per target, for example
  `targets/aarch64-apple-darwin/descriptor.json`.
- optionally `VERSION`, an informational version string.

Stage 0 does not run anything from the toolchain directory. It computes a
digest of each component and target directory and compares it with the
lock. The repository has a complete example toolchain, named `milestone`, in
`internal/driver/testdata/milestone/toolchain`. Work on a copy of it, never
in the repository's test data:

```sh
work=$(mktemp -d)
cp -R internal/driver/testdata/milestone "$work/"
export PERT_TOOLCHAIN_ROOT="$work/milestone/toolchain"
```

### A minimal package

A package is a directory with a plan, `build.plan.json`, a lock,
`build.lock.json`, and its sources under `src/` (spec chapter 11). A
module's path is the package name followed by the file's path under `src/`:
`src/math.pert` in package `hello` is the module `hello::math`.

```sh
mkdir -p "$work/hello/src"
cd "$work/hello"
cat > build.plan.json <<'EOF'
{
  "schema": "1.0",
  "package": "hello",
  "products": [
    { "kind": "static_library", "name": "hello", "entry": "hello::math" }
  ],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone"
}
EOF
cat > src/math.pert <<'EOF'
@export("hello_add")
fn add(a: u32, b: u32) -> u32 {
    return a + b;
}
EOF
```

The lock pins the digests of the toolchain's components and target
descriptors, and of the package's binding files. `pert plan --write-lock`
writes it from the plan and the installed toolchain (spec J36); no other
command writes it. Run it again whenever the toolchain, the targets or the
binding files change (see [Locks](docs/stage0.md#locks)):

```console
$ pert plan --write-lock | head -1
result 1.0 plan resolved
$ ls
build.lock.json
build.plan.json
src
```

Now check and build the package:

```console
$ pert check | head -1
result 1.0 check satisfied
$ pert build | head -1
result 1.0 build built
$ ls build/aarch64-apple-darwin/debug
libhello.a
obj
$ nm build/aarch64-apple-darwin/debug/libhello.a | grep hello_add | cut -c18-
T _hello_add
```

### Commands

Each command works on the package in the current directory. By default it
prints compact text: one tab-separated record per line, the first of which
is `result <schema> <command> <outcome>`, the last `end`. With `--json` it
prints the same result as one JSON object (spec chapter 16). The exit status
follows from the outcome.

| Command | Outcome | Exit |
| --- | --- | --- |
| `pert check [--config debug\|release]` | `satisfied` | 0 |
| | `violated`: a syntax, type or rule error, or an unsupported construct | 1 |
| | `invalid_invocation`: an unknown argument, or a plan and lock that disagree | 2 |
| | `missing_prerequisite`: no lock, no toolchain, or a digest that differs from the lock | 2 |
| | `internal_failure`: the package has dependencies | 3 |
| `pert build [--config debug\|release]` | `built`: writes `build/<target>/<config>/lib<name>.a` | 0 |
| | `violated`, as for `check` | 1 |
| | `build_failed`: a product kind or target stage 0 cannot build | 1 |
| | `missing_prerequisite`, as for `check`, or no `xcrun`, `clang` or SDK | 2 |
| `pert fmt [--check] [file...]` | `canonical`: every file is canonical, or was rewritten | 0 |
| | `not_canonical` (with `--check`) or `syntax_error` | 1 |
| | `invalid_invocation` | 2 |
| `pert plan [--write-lock]` | `resolved`: prints the plan with its defaults and the digest of every input; with `--write-lock`, first writes `build.lock.json` | 0 |
| | `invalid_invocation`: an unknown argument, or a plan and lock that disagree | 2 |
| | `missing_prerequisite`: no lock (without `--write-lock`), a declared file that is absent, or (with `--write-lock`) no toolchain | 2 |
| | `internal_failure`: the package has dependencies | 3 |
| `pert run`, `bench`, `guide` | `internal_failure`: not implemented yet | 3 |

`check` and `build` default to `--config debug`. `fmt` without files
formats every module of the plan except fixture sources; with `--check` it
reports and changes nothing. `plan` without `--write-lock` reads the lock
but does not compare it with the installed toolchain; `check` and `build`
do.

```console
$ pert check > /dev/null; echo "exit $?"
exit 0
$ pert check --json | head -c 48; echo
{"schema":"1.0","command":"check","selectors":[]
$ pert run | head -1
result 1.0 run internal_failure
$ pert run > /dev/null; echo "exit $?"
exit 3
```

### Notes for coding agents

- Read results with `--json` and branch on `outcome` and the exit status;
  each diagnostic carries a `code` defined in
  [spec chapter 17](spec/17-diagnostic-registry.md).
- Run `pert fmt` before `pert check`: `check` reports the format state of
  the sources in the `plan` record.
- A `RULE.0001` diagnostic names the project rule, the subject that breaks
  it, a witness and the rule's `because` text.
- `TOOL.0011` with the message "... not supported in stage 0" is a limit of
  this compiler, not an error in the program: rewrite the construct.

### What stage 0 does not do yet

- **Language.** The checker reports `TOOL.0011` for constructs it does not
  support yet, among them `while`, `break` and `continue`, range iteration,
  struct construction with named fields, `thread::spawn`, some patterns and
  some forms of array length and enum discriminant. The list is not
  complete; the message names the construct.
- **Targets and products.** `pert build` builds only a `static_library` for
  `aarch64-apple-darwin`. Another product kind or target fails with
  `TARGET.0006`.
- **Commands.** `pert run`, `bench` and `guide` are not implemented.
  `pert plan` does not show the tools a link would use: `tools` in its plan
  view is unavailable.
- **Dependencies.** A package with dependencies fails with `TOOL.0011`.

## License

Apache License 2.0 with LLVM Exceptions (SPDX identifier
`Apache-2.0 WITH LLVM-exception`). See [`LICENSE`](LICENSE).
