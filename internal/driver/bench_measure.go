package driver

import (
	"fmt"
	"math"
	"math/rand/v2"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"pert/internal/diag"
	"pert/internal/result"
)

const bootstrapResamples = 1000

type benchStats struct {
	Min    int64   `json:"min"`
	Median float64 `json:"median"`
	Max    int64   `json:"max"`
}

type benchComparison struct {
	Against     string   `json:"against"`
	Seed        string   `json:"seed"`
	SamplesBNS  []int64  `json:"samples_b_ns"`
	Differences []string `json:"differences"`
	Ratio       any      `json:"ratio"`
	Interval    any      `json:"interval"`
	Method      string   `json:"method"`
	Resamples   int      `json:"resamples"`
	Margin      any      `json:"margin"`
	Verdict     string   `json:"verdict"`
}

func (b *benchBuild) measureBenchmarks(other *benchBuild, opts benchOptions, args []string) ([]result.Bench, string, []diag.Occurrence) {
	host := benchHost()
	var findings []diag.Occurrence
	records := []result.Bench{}
	outcome := "measured"
	if other != nil {
		outcome = "compared"
	}
	execOK := true
	for _, id := range b.selected {
		item := b.cases[id]
		record := result.Bench{ID: id, Target: b.target.ID, Build: b.image.build, Unit: item.Unit,
			Units: item.Units, Batch: item.Batch, Warmup: item.Warmup, Checksum: item.Checksum,
			SamplesNS: []int64{}, Stats: unavailable("not_measured"), Allocation: unavailable("not_measured"),
			Compare: unavailable("not_requested"), Host: host}
		sampleB := []int64{}
		mismatch, allocation, err := b.measureCase(item, other, opts, &record.SamplesNS, &sampleB)
		if len(record.SamplesNS) > 0 {
			sorted := slices.Clone(record.SamplesNS)
			slices.Sort(sorted)
			middle := len(sorted) / 2
			median := float64(sorted[middle])
			if len(sorted)%2 == 0 {
				median = (float64(sorted[middle-1]) + median) / 2
			}
			record.Stats = benchStats{Min: sorted[0], Median: median, Max: sorted[len(sorted)-1]}
		}
		if opts.instrumentation == "allocation" {
			switch {
			case b.opaque:
				record.Allocation = unavailable("not_observable")
			case len(record.SamplesNS) > 0:
				record.Allocation = allocation
			}
			if b.opaque || (other != nil && other.opaque) {
				findings = append(findings, executionFinding(b.target.ID, "COST.0013",
					"Opaque foreign code prevents complete allocation coverage for "+id+".", diag.Report, "bench", id))
			}
		}
		if other != nil {
			comparison := compareBench(item, b, other, opts.seed, record.SamplesNS, sampleB, mismatch || err != nil)
			record.Compare = comparison
			if comparison.Verdict == "inconclusive" && !mismatch {
				if outcome == "compared" {
					outcome = "inconclusive"
				}
				code, msg := "BENCH.0005", "The comparison is inconclusive for "+id+"."
				if _, available := comparison.Ratio.(float64); !available {
					code, msg = "BENCH.0006", "Complete matched timing evidence is unavailable for "+id+"."
				}
				findings = append(findings, executionFinding(b.target.ID, code, msg, diag.Report, "bench", id))
			}
		}
		records = append(records, record)
		switch {
		case mismatch:
			outcome = "checksum_mismatch"
			findings = append(findings, executionFinding(b.target.ID, "BENCH.0003",
				"A return value differs from the declared checksum for "+id+".", diag.Error, "bench", id))
		case err != nil:
			execOK = false
			if other == nil {
				// V4 has no benchmark outcome for a failed measurement process.
				b.internalFailure(args, "exec", "bench-measurement", err)
				findings = append(findings, b.findings...)
				outcome = b.outcome
			}
		}
		if outcome == "internal_failure" {
			break
		}
	}
	execOK = execOK && outcome != "checksum_mismatch"
	setExecutionStage(&b.record, execOK)
	return records, outcome, findings
}

