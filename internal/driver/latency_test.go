package driver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pert/internal/diag"
)

// The latency benchmark replays edits and repairs on a copy of the
// milestone package and times pert check on each saved state. It is
// informative (docs/latency.md) and runs only when PERT_LATENCY=1, so it
// does not slow the ordinary test run:
//
//	PERT_LATENCY=1 go test ./internal/driver -run TestLatency -v -count=1 -timeout 30m
//
// PERT_LATENCY_STEPS overrides the number of measured steps (default 200).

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

// latencyRun checks the package in dir once and returns the error
// codes, sorted.
type latencyRun func(t *testing.T, dir string) []string

func inProcessRun(t *testing.T, dir string) []string {
	r := Check(dir)
	var codes []string
	for _, d := range r.Diagnostics {
		if d.Sev == diag.Error {
			codes = append(codes, d.Code)
		}
	}
	slices.Sort(codes)
	return codes
}

func cliRun(bin string) latencyRun {
	return func(t *testing.T, dir string) []string {
		cmd := exec.Command(bin, "check")
		cmd.Dir = dir
		out, err := cmd.Output()
		if _, exit := err.(*exec.ExitError); err != nil && !exit {
			t.Fatal(err)
		}
		var codes []string
		for line := range strings.Lines(string(out)) {
			if !strings.HasPrefix(line, "diag\t") {
				continue
			}
			code, sev := field(line, "code"), field(line, "sev")
			if sev != "report" {
				codes = append(codes, code)
			}
		}
		slices.Sort(codes)
		return codes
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
	steps := latencySteps
	if s := os.Getenv("PERT_LATENCY_STEPS"); s != "" {
		if _, err := fmt.Sscan(s, &steps); err != nil {
			t.Fatal(err)
		}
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

// replay runs the warm-up and the measured steps, alternating each edit
// with its repair, and checks every result against the expected codes.
func replay(t *testing.T, c latencyCase, run latencyRun, n int) (all, edits, repairs []float64) {
	seq := c.steps(latencyWarmup + n)
	for i, s := range seq {
		if err := os.WriteFile(filepath.Join(c.dir, s.path), []byte(s.text), 0o644); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		codes := run(t, c.dir)
		ms := float64(time.Since(start).Nanoseconds()) / 1e6
		if !slices.Equal(codes, s.codes) {
			t.Fatalf("%s step %d: codes %v, want %v", c.name, i, codes, s.codes)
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
// public function; the edit adds a parameter, which breaks every call.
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
	broken := inProcessRun(t, dir)
	if len(broken) != 0 {
		t.Fatalf("signature base: codes %v", broken)
	}
	writeSource(t, dir, sig, after)
	broken = inProcessRun(t, dir)
	writeSource(t, dir, sig, before)
	if len(broken) != n {
		t.Fatalf("signature edit with %d dependents: codes %v", n, broken)
	}
	steps := func(m int) []latencyStep {
		var seq []latencyStep
		for len(seq) < m {
			seq = append(seq, latencyStep{sig, after, broken}, latencyStep{sig, before, nil})
		}
		return seq[:m]
	}
	return latencyCase{fmt.Sprintf("public signature, dependents=%d", n), steps, dir}
}
