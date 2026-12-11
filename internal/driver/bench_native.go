package driver

import (
	"bufio"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
)

// Limit time spent waiting for a harness reply. C31 retains any sample
// already recorded when a worker fails to return a mate.
const benchHarnessDeadline = time.Minute

//go:embed bench_harness.c.txt
var benchHarness string

func (b *benchBuild) build(instrumentation string, args []string) {
	b.findings = nil
	b.record.Runner = nativeRunner()
	var err error
	b.work, err = os.MkdirTemp("", "pert-bench-")
	if err != nil {
		b.internalFailure(args, "emit", "bench-workdir", err)
		return
	}
	var outcome string
	var finding *diag.Occurrence
	b.image, outcome, finding = b.linkExecutable(b.target, b.config, instrumentation, "main",
		b.work, &b.record.Stages, func() (string, string, error) {
			return b.lowerHarness(instrumentation == "allocation")
		})
	if finding != nil {
		b.outcome, b.findings = outcome, []diag.Occurrence{*finding}
		return
	}
	if b.image.build == "" {
		b.internalFailure(args, "link", "bench-build-identity", errors.New("cannot identify the benchmark build tools"))
		return
	}
	b.record.Build = b.image.build
}

func (b *benchBuild) internalFailure(args []string, stage, fingerprint string, err error) {
	b.outcome = "internal_failure"
	b.failure = executionFailure("bench", args, stage, fingerprint, b.target.ID)
	b.findings = append(b.findings, executionFinding(b.target.ID, "TOOL.0011", err.Error(), diag.Error))
}

func (b *benchBuild) lowerHarness(instrument bool) (string, string, error) {
	unit := &ir.Module{Path: b.plan.Package, Target: b.target.ID}
	var entry, functions strings.Builder
	if instrument {
		entry.WriteString("#define PERT_COUNT_ALLOCATIONS 1\n")
	}
	entry.WriteString("#include <stdint.h>\n")
	entry.WriteString("typedef uint64_t (*bench_fn)(const unsigned char *, uint64_t);\n")
	seen := make(map[*check.Module]bool)
	for _, id := range b.order {
		item := b.cases[id]
		for _, module := range productModules(item.module) {
			if seen[module] {
				continue
			}
			seen[module] = true
			lowered, err := lower.Module(b.program, module, b.target.ID)
			if err != nil {
				return "", "", err
			}
			for _, fn := range lowered.Funcs {
				b.opaque = b.opaque || fn.Extern
			}
			unit.Funcs = append(unit.Funcs, lowered.Funcs...)
		}
		symbol := fmt.Sprintf("__pert_bench_%d", item.index)
		unit.Funcs = append(unit.Funcs, lower.BenchEntry(b.program, item.fn, symbol))
		fmt.Fprintf(&entry, "extern uint64_t %s(const unsigned char *, uint64_t);\n", symbol)
		fmt.Fprintf(&functions, "    %s,\n", symbol)
	}
	fmt.Fprintf(&entry, "static const bench_fn functions[] = {\n%s};\n", functions.String())
	entry.WriteString(benchHarness)
	emit := llvm.Emit
	if instrument {
		emit = llvm.EmitWithAllocationCounters
	}
	ll, err := emit(unit, b.target.ID, b.target.MinOS)
	return ll, entry.String(), err
}

type allocationCounts struct {
	Attempts       uint64 `json:"attempts"`
	Successes      uint64 `json:"successes"`
	RequestedBytes uint64 `json:"requested_bytes"`
	GrantedBytes   uint64 `json:"granted_bytes"`
}

type benchArm struct {
	cmd      *exec.Cmd
	request  io.WriteCloser
	evidence *os.File
	reply    *bufio.Scanner
}

func (b *benchBuild) startArm(item *benchCase) (*benchArm, error) {
	defer b.measure("setup")()
	path := filepath.Join(b.work, "fixture-"+item.ID)
	if err := os.WriteFile(path, item.fixture, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(b.image.path, strconv.Itoa(item.index), path, strconv.Itoa(item.Batch), item.Checksum)
	cmd.Dir, cmd.Env = b.work, []string{}
	cmd.WaitDelay = time.Second
	request, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		request.Close()
		return nil, err
	}
	cmd.ExtraFiles = []*os.File{writer}
	err = cmd.Start()
	writer.Close()
	if err != nil {
		request.Close()
		reader.Close()
		return nil, err
	}
	arm := &benchArm{cmd: cmd, request: request, evidence: reader, reply: bufio.NewScanner(reader)}
	line, err := arm.readReply(benchHarnessDeadline)
	if err != nil || line != "ready" {
		arm.close()
		if err != nil {
			return nil, fmt.Errorf("benchmark harness setup: %w", err)
		}
		return nil, errors.New("benchmark harness sent an invalid setup record")
	}
	return arm, nil
}

func (arm *benchArm) close() {
	arm.request.Close()
	arm.evidence.Close()
	arm.cmd.Process.Kill()
	arm.cmd.Wait()
}

func (arm *benchArm) finish() error {
	arm.request.Close()
	defer arm.evidence.Close()
	deadline := time.AfterFunc(benchHarnessDeadline, func() { arm.cmd.Process.Kill() })
	defer deadline.Stop()
	return arm.cmd.Wait()
}

func (arm *benchArm) readReply(timeout time.Duration) (string, error) {
	if err := arm.evidence.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return "", err
	}
	if !arm.reply.Scan() {
		if err := arm.reply.Err(); err != nil {
			return "", err
		}
		return "", io.ErrUnexpectedEOF
	}
	return arm.reply.Text(), nil
}

type benchSample struct {
	ns           int64
	counts       allocationCounts
	instrumentNS int64
	mismatch     bool
}

func (arm *benchArm) sample(measure bool) (benchSample, error) {
	request := "w\n"
	if measure {
		request = "s\n"
	}
	if _, err := io.WriteString(arm.request, request); err != nil {
		return benchSample{}, err
	}
	line, err := arm.readReply(benchHarnessDeadline)
	if err != nil {
		return benchSample{}, fmt.Errorf("benchmark harness stopped before returning a sample: %w", err)
	}
	record := strings.Fields(line)
	if len(record) != 7 || (record[0] != "ok" && record[0] != "mismatch") {
		return benchSample{}, errors.New("invalid benchmark harness result")
	}
	var values [6]uint64
	for i, field := range record[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return benchSample{}, fmt.Errorf("invalid benchmark sample: %w", err)
		}
		values[i] = value
	}
	return benchSample{ns: int64(values[0]), mismatch: record[0] == "mismatch",
		counts: allocationCounts{values[1], values[2], values[3], values[4]}, instrumentNS: int64(values[5])}, nil
}
