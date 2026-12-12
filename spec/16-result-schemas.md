# 16. Result schemas

This chapter gives the schema of every result that a command writes.

## Notation

As in [chapter 11](11-plan-lock-fixtures.md), with its `path`, `digest`, `code`, `target-id` and `name`.
`U<T>` is `T` or `{ "unavailable": reason }` (X19); `N` is a non-negative JSON
integer, `TEXT` a JSON string, `BOOL` a JSON boolean.

```
reason  := "invalid_invocation" | "plan_error" | "missing_prerequisite"
         | "not_requested" | "stage_not_reached" | "source_does_not_parse"
         | "no_runner" | "not_observable" | "not_measured"
         | "internal_failure"
span    := [ path, N, N ]          logical path, half-open byte offsets (D3)
command := "plan" | "check" | "build" | "run" | "test" | "bench" | "fmt"
         | "query" | "explain" | "guide"
stream  := { "digest": digest, "bytes": N }       a captured byte stream (X15)
```

## The envelope

- **V1.** With `--json` a command writes one `result` object and one LF to
  standard output and nothing else; every key of `result` is present in every
  result, in the key order shown in the result schema, and a value that could
  not be resolved is `{ "unavailable": reason }`, never `null` and never absent
  (X15, X19).

```
result := {
  "schema":        "1.1"
  "command":       U<command>           unavailable when it is not a command
  "selectors":     [TEXT]               the arguments as given, in order
  "outcome":       outcome              V4
  "plan_id":       U<digest>            V7
  "input_hash":    U<digest>            V6
  "configuration": U<"debug" | "release">        (C16)
  "toolchain":     U<digest>            V8
  "rule_set":      U<digest>            the policy identity of P18
  "policy":        U<policy>
  "format":        "canonical" | "not_canonical" | "unavailable"   S5
  "targets":       [target-result]      one per product and target (G14)
  "diagnostics":   [occurrence]         order of D7 and P9
  "evidence":      evidence             by command, below
  "end":           { "complete": BOOL, "errors": N, "reports": N,
                     "omitted": N, "more": TEXT }     "more" only if omitted > 0
  "elapsed_ms":    { name: NUMBER }     monotonic, per stage
}
```

- **V2.** `schema` names the schema of this document, `1.1`, which adds to
  schema 1.0 the evidence key `products` (V31) and the outcome `unsupported`
  (V4) as minor changes (X21); a consumer ignores a key
  it does not know, reads an enum value it does not know as unavailable, keeps
  the severity that an unknown code carries (Q27), and never reads an unknown
  `outcome` as success (X21, P15).
- **V3.** `elapsed_ms` and the `time` records hold only the observed elapsed
  time of the tool's own stages; a sample duration and a configured deadline
  are evidence fields; observed timings do not enter the identities of inputs,
  plans, toolchains or builds as execution metadata (X19), and the bytes of a
  configured deadline in an input file remain covered by V6.

## Outcomes and exit status

- **V4.** The outcome of a result is the first row of this table, read from the
  top, whose condition holds, and the exit status is the one in that row; no
  other outcome value exists in result schema 1.1.

