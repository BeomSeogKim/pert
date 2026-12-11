package driver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
	"pert/internal/types"
)

var selectorName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

// Run selects one executable for the host and records its native process
// termination independently from the tool's exit status (X12, X24, V4–V5).
func Run(dir string, args []string) *result.Result {
	config, productName := "debug", ""
	deadline := 10 * time.Second
	var child []string
	seen := make(map[string]bool)
	u := unavailable("stage_not_reached")
	evidence := result.RunEvidence{Run: result.Run{Exit: u, Trap: u, Signal: u, Stdout: u, Stderr: u}}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			child = args[i+1:]
			break
		}
		if !seen[arg] && i+1 < len(args) {
			switch arg {
			case "--config":
				if validConfig(args[i+1]) {
					config = args[i+1]
					i++
					seen[arg] = true
					continue
				}
			case "--timeout-ms":
				if ms, err := strconv.ParseUint(args[i+1], 10, 31); err == nil && ms > 0 {
					deadline = time.Duration(ms) * time.Millisecond
					i++
					seen[arg] = true
					continue
				}
			}
		}
		if productName == "" && selectorName.MatchString(arg) {
			productName = arg
			continue
		}
		r := result.New("run", args, "invalid_invocation")
		r.Outcome, r.Evidence, r.End.Complete = "invalid_invocation", evidence, false
		recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation", fmt.Sprintf("Invalid run argument %q.", arg)))
		return r
	}

	c := executionCheck(dir)
	outcome, findings := c.run()
	target, hasHost := hostTarget(c.plan)
	var product plan.Product
	if c.plan != nil && outcome != "internal_failure" && outcome != "invalid_invocation" {
		var selection []diag.Occurrence
		product, selection = executableProduct(c.plan, productName)
		if len(selection) != 0 {
			outcome = "invalid_invocation"
			findings = append(findings, selection...)
		} else if !hasHost && outcome == "satisfied" {
			outcome = "invalid_invocation"
			findings = append(findings, inputError("TOOL.0001", "invalid_invocation", "Run requires a plan target supported by the native host.")...)
		}
	}
	r := executionResult(&c, "run", args, config, outcome)
	if outcome == "internal_failure" {
		evidence.Failure = executionFailure("run", args, "dependencies", "dependencies-unsupported", unavailable("not_observable"))
	}
	var selected result.Target
	if hasHost && product.Name != "" {
		selected = c.buildTarget(target.ID, product.Name, "stage_not_reached")
		if outcome == "satisfied" {
			selected.Runner = nativeRunner()
			c.runProduct(r, &selected, target, product, config, deadline, child, &evidence, &findings)
		}
	}
	c.recordExecutionTargets(r, &selected)
	if r.Outcome == "invalid_invocation" || r.Outcome == "internal_failure" {
		r.End.Complete = false
	}
	r.Evidence = evidence
	recordDiagnostics(r, c.targets(), findings)
	return r
}

func validConfig(config string) bool { return config == "debug" || config == "release" }

func executableProduct(p *plan.Plan, name string) (plan.Product, []diag.Occurrence) {
	var selected plan.Product
	for _, product := range p.Products {
		if product.Kind != "executable" || (name != "" && name != product.Name) {
			continue
		}
		if selected.Name != "" {
			return plan.Product{}, inputError("TOOL.0003", "invalid_invocation", "Select one executable product by its exact name.")
		}
		selected = product
	}
	if selected.Name == "" {
		return selected, inputError("TOOL.0001", "invalid_invocation", "No executable product matches the invocation.")
	}
	return selected, nil
}

