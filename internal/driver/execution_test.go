package driver

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"pert/internal/plan"
	"pert/internal/result"
)

func TestRunChildArgumentsAndStreams(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "entry")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s\\0' \"$@\"\nprintf '\\377\\n' >&2\nexit 7\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	evidence := result.Run{}
	outcome, code, _ := runChild(&evidence, nativeImage{path: exe}, dir, []string{"--json", "", "a b"}, "", time.Second)
	if outcome != "exited_nonzero" || code != "TOOL.0005" || evidence.Exit != 7 {
		t.Fatalf("tool and child status: %s %s %+v", outcome, code, evidence)
	}
	stdout := []byte("--json\x00\x00a b\x00")
	stderr := []byte{0xff, '\n'}
	if evidence.Stdout != (testStream{Digest: plan.FileDigest(stdout), Bytes: len(stdout)}) ||
		evidence.Stderr != (testStream{Digest: plan.FileDigest(stderr), Bytes: len(stderr)}) {
		t.Fatalf("byte streams: %+v", evidence)
	}
}

func TestBenchPairedVerdicts(t *testing.T) {
	margin := .25
	item := &benchCase{Benchmark: plan.Benchmark{Samples: 3, Margin: &margin}}
	a, b := &benchBuild{config: "debug"}, &benchBuild{config: "release"}
	for _, test := range []struct {
		name    string
		a, b    []int64
		ratio   any
		verdict string
	}{
		{"equivalent", []int64{10, 20, 30}, []int64{10, 20, 30}, 1.0, "equivalent"},
		{"a loses", []int64{4, 40, 400}, []int64{2, 20, 200}, 2.0, "a_loses"},
		{"b loses", []int64{1, 10, 100}, []int64{2, 20, 200}, .5, "b_loses"},
		{"missing mate", []int64{1, 10}, []int64{2}, unavailable("not_measured"), "inconclusive"},
		{"zero B", []int64{1, 10, 100}, []int64{2, 0, 200}, unavailable("not_observable"), "inconclusive"},
		{"paired median", []int64{10, 20, 60}, []int64{5, 20, 10}, 2.0, "inconclusive"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := compareBench(item, a, b, 123, test.a, test.b, false)
			if got.Verdict != test.verdict || got.Ratio != test.ratio ||
				!reflect.DeepEqual(got.SamplesBNS, test.b) ||
				!reflect.DeepEqual(got, compareBench(item, a, b, 123, test.a, test.b, false)) {
				t.Fatalf("paired comparison: %+v", got)
			}
			if interval, ok := got.Interval.([2]float64); test.name == "paired median" &&
				(!ok || interval != [2]float64{1, 6}) {
				t.Fatalf("seeded whole-pair bootstrap interval: %v", got.Interval)
			}
		})
	}
}

func TestBenchPairedInvalidArmWithFullSamples(t *testing.T) {
	margin := .25
	item := &benchCase{Benchmark: plan.Benchmark{Samples: 1, Margin: &margin}}
	a, b := &benchBuild{}, &benchBuild{}
	got := compareBench(item, a, b, 1, []int64{2}, []int64{2}, true)
	if got.Verdict != "inconclusive" || got.Ratio != unavailable("not_measured") ||
		!reflect.DeepEqual(got.SamplesBNS, []int64{2}) {
		t.Fatalf("sample evidence must survive a failed arm without yielding a comparison: %+v", got)
	}
}

func TestBenchHarnessReplyDeadline(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	arm := benchArm{evidence: r, reply: bufio.NewScanner(r)}
	if _, err := arm.readReply(time.Millisecond); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("unresponsive arm: %v", err)
	}
}
