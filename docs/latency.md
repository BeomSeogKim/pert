# Check latency of the stage-0 compiler

Status: informative. This document records one set of measurements of
`pert check` against the proposed latency acceptance thresholds. It defines
no rule.

## Thresholds under test

The proposed thresholds, measured after warm-up while replaying 200
alternating edits and repairs on an arm64 Mac, are:

| Measure | Threshold |
|---|---:|
| warm p95, saved edit to first correct diagnostic | 100 ms |
| warm p95, saved edit to the complete affected diagnostic set, including the empty set after a repair | 150 ms |
| the same two measures with ten times as much unrelated, already-checked code | 110 ms, 150 ms |
| edits to a public signature | measured separately, by dependent count |
| project rules | evaluated inside the same thresholds |

## Method

The benchmark is the test `TestLatency` in
[`internal/driver/latency_test.go`](../internal/driver/latency_test.go). It
is skipped unless `PERT_LATENCY=1` is set, so `go test ./...` does not run
it.

### Package

Each case starts from a copy of the clean milestone package
(`internal/driver/testdata/milestone/clean`), with its plan, lock, policy
and three rule fixtures unchanged, and adds two small modules that the
defects refer to: `app::util` (one public function) and `app::os::example`
(one empty public function). This base checks as `satisfied` with no
diagnostic.

### Edit and repair sequence

Every step writes one source file and then runs `pert check` on the
package. Even steps introduce a defect into `app::codec::hot`; odd steps
restore the file's original text (the repair). The defects cycle in this
order, each the check-time form of a negative conformance case:

| Defect | Edit | Expected diagnostic |
|---|---|---|
| wrong origin | a function returns a view of `other` declared `from src` | `LOAN.0006` |
| mutation while borrowed | `write` access to an array while a view of it is live | `LOAN.0001` |
| unknown allocation | an `@noalloc` function calls `app::util::ident`, which declares no allocation contract | `COST.0002` |
| constant overflow | an array length `0 - 1` | `CONST.0003` |
| forbidden import | `app::codec::hot` imports and calls `app::os::example`, which rule `app::layers` forbids | `RULE.0001` |

Overflow of `+`, `-` and `*` at run time is a trap (spec E16), not a check
diagnostic; the overflow that check can report is an overflowing constant,
so that is the form used here.

Every step compares the error codes that check reports with the expected
codes: exactly the defect's code after an edit, and none after a repair. A
mismatch fails the test, so every timed step produced the correct, complete
diagnostic set.

Twenty steps of warm-up run first and are not recorded; then 200 steps are
recorded. Percentiles are nearest-rank over the 200 recorded steps; the
"edit" and "repair" columns cover the 100 steps of each kind.

### Timed interval

The clock starts when the write of the edited file has returned (the save)
and stops when the complete result is available.

Stage 0's checker is a batch checker: one run returns all diagnostics at
once, and nothing is reported before the run ends. The time to the first
correct diagnostic is therefore equal to the time to the complete
diagnostic set, and one number is reported for both.

### Two paths

- **CLI** (path a): one `pert check` process per step, started cold, with
  its standard output read to the end. This is what a coding agent sees
  today.
- **In-process** (path b): `driver.Check` called repeatedly in one process.
  This is not a server, a daemon or an incremental checker: every call
  reads, digests, parses and checks the whole package and its rule
  fixtures again, and nothing is kept between calls except what the Go
  runtime keeps warm (code pages, heap). It is the closest stand-in that
  stage 0 offers for the warm path the thresholds describe.

The thresholds speak of a warm measurement, so they are meant for a
resident checker; the in-process path is the measurement compared with
them. The CLI path is reported because it is what exists today, and it
meets the same thresholds.

### Ten times unrelated code

The 10x case adds copies of `app::codec::hot` as modules `app::gen::g00`,
`app::gen::g01`, ... until the added source is at least ten times the size
of the base package's source (17 modules, 24,956 bytes added to the base's 2,401).
Nothing in the edited module refers to them. Stage 0 keeps no state
between runs, so "already checked" code is checked again on every run, and
the policy's rules select these modules too; the case measures that full
cost.

### Public signature edits

These cases add a module `app::lib::sig` with
`pub fn scale(x: u32) -> u32` and N dependent modules `app::dep::dNN`, each
of which imports it and calls `sig::scale(x)`. The edit adds a second
parameter, which makes every call an error, so check reports exactly N
diagnostics; the repair restores the signature. N is 1, 10 and 50.

### Project rules

The milestone policy (three rules, `layers`, `hot` and `trust`) is read and
evaluated on every run of every case, and its six rule fixtures are checked
on every run; all numbers below include that work. The forbidden-import
defect is reported by a project rule.