func (c *checkRun) runProduct(r *result.Result, t *result.Target, target plan.Target, product plan.Product, config string,
	deadline time.Duration, child []string, evidence *result.RunEvidence, findings *[]diag.Occurrence) {
	prog := c.programFor(target.ID)
	m := moduleByPath(prog, product.Entry)
	main := findFunction(m, "main")
	missing, invalid := mainGrants(prog, main, target.ID)
	if len(invalid) != 0 {
		r.Outcome = "violated"
		t.Stages.Check = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
		*findings = append(*findings, invalid...)
		return
	}

	work, err := os.MkdirTemp("", "pert-run-")
	if err != nil {
		r.Outcome = "internal_failure"
		evidence.Failure = executionFailure("run", r.Selectors, "emit", "run-workdir", target.ID)
		*findings = append(*findings, executionFinding(target.ID, "TOOL.0011", err.Error(), diag.Error))
		return
	}
	defer os.RemoveAll(work)
	symbol := fmt.Sprintf("__pert_main_%x", product.Name)
	image, outcome, finding := c.linkExecutable(target, config, "none", symbol, work, &t.Stages, func() (string, string, error) {
		return c.lowerExecutable(m, main, missing, symbol, target)
	})
	if finding != nil {
		r.Outcome = outcome
		*findings = append(*findings, *finding)
		return
	}
	if image.build != "" {
		t.Build = image.build
	}
	done := c.measure("exec")
	defer done()
	outcome, code, msg := runChild(&evidence.Run, image, c.dir, child, missing, deadline)
	r.Outcome = outcome
	setExecutionStage(t, outcome == "exited_zero")
	if code != "" {
		d := executionFinding(target.ID, code, msg, diag.Error, "run")
		if trap, ok := evidence.Run.Trap.(runTrap); ok {
			d.Span = trap.Span
		}
		*findings = append(*findings, d)
	}
}

func findFunction(m *check.Module, name string) *syntax.FnDecl {
	if m != nil {
		for _, decl := range m.File.Decls {
			if fn, ok := decl.(*syntax.FnDecl); ok && fn.Name.Name == name {
				return fn
			}
		}
	}
	return nil
}

// A7, A27: validate the selected entry while the checker is fenced.
// G19: the stage-0 launcher has a system allocator grant.
func mainGrants(prog *check.Program, main *syntax.FnDecl, target string) (string, []diag.Occurrence) {
	fn := prog.Info.Defs[main.Name].(*check.Func)
	var findings []diag.Occurrence
	report := func(d diag.Occurrence) {
		d.Target = target
		findings = append(findings, d)
	}
	if fn.Type.Result != types.Typ[types.U8] {
		report(diag.At("AUTH.0006", diag.Error, main.Sp, "The language main must return u8."))
	}
	seen := make(map[string]bool)
	missing := ""
	for i, p := range main.Params {
		t := fn.Type.Params[i].Type
		grant, optional := t, false
		if opt, ok := t.(*types.Option); ok && p.Mode == syntax.NoMode {
			grant, optional = opt.Elem, true
		}
		named, ok := grant.(*types.Named)
		if !ok || named.Obj.Module != "" || !authorityName(named.Obj.Name) {
			report(diag.At("AUTH.0004", diag.Error, p.Sp, "A main parameter must be a grant K, read K, write K or Option<K>."))
			continue
		}
		name := named.Obj.Name
		if seen[name] {
			report(diag.At("AUTH.0005", diag.Error, p.Sp, "The grant "+name+" occurs more than once."))
		}
		seen[name] = true
		if missing == "" && !optional && !check.IsAllocator(grant) {
			missing = name
		}
	}
	return missing, findings
}

func (c *checkRun) lowerExecutable(m *check.Module, main *syntax.FnDecl, missing, symbol string, target plan.Target) (string, string, error) {
	prog := c.programFor(target.ID)
	unit := &ir.Module{Path: m.Path, Target: target.ID}
	for _, module := range productModules(m) {
		lowered, err := lower.Module(prog, module, target.ID)
		if err != nil {
			return "", "", err
		}
		unit.Funcs = append(unit.Funcs, lowered.Funcs...)
	}
	// A8: when a required grant is unavailable no child is started.
	entry := "int main(void) { return 0; }\n"
	if missing == "" {
		wrapper := lower.MainEntry(prog, main)
		wrapper.Exported = symbol
		unit.Funcs = append(unit.Funcs, wrapper)
		entry = "extern unsigned char PERT_ENTRY(void);\nint main(void) { return PERT_ENTRY(); }\n"
		if len(wrapper.Params) != 0 {
			entry = systemTestAllocator + `
extern unsigned char PERT_ENTRY(void *);
int main(void) {
    void *grant = &system_allocator;
    return PERT_ENTRY(&grant);
}
`
		}
	}
	ll, err := llvm.Emit(unit, target.ID, target.MinOS)
	return ll, entry, err
}

