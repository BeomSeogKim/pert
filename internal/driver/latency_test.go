package driver

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"pert/internal/diag"
	"pert/internal/result"
)

// The latency benchmark replays edits and repairs on a copy of the
// milestone package and times pert check on each saved state. It is
// informative (docs/latency.md) and runs only when PERT_LATENCY=1, so it
// does not slow the ordinary test run:
//
//	PERT_LATENCY=1 go test ./internal/driver -run TestLatency -v -count=1 -timeout 30m
//
// PERT_LATENCY_STEPS overrides the number of measured steps (default 200);
// it must be at least 2, so that both edits and repairs are measured.

const (
	latencyWarmup = 20
	latencySteps  = 200
)

// latencyEdit is one defect: the text of app::codec::hot with the defect
// introduced, and the diagnostic codes check must report for it.
type latencyEdit struct {
	name  string
	text  func(hot string) string
	codes []string
}

// latencyEdits are the negative conformance defects, introduced into the
// milestone's codec module. Integer overflow of + - * is a run-time trap
// (E16); its check-time counterpart is a constant length that overflows.
var latencyEdits = []latencyEdit{
	{"wrong origin", func(hot string) string {
		return hot + "\nfn wrong_origin(src: read Bytes, other: read Bytes) -> Option<View<Bytes> from src> {\n" +
			"    return checked_slice(other, 0, len(other));\n}\n"
	}, []string{"LOAN.0006"}},
	{"mutation while borrowed", func(hot string) string {
		return hot + "\nfn mutate(byte: write u8) {\n    _ = byte;\n}\n\nfn mutation_while_borrowed() {\n" +
			"    var bytes: [u8; 1] = [0];\n    let view = bytes[..];\n    mutate(write bytes[0usize]);\n    _ = len(view);\n}\n"
	}, []string{"LOAN.0001"}},
	{"unknown allocation", func(hot string) string {
		return "import app::util;\n\n" + hot + "\n@noalloc\nfn hot_ident(byte: u8) -> u8 {\n    return util::ident(byte);\n}\n"
	}, []string{"COST.0002"}},
	{"constant overflow", func(hot string) string {
		return hot + "\nfn overflow() {\n    _ = [0u8; 0 - 1];\n}\n"
	}, []string{"CONST.0003"}},
	{"forbidden import", func(hot string) string {
		return "import app::os::example;\n\n" + hot + "\nfn use_example() {\n    example::example();\n}\n"
	}, []string{"RULE.0001"}},
}

// latencyResult is what one check of a saved state reported: the error
// codes, sorted, the outcome, the exit status and whether the
// diagnostic set is complete.
type latencyResult struct {
	codes    []string
	outcome  string
	exit     int
	complete bool
}

// judge accepts a result only when it is the complete diagnostic set
// want with the outcome and exit status V4 gives it: satisfied and 0
// without an error, violated and 1 with one (D5).
func (r latencyResult) judge(want []string) error {
	outcome, exit := "satisfied", 0
	if len(want) != 0 {
		outcome, exit = "violated", 1
	}
	switch {
	case !slices.Equal(r.codes, want):
		return fmt.Errorf("codes %v, want %v", r.codes, want)
	case !r.complete:
		return errors.New("the diagnostic set is incomplete")
	case r.outcome != outcome || r.exit != exit:
		return fmt.Errorf("outcome %q exit %d, want %q exit %d", r.outcome, r.exit, outcome, exit)
	}
	return nil
}

// latencyRun checks the package in dir once.
type latencyRun func(t *testing.T, dir string) latencyResult

func inProcessRun(t *testing.T, dir string) latencyResult {
	r := Check(dir)
	var codes []string
	for _, d := range r.Diagnostics {
		if d.Sev == diag.Error {
			codes = append(codes, d.Code)
		}
	}
	slices.Sort(codes)
	return latencyResult{codes, r.Outcome, result.ExitStatus(r.Outcome), r.End.Complete}
}

func cliRun(bin string) latencyRun {
	return func(t *testing.T, dir string) latencyResult {
		cmd := exec.Command(bin, "check")
		cmd.Dir = dir
		out, err := cmd.Output()
		var r latencyResult
		var exitErr *exec.ExitError
		switch {
		case errors.As(err, &exitErr):
			r.exit = exitErr.ExitCode()
		case err != nil:
			t.Fatal(err)
		}
		for line := range strings.Lines(string(out)) {
			switch {
			case strings.HasPrefix(line, "result "):
				if f := strings.Fields(line); len(f) == 4 {
					r.outcome = f[3]
				}
			case strings.HasPrefix(line, "diag\t"):
				if field(line, "sev") != "report" {
					r.codes = append(r.codes, field(line, "code"))
				}
			case strings.HasPrefix(line, "end\t"):
				r.complete = strings.Contains(line, "\tcomplete=true\t")
			}
		}
		slices.Sort(r.codes)
		return r
	}
}