| Command | Outcome | Exit | When |
|---|---|---|---|
| every | `internal_failure` | 3 | D22 |
| every | `invalid_invocation` | 2 | invalid arguments, a malformed or ambiguous selector, a malformed plan or lock, an established missing, extra or inconsistent lock entry, including a missing `compiler` in a present `components` object (J16, J18, J46), or an invalid bench protocol (C25) |
| every | `missing_prerequisite` | 2 | resolution of a required non-pinned input fails under J40, ordinary plan cannot acquire its required root lock (J15), source acquisition for a rule fixture fails under J39, a required input cannot be obtained as required for pin verification or lock creation (J17, J36, J38, J41, J45), a computed digest differs from its pin (J17, J41, J46), a requested stage lacks its required signature set, SDK or sysroot (G13), a required installed manifest is malformed or its decoded object lacks `compiler`, or a valid installed inventory differs from the lock during pin verification (J37); a runner or grant that only a test item lacks is recorded in that item and does not select this row |
| check, build, run, test, bench | `unsupported` | 2 | the checked source uses a construct that this specification defines and this toolchain does not support (TOOL.0015) |
| check, build, run, test, bench | `violated` | 1 | the `check` stage reported at least one error (D5) |
| plan | `resolved` | 0 | |
| check | `satisfied` | 0 | no error (D5), which under P22 includes `clean_match` when `--expect-policy` is given |
| build | `built` | 0 | every requested artifact produced |
| build, run, test, bench | `build_failed` | 1 | object emission or link failed after a satisfied check |
| run | `exited_zero` | 0 | |
| run | `exited_nonzero`, `trapped`, `abnormal`, `timeout` | 1 | X24 |
| run | `launch_failed` | 2 | the launch was attempted and the child did not start, a missing grant of A8 included |
| test | `failed` | 1 | an item failed or timed out, a passing item lacks its entry evidence (X10), a well-formed selector matched nothing, or discovery was empty (X9) |
| test | `incomplete` | 2 | no failure, and an item was skipped or unavailable (X10) |
| test | `passed` | 0 | every selected item passed |
| bench | `checksum_mismatch` | 1 | C25 |
| bench | `measured` | 0 | one build, every checksum verified |
| bench | `inconclusive` | 0 | a comparison in which some verdict is `inconclusive` or cannot be computed (C21, C25, C28) |
| bench | `compared` | 0 | a comparison in which every verdict is `equivalent`, `a_loses` or `b_loses` |
| fmt | `syntax_error` | 1 | a file that is not verbatim (M30) does not parse (S5) |
| fmt | `not_canonical` | 1 | `fmt --check` found a file with the status `not_canonical` |
| fmt | `canonical` | 0 | every selected file is `canonical`, `rewritten` or `verbatim` |
| query | `unavailable` | 2 | an exact singleton lookup whose evidence is unavailable (D21) |
| query | `absent` | 1 | an exact singleton lookup found nothing |
| query | `answered` | 0 | found, or a collection, empty included; `end.complete` says whether it is whole (D21) |
| explain | `absent` | 1 | the code or the occurrence is not in the registry or the result |
| explain | `explained` | 0 | |
| guide | `shown` | 0 | D15 |

- **V5.** The exit status of `run` is the tool's own and never the child's; the
  child's exit value is in the `run` evidence (X24).

## Identities

- **V6.** `input_hash` is the tree digest (J20) over the root `build.plan.json`
  and `build.lock.json`, and for every package of the resolved plan its
  `build.plan.json`, the `.pert` files under its source root and its binding
  files, each logical path once, and for the root package also its policy
  files, every file under a directory of `fixtures` or `compile_fixtures`, the
  files of `tests.inputs` and the `fixture` of every benchmark.
- **V7.** `plan_id` is `sha256:` and the SHA-256 of these lines, each ended by
  LF, fields separated by one space: `pert-plan 1`; `input DIGEST` with the
  input hash; `toolchain DIGEST` (V8); `policy DIGEST` with the identity of
  P18, or `policy none` without a listed policy file; then one line `target ID
  MIN_OS MIN_LIBC FEATURES DESCRIPTOR` per declared target in bytewise order,
  where an absent `min_libc` is `-` and `FEATURES` is the sorted names joined
  by `,` or `-`.
- **V8.** `toolchain` is `sha256:` and the SHA-256 of the lines
  `component DIGEST NAME`, each ended by LF and sorted bytewise,
  one per entry in the selected toolchain's `components` object
  in the root lock used for the result (J18, J36).
- **V9.** A build identity (C17) is `sha256:` and the SHA-256 of the lines
  `pert-build 1`, `plan DIGEST`, `target ID`, `configuration NAME`,
  `instrumentation NAME` (`none` without one), `profile DIGEST` (`none` without
  one), then one `flag PHASE TEXT` line per effective flag (C29), the phases in
  the UTF-8 byte order of their names in the pinned toolchain and the flags of
  a phase in their order with duplicates kept, and one `tool NAME IDENTITY`
  line per SDK, linker and driver that a completed stage used; `PHASE`, `TEXT`,
  `NAME` and `IDENTITY` are written as JSON strings, so that no value can split
  a line.