// C19–C21, C30–C31: use one opaque harness per arm, finish warm-up before
// timing, and record each pair before starting the next one.
func (b *benchBuild) measureCase(item *benchCase, other *benchBuild, opts benchOptions,
	samplesA, samplesB *[]int64) (mismatch bool, allocation allocationCounts, err error) {
	a, err := b.startArm(item)
	if err != nil {
		return false, allocation, err
	}
	finish := func(arm *benchArm, owner *benchBuild) {
		defer owner.measure("teardown")()
		if err != nil {
			arm.close()
		} else if wait := arm.finish(); wait != nil {
			err = wait
		}
	}
	defer finish(a, b)
	var armB *benchArm
	if other != nil {
		armB, err = other.startArm(other.cases[item.ID])
		if err != nil {
			return false, allocation, err
		}
		defer finish(armB, other)
	}

	read := func(arm *benchArm, owner *benchBuild, measure bool) (benchSample, error) {
		stage := "setup"
		if measure {
			stage = "exec"
		}
		defer owner.measure(stage)()
		sample, err := arm.sample(measure)
		if opts.instrumentation == "allocation" {
			owner.elapsed["instrumentation"] += float64(sample.instrumentNS) / float64(time.Millisecond)
		}
		return sample, err
	}
	warm := func(arm *benchArm, owner *benchBuild) (bool, error) {
		for range item.Warmup {
			sample, err := read(arm, owner, false)
			if err != nil || sample.mismatch {
				return sample.mismatch, err
			}
		}
		return false, nil
	}
	if mismatch, err = warm(a, b); err != nil || mismatch {
		return mismatch, allocation, err
	}
	if armB != nil {
		if mismatch, err = warm(armB, other); err != nil || mismatch {
			return mismatch, allocation, err
		}
	}

	sampleA := func() (bool, error) {
		sample, err := read(a, b, true)
		if err == nil {
			*samplesA = append(*samplesA, sample.ns)
			allocation.Attempts += sample.counts.Attempts
			allocation.Successes += sample.counts.Successes
			allocation.RequestedBytes += sample.counts.RequestedBytes
			allocation.GrantedBytes += sample.counts.GrantedBytes
		}
		return sample.mismatch, err
	}
	sampleOther := func() (bool, error) {
		sample, err := read(armB, other, true)
		if err == nil {
			*samplesB = append(*samplesB, sample.ns)
		}
		return sample.mismatch, err
	}

	order := rand.NewPCG(opts.seed, 0)
	for range item.Samples {
		if armB == nil {
			if mismatch, err = sampleA(); err != nil || mismatch {
				return mismatch, allocation, err
			}
			continue
		}
		first, second := sampleA, sampleOther
		if order.Uint64()&1 != 0 {
			first, second = second, first
		}
		if mismatch, err = first(); err != nil || mismatch {
			return mismatch, allocation, err
		}
		if mismatch, err = second(); err != nil || mismatch {
			return mismatch, allocation, err
		}
	}
	return false, allocation, nil
}

// C20, C21, C28, C30, V22. The separate PCG streams are keyed by
// (seed, 0) for order and (seed, 1) for resampling.
func compareBench(item *benchCase, a, b *benchBuild, seed uint64, samplesA, samplesB []int64, invalidArm bool) benchComparison {
	u := unavailable("not_measured")
	comparison := benchComparison{Against: b.image.build, Seed: strconv.FormatUint(seed, 10),
		SamplesBNS: samplesB, Differences: []string{}, Ratio: u, Interval: u,
		Method: "pcg64-low-bit-order-mod-rejection-bootstrap-linear-r7", Resamples: bootstrapResamples,
		Margin: unavailable("not_requested"), Verdict: "inconclusive"}
	if item.Margin != nil {
		comparison.Margin = *item.Margin
	}
	if a.config != b.config {
		comparison.Differences = append(comparison.Differences, fmt.Sprintf("configuration: %s vs %s", a.config, b.config))
	}
	if a.planID != b.planID {
		comparison.Differences = append(comparison.Differences, fmt.Sprintf("plan: %s vs %s", a.planID, b.planID))
	}
	if invalidArm || len(samplesA) != item.Samples || len(samplesB) != item.Samples {
		return comparison
	}
	ratios := make([]float64, len(samplesA))
	for i, ns := range samplesB {
		if ns == 0 {
			comparison.Ratio, comparison.Interval = unavailable("not_observable"), unavailable("not_observable")
			return comparison
		}
		ratios[i] = float64(samplesA[i]) / float64(ns)
	}
	sorted := slices.Clone(ratios)
	slices.Sort(sorted)
	comparison.Ratio = benchQuantile(sorted, .5)
	rng := rand.NewPCG(seed, 1)
	medians, resample := make([]float64, bootstrapResamples), make([]float64, len(ratios))
	for i := range medians {
		for j := range resample {
			resample[j] = ratios[benchResampleIndex(rng, uint64(len(ratios)))]
		}
		slices.Sort(resample)
		medians[i] = benchQuantile(resample, .5)
	}
	slices.Sort(medians)
	interval := [2]float64{benchQuantile(medians, .025), benchQuantile(medians, .975)}
	comparison.Interval = interval
	if item.Margin != nil {
		upper := 1 + *item.Margin
		lower := 1 / upper
		switch {
		case interval[0] >= lower && interval[1] <= upper:
			comparison.Verdict = "equivalent"
		case interval[0] > upper:
			comparison.Verdict = "a_loses"
		case interval[1] < lower:
			comparison.Verdict = "b_loses"
		}
	}
	return comparison
}

func benchResampleIndex(rng *rand.PCG, n uint64) uint64 {
	// Discard the short prefix to sample every residue with equal probability.
	for {
		if draw := rng.Uint64(); draw >= -n%n {
			return draw % n
		}
	}
}

func benchQuantile(sorted []float64, q float64) float64 {
	at := q * float64(len(sorted)-1)
	lo, hi := int(math.Floor(at)), int(math.Ceil(at))
	return sorted[lo] + (at-float64(lo))*(sorted[hi]-sorted[lo])
}

// C22: use observed host properties and mark the other settings unavailable.
func benchHost() result.Host {
	probe := func(command string, args ...string) any {
		out, err := exec.Command(command, args...).Output()
		if value := strings.TrimSpace(string(out)); err == nil && value != "" {
			return value
		}
		return unavailable("not_observable")
	}
	return result.Host{CPU: probe("/usr/sbin/sysctl", "-n", "machdep.cpu.brand_string"),
		OS: probe("/usr/bin/sw_vers", "-productVersion"), Clock: "clock_gettime(CLOCK_MONOTONIC)",
		Concurrency: "one benchmark batch at a time", Affinity: unavailable("not_observable"), Power: unavailable("not_observable")}
}