// field returns the quoted value of key in a compact-text line.
func field(line, key string) string {
	_, rest, ok := strings.Cut(line, "\t"+key+`="`)
	if !ok {
		return ""
	}
	value, _, _ := strings.Cut(rest, `"`)
	return value
}

// latencyStep is one saved state: the file to write, its contents, and
// the codes check must report.
type latencyStep struct {
	path  string
	text  string
	codes []string
}

type latencyCase struct {
	name  string
	steps func(n int) []latencyStep
	dir   string
}

func TestLatency(t *testing.T) {
	if os.Getenv("PERT_LATENCY") != "1" {
		t.Skip("set PERT_LATENCY=1 to run the latency benchmark (docs/latency.md)")
	}
	steps, err := latencyStepCount(os.Getenv("PERT_LATENCY_STEPS"))
	if err != nil {
		t.Fatal(err)
	}
	toolchain, err := filepath.Abs(filepath.Join(milestoneDir, "toolchain"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, "pert/cmd/pert").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}

	var cases []latencyCase
	cases = append(cases, defectCase(t, "milestone", 0))
	cases = append(cases, defectCase(t, "milestone + 10x unrelated", 10))
	for _, n := range []int{1, 10, 50} {
		cases = append(cases, signatureCase(t, n))
	}

	t.Logf("steps=%d warmup=%d; ms from saved edit to the complete diagnostic set", steps, latencyWarmup)
	t.Logf("| case | path | source bytes | p50 | p95 | max | edit p95 | repair p95 |")
	t.Logf("|---|---|---:|---:|---:|---:|---:|---:|")
	for _, c := range cases {
		for _, path := range []struct {
			name string
			run  latencyRun
		}{{"in-process", inProcessRun}, {"cli", cliRun(bin)}} {
			all, edits, repairs := replay(t, c, path.run, steps)
			t.Logf("| %s | %s | %d | %.2f | %.2f | %.2f | %.2f | %.2f |", c.name, path.name, sourceBytes(t, c.dir),
				percentile(all, 50), percentile(all, 95), percentile(all, 100), percentile(edits, 95), percentile(repairs, 95))
		}
	}
}

// latencyStepCount reads the PERT_LATENCY_STEPS override: empty means
// the default, and fewer than 2 steps would leave the repair partition
// without a sample.
func latencyStepCount(s string) (int, error) {
	if s == "" {
		return latencySteps, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 2 {
		return 0, fmt.Errorf("PERT_LATENCY_STEPS=%q: want an integer of at least 2", s)
	}
	return n, nil
}

// replay runs the warm-up and the measured steps, alternating each edit
// with its repair, and checks every result against the expected codes.
func replay(t *testing.T, c latencyCase, run latencyRun, n int) (all, edits, repairs []float64) {
	seq := c.steps(latencyWarmup + n)
	for i, s := range seq {
		if err := os.WriteFile(filepath.Join(c.dir, s.path), []byte(s.text), 0o644); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		r := run(t, c.dir)
		ms := float64(time.Since(start).Nanoseconds()) / 1e6
		if err := r.judge(s.codes); err != nil {
			t.Fatalf("%s step %d: %v", c.name, i, err)
		}
		if i < latencyWarmup {
			continue
		}
		all = append(all, ms)
		if i%2 == 0 {
			edits = append(edits, ms)
		} else {
			repairs = append(repairs, ms)
		}
	}
	return all, edits, repairs
}

// percentile is the nearest-rank percentile of xs.
func percentile(xs []float64, p int) float64 {
	s := slices.Sorted(slices.Values(xs))
	rank := (p*len(s) + 99) / 100
	return s[max(rank, 1)-1]
}

func sourceBytes(t *testing.T, dir string) int {
	total := 0
	err := filepath.WalkDir(filepath.Join(dir, "src"), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		total += int(info.Size())
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return total
}

// latencyPackage copies the clean milestone package and adds the two
// unrelated modules the defects refer to: app::util and app::os::example.
func latencyPackage(t *testing.T) (dir, hot string) {
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(milestoneDir, "clean"))); err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "src/util.pert", "pub fn ident(byte: u8) -> u8 {\n    return byte;\n}\n")
	writeSource(t, dir, "src/os/example.pert", "pub fn example() {\n}\n")
	data, err := os.ReadFile(filepath.Join(dir, "src/codec/hot.pert"))
	if err != nil {
		t.Fatal(err)
	}
	return dir, string(data)
}