- **V10.** `plan_id`, `input_hash`, `toolchain` and `rule_set` do not depend on
  the command, the selectors, the configuration, the host or the checkout path
  (G23).

## Policy

```
policy := {
  "identity":    digest                P18
  "expected":    U<digest>             the argument of --expect-policy
  "baseline":    "absent" | "differs" | "equal"
  "rule_result": "satisfied" | "violated" | "indeterminate"
  "report":      "no_baseline" | "mismatch" | "policy_violation"
                 | "indeterminate" | "clean_match"       P19
  "exemptions":  N                     exemptions in force (P20)
  "rules":       [ { "rule": TEXT, "target": target-id,
                     "outcome": "satisfied" | "violated" | "indeterminate",
                     "subjects": N, "uncertain": N, "violations": N,
                     "exempted": N } ]
  "exempted":    [ { "rule": TEXT, "target": target-id, "witness": TEXT,
                     "spans": [span], "because": TEXT } ]
}
```

- **V11.** `policy` is unavailable with `not_requested` only when the plan
  lists no policy file and `--expect-policy` is absent, and with
  `stage_not_reached` when rule evaluation did not run; with `--expect-policy`
  and no listed policy file the identity is that of P18 over its three header
  lines alone, and it is compared; otherwise `rules` has one entry per rule and
  target, ordered by package-qualified rule ID and then target, also in a
  satisfied result.
- **V12.** `subjects` counts the certain members and `uncertain` the uncertain
  ones (P25); `violations` counts the witnesses that are errors and `exempted`
  those an exemption covers, `exemptions` is the number of `exempt` statements
  that resolved (J34), and `exempted` lists each covered witness with the
  canonical `SITE` text, every site span of its edge (J33) and the reason of
  its exemption.

## Targets and stages

```
target-result := {
  "target":  target-id
  "product": U<name>                   "not_requested" for check and test
  "build":   U<digest>                 V9
  "runner":  U<{ "os": name, "arch": name, "mode": "native" | "emulated" }>
  "stages":  { "check": stage, "emit": stage, "link": stage, "exec": stage }
}
stage := { "outcome": "ok" | "failed" | "unavailable" | "not_requested"
           "reason":   reason           only with "unavailable"
           "artifact": U<digest> }      file digest of what the stage produced
```

- **V13.** A stage is `ok` only when it ran to completion in this invocation or
  its cached result has the same build identity; a later stage of a failed or
  unavailable stage is `unavailable` with `stage_not_reached`, and a failed
  `check` makes `emit`, `link` and `exec` unavailable with that reason even
  when they would otherwise be `not_requested`; no stage supplies evidence
  for another (X23).

## Diagnostics

```
occurrence := {
  "id":       TEXT                     V15
  "code":     code
  "sev":      "error" | "report"
  "target":   target-id                V16
  "at":       TEXT                     D13; absent without a span
  "span":     U<span>                  primary span, or the reason it is absent
  "msg":      TEXT
  "related":  [ [ name, span ] ]       role, then span
  "rule":     TEXT                     package-qualified rule ID
  "fact":     [TEXT]                   a typed fact: its name, then its values
  "subject":  TEXT
  "witness":  TEXT                     canonical SITE text (J32)
  "rule_span": span                    where the rule is declared (P20)
  "because":  TEXT
  "repair":   TEXT
  "exempt":   "no" | "exemptible"
  "path":     [ [ name, span ] ]       ordered witness of D2 and C10
  "advice":   [ { "text": TEXT, "cost": cost } ]
  "fixes":    [ fix ]
}
cost := "unchanged" | "unknown" | { "changed": name }      (D4)
fix  := { "id": TEXT, "title": TEXT, "cost": "unchanged",
          "edits": [ { "file": path, "digest": digest,
                       "start": N, "end": N, "text": TEXT } ],
          "preview": { "plan_id": digest, "targets": [target-id],
                       "removes": [TEXT] } }
```