## Machine

- Apple M4, 10 cores, 24 GiB memory
- macOS 27.2.1
- Go 1.27.4, darwin/arm64
- Other processes were running during the measurement (load average about
  5); the spread between runs below shows their effect.

## Results

One run, all times in milliseconds:

| Case | Path | Source bytes | p50 | p95 | max | Edit p95 | Repair p95 |
|---|---|---:|---:|---:|---:|---:|---:|
| milestone | in-process | 2401 | 3.03 | 3.58 | 4.03 | 3.58 | 3.45 |
| milestone | CLI | 2401 | 6.83 | 10.16 | 15.35 | 11.37 | 9.98 |
| milestone + 10x unrelated | in-process | 27357 | 13.34 | 15.60 | 18.07 | 15.75 | 14.98 |
| milestone + 10x unrelated | CLI | 27357 | 17.50 | 36.93 | 77.32 | 34.95 | 38.46 |
| public signature, 1 dependent | in-process | 2528 | 3.80 | 7.57 | 19.03 | 7.73 | 7.11 |
| public signature, 1 dependent | CLI | 2528 | 6.96 | 8.69 | 14.08 | 8.31 | 8.69 |
| public signature, 10 dependents | in-process | 3257 | 3.85 | 5.44 | 7.03 | 5.44 | 5.34 |
| public signature, 10 dependents | CLI | 3257 | 7.42 | 8.81 | 15.73 | 9.09 | 8.68 |
| public signature, 50 dependents | in-process | 6497 | 5.43 | 6.29 | 7.27 | 6.28 | 6.29 |
| public signature, 50 dependents | CLI | 6497 | 8.71 | 9.66 | 11.68 | 9.81 | 9.49 |

p95 over three runs on the same machine, in milliseconds (lowest to
highest):

| Case | In-process p95 | CLI p95 |
|---|---:|---:|
| milestone | 3.58 – 4.19 | 7.23 – 10.16 |
| milestone + 10x unrelated | 12.94 – 15.60 | 16.15 – 36.93 |
| public signature, 1 dependent | 3.79 – 7.57 | 7.21 – 8.69 |
| public signature, 10 dependents | 4.66 – 5.44 | 7.63 – 8.81 |
| public signature, 50 dependents | 6.29 – 7.07 | 9.66 – 10.14 |

### Thresholds

| Threshold | Measured p95 (in-process; CLI), highest of three runs | Result |
|---|---|---|
| 100 ms to the first correct diagnostic | 4.19; 10.16 | pass |
| 150 ms to the complete set | 4.19; 10.16 (same as above: batch checker) | pass |
| 110 ms with 10x unrelated code | 15.60; 36.93 | pass |
| 150 ms to the complete set with 10x unrelated code | 15.60; 36.93 | pass |
| public signature, by dependent count | 1: 7.57; 8.69 · 10: 5.44; 8.81 · 50: 7.07; 10.14 | reported; no threshold |
| project rules inside the thresholds | included in every number above | pass |

The single largest time, 77 ms (CLI, 10x case), is below every threshold.

## Where the time goes

A CPU profile of the in-process path (`-cpuprofile` on the same test)
shows:

- On the milestone-sized cases, about 90% of the time in `driver.Check` is
  file-system system calls: opening and listing directories and reading
  files. The main callers are the input and rule-set identities
  (`inputIdentity`, `policyIdentity`, `ruleFixtureIdentity`, through
  `addTreeDigests`), the fixture path check (`validateFixtures`,
  `exactFixturePath`, which lists each directory of a fixture path), module
  loading (`load.Modules`) and the fixture runs. Lexing, parsing,
  formatting and semantic checking together take under 10%.
- On the 10x case, file-system calls are about 60% and semantic checking
  about 30%, almost all of it in the loan checker (`check.LoansTarget`,
  `loanWorklist`, including copies of loan sets in `maps.Copy`); formatting
  is about 6%.
- The cost of a public signature edit grows with the number of dependent
  modules mostly through the extra files read and digested, not through
  the dependents' diagnostics.

These are observations, not changes: the checker was not modified for this
measurement. A resident checker that kept file digests and per-module
results between runs would remove most of the measured time; it should be
measured again when it exists.

## Reproduce

From the root of the repository:

```sh
PERT_LATENCY=1 go test ./internal/driver -run TestLatency -v -count=1 -timeout 30m
```

The test builds `cmd/pert` into a temporary directory for the CLI path and
sets `PERT_TOOLCHAIN_ROOT` to the milestone toolchain itself. Set
`PERT_LATENCY_STEPS` to change the number of recorded steps (default 200).
Add `-cpuprofile cpu.out` and read it with `go tool pprof` for the profile.