func writeSource(t *testing.T, dir, path, text string) {
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// defectCase cycles through latencyEdits. With scale > 0 it first adds
// copies of app::codec::hot under app::gen until the added source is at
// least scale times the milestone's source; check sees them on every run.
func defectCase(t *testing.T, name string, scale int) latencyCase {
	dir, hot := latencyPackage(t)
	if scale > 0 {
		base := sourceBytes(t, dir)
		for i := 0; sourceBytes(t, dir) < (scale+1)*base; i++ {
			writeSource(t, dir, fmt.Sprintf("src/gen/g%02d.pert", i), hot)
		}
	}
	steps := func(n int) []latencyStep {
		var seq []latencyStep
		for i := 0; len(seq) < n; i++ {
			e := latencyEdits[i%len(latencyEdits)]
			seq = append(seq, latencyStep{"src/codec/hot.pert", e.text(hot), e.codes})
			seq = append(seq, latencyStep{"src/codec/hot.pert", hot, nil})
		}
		return seq[:n]
	}
	return latencyCase{name, steps, dir}
}

// signatureCase adds app::lib::sig and n dependent modules that call its
// public function; the edit adds a parameter, which breaks every call
// with TYPE.0007 (Y21).
func signatureCase(t *testing.T, n int) latencyCase {
	dir, _ := latencyPackage(t)
	const sig = "src/lib/sig.pert"
	before := "pub fn scale(x: u32) -> u32 {\n    return x;\n}\n"
	after := "pub fn scale(x: u32, y: u32) -> u32 {\n    _ = y;\n    return x;\n}\n"
	writeSource(t, dir, sig, before)
	for i := range n {
		writeSource(t, dir, fmt.Sprintf("src/dep/d%02d.pert", i),
			"import app::lib::sig;\n\nfn use_scale(x: u32) -> u32 {\n    return sig::scale(x);\n}\n")
	}
	broken := slices.Repeat([]string{"TYPE.0007"}, n)
	steps := func(m int) []latencyStep {
		var seq []latencyStep
		for len(seq) < m {
			seq = append(seq, latencyStep{sig, after, broken}, latencyStep{sig, before, nil})
		}
		return seq[:m]
	}
	return latencyCase{fmt.Sprintf("public signature, dependents=%d", n), steps, dir}
}

// The benchmark's own checks, which run without PERT_LATENCY: the step
// override and the judgement of a result (R03 findings 13 and 14).
func TestLatencyHarness(t *testing.T) {
	for _, s := range []string{"0", "1", "-2", "2x", "x"} {
		if _, err := latencyStepCount(s); err == nil {
			t.Errorf("PERT_LATENCY_STEPS=%q accepted", s)
		}
	}
	if n, err := latencyStepCount(""); n != latencySteps || err != nil {
		t.Errorf("default: %d %v", n, err)
	}
	if n, err := latencyStepCount("2"); n != 2 || err != nil {
		t.Errorf("2: %d %v", n, err)
	}

	edit := []string{"TYPE.0007"}
	for _, tc := range []struct {
		name string
		r    latencyResult
		want []string
		ok   bool
	}{
		{"repair", latencyResult{nil, "satisfied", 0, true}, nil, true},
		{"edit", latencyResult{edit, "violated", 1, true}, edit, true},
		{"wrong code", latencyResult{[]string{"TYPE.0008"}, "violated", 1, true}, edit, false},
		{"incomplete", latencyResult{edit, "violated", 1, false}, edit, false},
		{"failed repair", latencyResult{nil, "missing_prerequisite", 2, true}, nil, false},
		{"exit without outcome", latencyResult{nil, "", 2, false}, nil, false},
	} {
		if err := tc.r.judge(tc.want); (err == nil) != tc.ok {
			t.Errorf("%s: judge %v", tc.name, err)
		}
	}

	// A command that exits 2 with no output is no repair.
	stub := filepath.Join(t.TempDir(), "pert")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := cliRun(stub)(t, t.TempDir()).judge(nil); err == nil {
		t.Error("a silent exit 2 passed as a repair")
	}
}