- **V14.** `id`, `code`, `sev`, `target`, `span` and `msg` are present in every
  occurrence; `rule` is present exactly in an occurrence that carries a rule
  ID; `subject`, `witness`, `rule_span`, `because`, `repair` and `exempt` are
  present where they exist: a zero-subject error has no subject, and only a
  violation has a witness; `fact` may be present in any occurrence, the two
  digests of a baseline mismatch included; every other key is absent when it
  would be empty, and `at` is absent when the span cannot be rendered as text.
- **V15.** `id` is `occ:` followed by the digest (X28) of these lines, each
  ended by LF and empty when absent: the `plan_id`, the target, the
  configuration, `code`, `span` as compact JSON, `rule`, `witness`, the ID of
  the item the occurrence belongs to, and the ordinal, from 1, among
  occurrences equal in all those lines, taken in the bytewise order of their
  compact JSON without `id`; `explain` accepts it together with the result that
  holds it (D14).
- **V16.** An occurrence belongs to one target and one configuration, and the
  JSON result holds each one separately; the text renders occurrences that
  differ only in target as one `diag` record whose `targets` and `id` keys list
  those targets and their IDs as parallel arrays in bytewise order of target,
  taken from the separate JSON occurrences, sorted under D7 by its first
  target.
- **V17.** An exempted witness is no occurrence: it is an entry of
  `policy.exempted`; in an occurrence `exempt` is `exemptible` for a violation
  of an `exemptible` rule that no exemption covers, and `no` otherwise.
- **V18.** The edits of a fix do not overlap, `digest` is the digest of the
  whole file the edit applies to, `start` and `end` are byte offsets in that
  file, and `preview` names the plan and the targets whose recheck showed that
  the occurrences in `removes` disappear and no error appears (D9, D10).

## Evidence by command

```
evidence := { "items": [item], "run": run, "bench": [bench], "rows": [row],
              "files": [ { "file": path, "status": "canonical"
                           | "not_canonical" | "rewritten" | "verbatim" } ],
              "explain": explain, "plan": plan-view,
              "products": [product-record],
              "guide": { "bytes": N, "text": TEXT },
              "failure": { "stage": name, "fingerprint": TEXT,
                           "target": U<target-id>, "flags": U<[TEXT]>,
                           "replay": U<TEXT> } }
product-record := { "target": target-id, "product": name, "path": path,
                    "digest": digest, "abi": name, "external_symbols": [TEXT],
                    "native_libraries": [TEXT], "compiler_helpers": [TEXT] }
item := { "id": TEXT, "kind": "test" | "rule_fixture" | "compile_fixture",
          "selected_by": TEXT, "target": target-id,
          "outcome": "pass" | "fail" | "skipped" | "timeout" | "unavailable",
          "reason": TEXT                with skipped and unavailable
          "entered": BOOL               body entry, or the fixture check ran
          "trap": { "kind": name, "span": U<span>, "termination": TEXT,
                    "operands": [TEXT, TEXT] only for a failed assert_eq, left then right (X6) },
          "deadline_ms": N, "stdout": U<stream>, "stderr": U<stream>,
          "occurrences": [TEXT]         the ids of its occurrences in the result
          "diagnostics": [occurrence] } a fixture's own check; `end` omits them
run  := { "attempted": BOOL, "launched": BOOL, "exit": U<N>,
          "trap": U<{ "kind": name, "span": U<span> }>, "signal": U<TEXT>,
          "timeout": BOOL, "stdout": U<stream>, "stderr": U<stream> }
bench := { "id": name, "target": target-id, "build": digest,
           "unit": name, "units": N, "batch": N, "warmup": N,
           "checksum": TEXT, "samples_ns": [NUMBER],
           "stats": U<{ "min": NUMBER, "median": NUMBER, "max": NUMBER }>,
           "allocation": U<{ "attempts": N, "successes": N,
                             "requested_bytes": N, "granted_bytes": N }>,
           "compare": U<{ "against": digest, "seed": TEXT,
                          "samples_b_ns": [NUMBER], "differences": [TEXT],
                          "ratio": U<NUMBER>,
                          "interval": U<[NUMBER, NUMBER]>,
                          "method": TEXT, "resamples": N,
                          "margin": U<NUMBER>,
                          "verdict": "equivalent" | "a_loses" | "b_loses"
                                   | "inconclusive" }>,
           "host": { "cpu": U<TEXT>, "os": U<TEXT>, "clock": U<TEXT>,
                     "concurrency": U<TEXT>, "affinity": U<TEXT>,
                     "power": U<TEXT> } }
row  := { "kind": name, "id": U<TEXT>, "span": U<span>, "scope": TEXT,
          "data": { name: JSON } }
explain := { "code": code, "status": "active" | "retired",
             "successors": [code], "meaning": TEXT, "trigger": TEXT,
             "fails": TEXT, "passes": TEXT, "rules": [TEXT],
             "occurrence": U<occurrence> }
```