type runTrap struct {
	Kind string `json:"kind"`
	Span any    `json:"span"`
}

func runChild(e *result.Run, image nativeImage, dir string, args []string, missing string, deadline time.Duration) (outcome, code, msg string) {
	e.Attempted = true
	u := unavailable("not_observable")
	e.Exit, e.Trap, e.Signal, e.Stdout, e.Stderr = u, u, u, u, u
	if missing != "" {
		return "launch_failed", "TEST.0004", "The launcher has no required " + missing + " grant."
	}

	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, image.path, args...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.WaitDelay = time.Second
	stdout, stderr := sha256.New(), sha256.New()
	var tail outputTail
	cmd.Stdout = io.MultiWriter(stdout, &tail.stdoutBytes)
	cmd.Stderr = io.MultiWriter(stderr, &tail)
	if err := cmd.Start(); err != nil {
		return "launch_failed", "TOOL.0009", fmt.Sprintf("The executable did not start: %v", err)
	}
	e.Launched = true
	err := cmd.Wait()
	if !errors.Is(err, exec.ErrWaitDelay) {
		e.Stdout = testStream{Digest: fmt.Sprintf("sha256:%x", stdout.Sum(nil)), Bytes: int(tail.stdoutBytes)}
		e.Stderr = testStream{Digest: fmt.Sprintf("sha256:%x", stderr.Sum(nil)), Bytes: int(tail.stderrBytes)}
	}
	if err != nil && ctx.Err() == context.DeadlineExceeded {
		e.Timeout = true
		return "timeout", "TOOL.0008", fmt.Sprintf("The executable exceeded its deadline of %d ms.", deadline.Milliseconds())
	}
	if status := cmd.ProcessState; status != nil {
		if status.Exited() {
			e.Exit = status.ExitCode()
			if status.Success() {
				return "exited_zero", "", ""
			}
			return "exited_nonzero", "TOOL.0005", fmt.Sprintf("The executable exited with value %d.", status.ExitCode())
		}
		if ws, ok := status.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			signal := ws.Signal()
			if signal == syscall.SIGABRT {
				if trap := linkedTrapEvidence(image.llvm, tail.line.Bytes()); trap != nil {
					e.Trap = runTrap{Kind: trap.Kind, Span: trap.Span}
					return "trapped", "TOOL.0006", "The executable trapped with " + trap.Kind + "."
				}
			}
			e.Signal = signal.String()
			return "abnormal", "TOOL.0007", "The executable ended by signal " + signal.String() + "."
		}
	}
	e.Signal = "unknown"
	return "abnormal", "TOOL.0007", "The executable ended without a normal exit value."
}

type byteCount int

func (n *byteCount) Write(p []byte) (int, error) {
	*n += byteCount(len(p))
	return len(p), nil
}

// Retain the final trap line without buffering either child stream in full.
type outputTail struct {
	stdoutBytes, stderrBytes byteCount
	line                     bytes.Buffer
}

func (t *outputTail) Write(p []byte) (int, error) {
	n := len(p)
	t.stderrBytes.Write(p)
	const limit = 2*llvm.AssertOperandMaxBytes + 8192
	if i := bytes.LastIndexByte(p[:max(0, n-1)], '\n'); i >= 0 {
		t.line.Reset()
		p = p[i+1:]
	}
	if excess := t.line.Len() + len(p) - limit; excess > 0 {
		p = p[min(excess, len(p)):]
		t.line.Next(excess)
	}
	t.line.Write(p)
	return n, nil
}

// A1, A27.
func authorityName(name string) bool {
	switch name {
	case "Allocator", "Stdin", "Stdout", "Stderr", "FilesRead", "FilesWrite",
		"Network", "Clock", "Random", "Args", "EnvRead", "Threads":
		return true
	}
	return false
}
