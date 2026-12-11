# Stage-0 target descriptors and binding files

This document describes the stage-0 JSON formats for G11–G13. The example
toolchain ships all three G1 targets. The normal driver checks a target
using the files in its pinned toolchain, with no SDK access. Stage 0 builds
native code for arm64 macOS. Linux and Windows are check targets.

## Target descriptor

Each `targets/<id>/` directory contains `descriptor.json` and a platform
`bindings.json`. This is the arm64 macOS descriptor.

```json
{
  "schema": "1.0",
  "id": "aarch64-apple-darwin",
  "pointer_bits": 64,
  "os": "Macos",
  "arch": "Aarch64",
  "abi": "Darwin",
  "calling_convention": "darwin-arm64",
  "object_format": "macho",
  "cpu_baseline": "apple-m1",
  "min_os": "13.0",
  "system_library": "System"
}
```

- `id` is the G1 target ID. `os`, `arch` and `abi` supply the G27 enum
  variants. `pointer_bits` supplies the width used by layout and by
  normalization of pointer-width integers. The three v0 layouts use
  64-bit pointers and stage 0 uses natural alignment.
- `calling_convention` identifies the target's C convention. The other
  supported conventions are `sysv-x86_64` and `windows-x64`.
- `object_format` identifies `macho`, `elf` or `coff`. `cpu_baseline`
  identifies the fixed Apple baseline or `x86-64-v1`. Native compilation
  passes the Apple baseline to Clang.
- `min_os` and the Linux-only `min_libc` are the dotted J7 floors. A plan
  may raise the applicable floors. The descriptor must match the fixed v0
  target data supported by the compiler. Plan parsing and standalone
  compiler passes use bundled copies of these facts.
- `system_library` names the library the macOS backend reports for its
  native imports. The backend derives compiler helper imports from the
  emitted object under A25. Stage 0 has no target-specific helper
  inventory or optional CPU feature catalog.

## Binding file

The same format serves the platform file and package files named in the
plan's `bindings` array. Each key under `targets` is a G1 target ID. The
platform file contains exactly the enclosing target's key. A package file
can cover any subset of the targets. An empty array supplies no symbols.

```json
{
  "schema": "1.0",
  "targets": {
    "aarch64-apple-darwin": [
      {
        "symbol": "fixture_read",
        "calling_convention": "darwin-arm64",
        "params": ["ptr", "u64"],
        "result": "i32",
        "min_os": "13.0"
      }
    ]
  }
}
```

`symbol` matches the decoded C symbol in `extern(C, "symbol")`. The
platform and all listed package files share a target's symbol namespace.
Two suppliers for the same symbol on a target make the evidence unusable.
Omitted `min_os` and `min_libc` impose no additional floor. When present,
their dotted versions specify the minimum effective plan deployment at
which the symbol is available. `min_libc` applies only to Linux.

`params` is an array in declaration order, possibly empty. `result` is a
single normalized type. The type strings have no whitespace.

| C ABI type | Encoding |
| --- | --- |
| Fixed-width integer or float | `i8` through `i64`, `u8` through `u64`, `f32`, `f64` |
| Pointer-width integer | The signed or unsigned fixed-width integer for the target |
| Data pointer | `ptr` |
| Unit result | `void` |
| By-value C record | `struct(T1,T2,...)` in field order |
| Inline C array field | `array(N,T)` with a positive decimal count |
| C callback pointer | `fn(R,T1,T2,...)` with the return type first |

Normalization retains signedness, width, field order and callback
signatures. It erases names and data pointer pointees. A callback with no
parameters and no return value is `fn(void)`. Recursive record references
through callback types are outside this format's stage-0 subset.

A declaration supplied by the pinned catalog must match both the
normalized types and calling convention on each target (`ABI.0003`).
A matching declaration below its symbol's availability floor produces
`TARGET.0001`. Stage 0 treats symbols outside the catalogs as
project-defined and requires a nonempty `@assume_abi` basis
(`ABI.0004`). A matching pinned signature takes precedence over an ABI
basis when generating P26 evidence.

Platform signature evidence is required for each target. An unavailable
platform catalog or unusable package catalog needed by an extern produces
`TARGET.0003` for the affected target. Package files declared in a plan
with no checked externs still participate in lock verification. The
shipped Darwin catalog covers the milestone's system imports, `abort`
and `write`. The Linux and Windows platform catalogs are empty for this
subset. Broad SDK signature coverage remains open.

## Versioning and lock inputs

Both files are UTF-8 JSON objects with schema `"1.0"`. Unknown fields,
duplicate keys, keys with uppercase or non-ASCII letters, a JSON `null` at
any depth, nesting deeper than 128 levels and unsupported versions are
invalid (G29). An unknown target key invalidates a whole binding file, while
an invalid signature in one target's section makes the evidence unavailable
only for that target (G28; `TestInvalidCatalogSectionIsTargetScoped`).
Within one target's section a repeated symbol is invalid. Commands consume
the files as read-only evidence. The lock pins the J20 tree digest of the
whole `targets/<id>/` directory and the raw byte digest of each package
binding under its G25 logical path. Editing even whitespace changes the
pin. After changing a known local input, `pert plan --write-lock`
records the new digests. The check commands never update them.

## Status in the specification

[spec/00-terms.md](../spec/00-terms.md) still lists "binding file" among the
terms whose meaning the rules do not fix: the portable file grammar and
encoding of normalized ABI signatures remain open, as does how a platform
catalog establishes complete signature evidence. [spec/README.md](../spec/README.md)
repeats this under its known gaps, with the representation of the G12
descriptor data and complete pinned signature evidence under G13. This
document describes the formats that stage 0 implements; chapter 10 (G11 to
G13, G28, G29) and chapter 11 state the rules.

The behavior above is tested in `internal/targetfile` and in
`internal/driver/target_files_test.go`.