- **V19.** `evidence` holds exactly the keys of its command: `plan` for `plan`;
  `items` for `check` (the rule fixtures, P16) and `test`; `run` for `run`;
  `bench` for `bench`; `files` for `fmt`; `rows` for `query`; `explain` for
  `explain`; `guide` for `guide`; `products` for `build` when present (V31);
  and `failure`, with the stage, the fingerprint, the failing target, the
  effective flags of the failing phase in order and the replay invocation of
  D22, in any result whose outcome is `internal_failure`.
- **V31.** A `build` result holds `products` exactly when at least one static
  library has a `link` outcome of `ok` (V13), with one record per such library
  ordered by target and product, each giving the A25 path relative to the root
  plan directory, the same SHA-256 digest as `link.artifact`, and the A25 ABI,
  external symbols, native libraries and compiler helpers.
- **V30.** An occurrence that states the result of an item, of a launched
  program or of a benchmark — the `TEST`, `TOOL` and `BENCH` rows of [chapter
  17](17-diagnostic-registry.md) that name such a result — is emitted once, by
  the command whose outcome it is and never in a `check` result, and carries
  the fact `["item", ID, TARGET]`, `["run"]` or `["bench", ID]` of the evidence
  record that it explains; it never turns a failure at run time into a failed
  check.
- **V20.** `items` is sorted by `id` and then `target` (X11); a test item has
  `entered` true only with evidence that its body was entered, and a `trap`
  only from the evidence of E13 and X7; `selected_by` is the selector that
  matched or `discovered`; `deadline_ms` is the deadline in force (J11);
  `occurrences` lists the `id`s of the item's occurrences in `diagnostics`, and
  the occurrences of a fixture's own check are held in the item and are not
  counted by `end` (Q9).
- **V21.** Exactly one of these holds in `run`: `attempted` is false, because
  the build did not complete; `launched` is false after an attempt; `exit` is a
  number; `trap` is an object; `signal` is a text; `timeout` is true.
- **V22.** `samples_ns` holds every measured sample in the order taken, in
  nanoseconds per sample of `batch` calls; `stats` holds the minimum, the
  median and the maximum of those samples, the median being the middle value of
  the sorted samples or the mean of the two middle values for an even count,
  and is unavailable without samples; `compare` holds, for a valid comparison,
  the build identity of B, the seed, the samples of B in the order taken, the
  configuration differences (C20), the ratio A/B with its interval, and the
  verdict of C28, A being the build of this record; it is unavailable with
  `not_requested` for a single build; when the ratio or the interval is
  undefined it keeps the identity of B, the seed, both sets of samples and the
  differences, marks the ratio and the interval unavailable with the reason of
  C21, and gives the verdict `inconclusive`; `allocation` is unavailable with
  `not_measured` in an uninstrumented run (C24) and never a measured zero.
- **V23.** `plan-view` is the plan of [chapter 11](11-plan-lock-fixtures.md)
  with every default resolved (G5) and the added keys `packages`, `files` and
  `tools`: the packages, every input file of V6 with its digest, and the `tool`
  lines of V9, with the linker, startup objects, native libraries and CRT
  linkage that a link would use, also before a link runs (X22, G22).
- **V24.** A query row carries `kind`, the query kind of D19; `scope` names the
  plan, target and configuration it holds for; `end.complete` is false when the
  collection is not known to be whole (D20, D21).
- **V32.** An answered `trap-witness` row has exactly `status` (C39), `witness`
  (C40, C45) and `evidence_class` set to `"static_estimate"` in `data`, with
  C14's pre-optimization IR identity given by I7, the row scope and ID, the
  declaration and step spans as source evidence, and the inlining chain empty
  at this stage.
