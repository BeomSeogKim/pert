# kvlog

An in-memory append-only log for integer keys from 0 through 8192. It
keeps four records. Each append owns a copy of the value bytes and updates
an index to the newest record for that key. Earlier records keep their key
and value until the log leaves scope. The public
`kvlog::query::api::lookup_byte` returns `None` for a missing key or an
offset outside the latest value.

- The [index](src/index/rows.pert) returns an 8,193-element table by
  value. The [log](src/store/log.pert) takes ownership of that table and
  moves it again when `append_pair` takes and returns a log. The
  `@noalloc` lookup crosses into the index module, where an immutable
  local with an ordinary function type retains the proof of its named
  callee (C4, C7, C32).
- An allocation flows through `copy_value`, `make_record` and `append`
  as a `Result`. Each record owns a `Buffer` inside a slot of type
  `Option<Record>`. If an append fails, `append_pair` propagates the
  error with `?` and releases the records in the log it took ownership
  of (E2, E4, E5, E30, E31, O22, O23, O28).
- The [project policy](rules/log.rules) keeps the index independent of
  storage, disallows trusted sites, and requires verified allocation-free
  contracts on public query functions. Each rule has a pass fixture and
  a fail fixture with a `RULE.0001` witness.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/kvlog "$work/kvlog"
cd "$work/kvlog"
pert plan --write-lock
pert fmt --check
pert check
pert build
pert test --config debug
pert test --config release
pert query noalloc-witness kvlog::index::rows::latest
pert query noalloc-witness kvlog::query::api::lookup_byte
sh ./test-releases.sh
```

The release script runs the same allocation test through `pert test` in
both configurations. The stage-0 runner uses a generated C allocator
entry, so the script adds the [counting harness](release_harness.h) to
that entry through a temporary `xcrun` wrapper. The harness checks the
request sizes, the released buffer addresses and contents, and the
reverse release order. It runs three cases per configuration.

| Case | Allocation requests | Releases |
| --- | ---: | ---: |
| Both appends succeed | 2 | 2 |
| First request fails | 1 | 0 |
| Second request fails | 2 | 1 |
