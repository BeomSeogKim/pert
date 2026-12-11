# Check latency of the stage-0 compiler

Status: informative. This document records measurements of `pert check`
against the proposed latency acceptance thresholds. It defines no rule.

There are two sets. The first was taken at commit `bef0dbe`, on a machine
that other processes were loading heavily; it does not show that the
thresholds are met (see [Repeat at `bef0dbe`](#repeat-at-bef0dbe)). The
second, taken earlier at commit `84c7486`, met them on a lighter load; the
checker has gained many features since, and that set describes the checker
as it was then. The method is the same for both.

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
them. The CLI path is reported because it is what exists today; it met the same
thresholds in the earlier set.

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

Both sets ran on the same machine:

- Apple M4, 10 cores, 24 GiB memory
- macOS 27.2.1
- Go 1.27.4, darwin/arm64
- Other processes were running during the measurements; the spread between
  runs shows their effect.

## Repeat at `bef0dbe`

The same test, run three times in a row at commit `bef0dbe`. The load average
of the machine was about 5.6 at the start of the first run and 16.6 at the
end of the second; other jobs were running throughout. All times are in
milliseconds.

First run:

| Case | Path | Source bytes | p50 | p95 | max | Edit p95 | Repair p95 |
|---|---|---:|---:|---:|---:|---:|---:|
| milestone | in-process | 2401 | 17.70 | 19.01 | 20.39 | 18.57 | 19.46 |
| milestone | CLI | 2401 | 21.80 | 27.60 | 38.93 | 27.60 | 27.54 |
| milestone + 10x unrelated | in-process | 27357 | 36.51 | 49.63 | 61.57 | 50.59 | 46.44 |
| milestone + 10x unrelated | CLI | 27357 | 34.40 | 37.80 | 125.67 | 37.00 | 37.99 |
| public signature, 1 dependent | in-process | 2528 | 19.76 | 25.44 | 38.66 | 26.17 | 24.97 |
| public signature, 1 dependent | CLI | 2528 | 23.05 | 31.88 | 48.54 | 31.88 | 31.60 |
| public signature, 10 dependents | in-process | 3257 | 19.80 | 21.89 | 24.37 | 21.96 | 21.65 |
| public signature, 10 dependents | CLI | 3257 | 24.11 | 25.86 | 28.23 | 25.89 | 25.70 |
| public signature, 50 dependents | in-process | 6497 | 33.39 | 36.64 | 54.93 | 36.81 | 36.48 |
| public signature, 50 dependents | CLI | 6497 | 39.78 | 42.91 | 44.56 | 43.03 | 42.72 |

p95 over the three runs (lowest to highest):

| Case | In-process p95 | CLI p95 |
|---|---:|---:|
| milestone | 19.01 – 150.28 | 27.60 – 65.73 |
| milestone + 10x unrelated | 49.63 – 84.97 | 37.80 – 65.38 |
| public signature, 1 dependent | 19.69 – 37.43 | 25.73 – 38.84 |
| public signature, 10 dependents | 21.89 – 36.54 | 25.86 – 43.57 |
| public signature, 50 dependents | 36.64 – 69.52 | 42.91 – 65.66 |

What these runs support:

- Every case passed its correctness check: each timed step produced exactly
  the expected diagnostics.
- The p50 of the milestone case is 17.70, 20.07 and 33.27 ms in-process and
  21.80, 23.42 and 30.15 ms on the CLI, against 3.03 and 6.83 ms in the
  earlier set. The first run began under about the same load as the earlier
  set, so the increase is probably not load alone. It was not profiled and
  its cause is unknown.
- The highest p95 of the milestone case, in-process, is 150.28 ms, above the
  100 ms and 150 ms thresholds. The third run had the heaviest load and a
  maximum of 452.16 ms. Because the load was uncontrolled, these runs neither
  show that the thresholds are met nor that they are missed. A measurement on
  an idle machine is still needed.

## Earlier results, at `84c7486`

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

### Thresholds in the earlier set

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

This profile belongs to the earlier set at `84c7486`; it was not repeated.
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