- **V33.** In both witness queries an answered row has the selected D23
  declaration ID, the whole declaration span as delimited in J33, and `scope`
  consisting of the V7 plan ID, target ID and configuration separated by single
  spaces, with `witness` an ordered array of the step objects below.
- **V34.** An answered `noalloc-witness` row has exactly `declared` (a Boolean
  for the presence of `@noalloc`), `status` (C27), `witness` (C47) and
  `assumptions` (V35) in `data`.
- **V35.** The `assumptions` array contains one object per distinct C52 origin
  with `owner` the D23 declaration ID, `span` the origin's D3 span and `basis`
  the decoded allocation basis, callback assumption name or decoded trusted
  obligation, ordered by logical path, start, end, owner and basis under C10
  with an empty array for no assumptions.
- **V36.** An `unavailable` result for either witness query has `end.complete`
  false and one row with unavailable `id` and `span` and empty `data`, using
  `source_does_not_parse` for an unparseable input, `stage_not_reached` for
  checking or analysis blocked by errors, and `not_observable` for an analysis
  the toolchain does not provide, while `absent` has no rows (D21, V4, X19).

| Step member | Value |
|---|---|
| `kind` | For `trap-witness`, `call`, `unavailable` or a B10 identifier under C40 and C45. For `noalloc-witness`, `call`, `cleanup`, `allocation` or `unavailable` under C10 and C47. |
| `span` | The D3 source span of this step. |
| `owner` | The D23 ID of the declaration containing this step. |
| `callee` | The D23 ID of the resolved callee for this step, present exactly when there is such a callee and otherwise omitted, sorting as the empty string under C10. |

## Compact text

A tag and its keys in order; an indented line continues the list.

```
result MAJOR.MINOR COMMAND OUTCOME
plan    id inputs config toolchain rules format selectors view
policy  identity expected baseline rule_result report exemptions
rule    rule target outcome subjects uncertain violations exempted
exempt  rule target witness spans because
target  target product build runner check emit link exec
diag    code sev targets at span msg related rule fact subject witness
        rule_span because repair exempt path advice fixes id
item    id kind selected_by target outcome reason entered trap deadline_ms
        stdout stderr occurrences diagnostics
product target product path digest abi external_symbols native_libraries
        compiler_helpers
run     attempted launched exit trap signal timeout stdout stderr
bench   id target build unit units batch warmup checksum samples_ns stats
        allocation compare host
row     kind id span scope data
file    file status
explain code status successors meaning trigger fails passes rules occurrence
guide   bytes text
failure stage fingerprint target flags replay
time    stage ms
end     complete errors reports omitted more
```

- **V25.** The text of X17 is the first line above and then records in the
  order of this list: one `plan`, at most one `policy`, the `rule` records, the
  `exempt` records, the `target` records by target and product, the `diag`
  records in the order of `diagnostics`, the evidence records of the command
  (`product` records in the order of V31), the `time` records and one `end`;
  a record is one line ended by LF.
- **V26.** A record is its tag and then, for each key in the order listed, a
  tab and `key=value`, where `value` is the compact JSON of the same value in
  the JSON result, without spaces outside strings and with every character
  below U+0020 and U+007F written as a `\u` escape (D11, D12).
- **V27.** A text record omits a key whose JSON value is absent or empty, and
  `sev` when it is `error`; an unavailable value is written, as
  `key={"unavailable":"reason"}`, so that the text loses no reason; the JSON
  result omits no key except as V14 says and where V31 omits `products`.
- **V28.** In the text a stage is `[outcome, artifact]`, or `[outcome, reason]`
  when it is unavailable; the keys `id`, `inputs`, `config` and `rules` of
  `plan` are `plan_id`, `input_hash`, `configuration` and `rule_set`, and
  `view` is the plan view of V23, present for the command `plan` only.
- **V29.** A display limit removes `diag` records from the end only; `end` then
  gives the omitted count and, in `more`, the invocation that returns them, and
  `errors` and `reports` always count the full result (D8).
