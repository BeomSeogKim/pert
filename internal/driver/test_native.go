package driver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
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

// testRun builds and runs the selected tests of one target.
type testRun struct {
	*checkRun
	target plan.Target
	config string
	cases  []testCase
	stages *result.Stages

	work         string // private build directory, removed after the run
	ll           string // the emitted LLVM text, which holds every trap record
	buildFinding *diag.Occurrence
	diagnostics  map[string][]diag.Occurrence // by item ID and target

	// arm starts a test's deadline: it calls expire once the deadline
	// has passed, and the returned stop cancels it. Nil means a wall-clock
	// timer; tests replace it to order the deadline after an event.
	arm func(d time.Duration, expire func()) (stop func() bool)
}

type testRunner struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	Mode string `json:"mode"`
}

// The entry reports on this descriptor that it entered the selected test
// body and that the body returned (X10, V20); the test's own standard
// output and standard error stay unmixed.
const (
	entryMarker  = "entered\n"
	returnMarker = "returned\n"
)

func (t *testRun) execute() ([]testItem, any) {
	t.diagnostics = make(map[string][]diag.Occurrence)
	var items, runnable []testItem
	var cases []testCase
	for _, tc := range t.cases {
		switch {
		case tc.kind == "compile_fixture":
			items = append(items, t.unavailableItem(tc, "compile fixtures are not run in stage 0"))
		default:
			cases = append(cases, tc)
			runnable = append(runnable, newTestItem(t.plan, tc, t.target.ID, "", ""))
		}
	}
	notRequested := result.Stage{Outcome: "not_requested", Artifact: unavailable("not_requested")}
	if len(cases) == 0 {
		t.stages.Emit, t.stages.Link, t.stages.Exec = notRequested, notRequested, notRequested
		return items, unavailable("not_requested")
	}
	if t.target.ID != darwinARM64 || runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		none := result.Stage{Outcome: "unavailable", Reason: "no_runner", Artifact: unavailable("no_runner")}
		t.stages.Emit, t.stages.Link, t.stages.Exec = none, none, none
		for _, tc := range cases {
			items = append(items, t.unavailableItem(tc, "no runner for "+t.target.ID+" on this host"))
		}
		return items, unavailable("no_runner")
	}
	runner := testRunner{OS: "macos", Arch: "aarch64", Mode: "native"}

	exe := t.build(cases)
	if t.work != "" {
		defer os.RemoveAll(t.work)
	}
	if exe == "" {
		for i := range runnable {
			runnable[i].Outcome, runnable[i].Reason = "unavailable", "stage_not_reached"
		}
		return append(items, runnable...), runner
	}

	// J11, X11: at most max_parallel children run at once; each item has
	// its own slot, so the order of the result never depends on scheduling.
	done := t.measure("exec")
	findings := make([][]diag.Occurrence, len(cases))
	slots := make(chan struct{}, max(1, t.plan.Tests.MaxParallel))
	var wg sync.WaitGroup
	for i, tc := range cases {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			findings[i] = t.runTest(exe, tc, &runnable[i])
		}()
	}
	wg.Wait()
	done()
	t.stages.Exec = result.Stage{Outcome: "ok", Artifact: unavailable("not_observable")}
	for i, tc := range cases {
		if runnable[i].Outcome == "unavailable" {
			t.stages.Exec = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
		}
		t.diagnostics[tc.id+"\n"+t.target.ID] = findings[i]
	}
	return append(items, runnable...), runner
}

// X10, Q30: an item that cannot run is unavailable, with TEST.0009.
func (t *testRun) unavailableItem(tc testCase, reason string) testItem {
	t.diagnostics[tc.id+"\n"+t.target.ID] = []diag.Occurrence{itemFinding("TEST.0009", tc, t.target.ID,
		fmt.Sprintf("Test %s is unavailable: %s.", tc.id, reason))}
	return newTestItem(t.plan, tc, t.target.ID, "unavailable", reason)
}

// build produces one test executable for the package and configuration:
// the modules that define the selected tests and their imports, plus a
// generated C entry that runs the test named by its argument (Q-K). It
// returns "" after recording the failing stage.
func (t *testRun) build(cases []testCase) string {
	fail := func(stage *result.Stage, code, msg string) string {
		reason := "not_observable"
		stage.Outcome = "failed"
		if code == "TARGET.0004" {
			reason = "missing_prerequisite"
			stage.Outcome, stage.Reason = "unavailable", reason
		}
		stage.Artifact = unavailable(reason)
		t.buildFinding = &diag.Occurrence{Target: t.target.ID, Code: code, Sev: diag.Error, Span: unavailable(reason), Msg: msg}
		return ""
	}
	// G13, G20: the same native prerequisites as a product build.
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		return fail(&t.stages.Emit, "TARGET.0004", "Cannot locate xcrun for the macOS SDK.")
	}
	sdkOutput, err := exec.Command(xcrun, "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		return fail(&t.stages.Emit, "TARGET.0004", "Cannot locate the macOS SDK with xcrun.")
	}
	sdk := strings.TrimSpace(string(sdkOutput))
	if info, err := os.Stat(sdk); err != nil || !info.IsDir() {
		return fail(&t.stages.Emit, "TARGET.0004", "The macOS SDK directory is unavailable.")
	}
	if err := exec.Command(xcrun, "--find", "clang").Run(); err != nil {
		return fail(&t.stages.Emit, "TARGET.0004", "Cannot locate clang with xcrun.")
	}

	// The test executable stays apart from the product library (Q-I).
	parent := filepath.Join(t.dir, "build", t.target.ID, t.config, "test")
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fail(&t.stages.Emit, "TARGET.0007", fmt.Sprintf("Cannot create the test build directory: %v", err))
	}
	if t.work, err = os.MkdirTemp(parent, t.plan.Package+"-"); err != nil {
		return fail(&t.stages.Emit, "TARGET.0007", fmt.Sprintf("Cannot stage the test build: %v", err))
	}
	abs, err := filepath.Abs(t.work)
	if err != nil {
		return fail(&t.stages.Emit, "TARGET.0007", err.Error())
	}
	opt := "-O0"
	if t.config == "release" {
		opt = "-O2"
	}
	descriptor := t.program.TargetDescriptor(t.target.ID)
	clang := func(args ...string) error {
		cmd := exec.Command(xcrun, append([]string{"clang", "-target", "arm64-apple-macosx" + t.target.MinOS,
			opt, "-mcpu=" + descriptor.CPUBaseline, "-isysroot", sdk, "-ffile-prefix-map=" + abs + "=."}, args...)...)
		cmd.Dir = t.work
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("clang: %w\n%s", err, strings.TrimSpace(string(output)))
		}
		return nil
	}

	done := t.measure("emit")
	ll, entry, err := t.lowerTests(cases)
	if err == nil {
		t.ll = ll
		err = os.WriteFile(filepath.Join(t.work, "tests.ll"), []byte(ll), 0o644)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(t.work, "entry.c"), []byte(entry), 0o644)
	}
	if err == nil {
		err = clang("-c", "tests.ll", "-o", "tests.o")
	}
	if err == nil {
		err = clang("-c", "entry.c", "-o", "entry.o")
	}
	done()
	if err != nil {
		return fail(&t.stages.Emit, "TARGET.0007", err.Error())
	}
	object, err := os.ReadFile(filepath.Join(t.work, "tests.o"))
	if err != nil {
		return fail(&t.stages.Emit, "TARGET.0007", err.Error())
	}
	t.stages.Emit = result.Stage{Outcome: "ok", Artifact: plan.FileDigest(object)}

	defer t.measure("link")()
	name := t.plan.Package + ".test"
	if err := clang("tests.o", "entry.o", "-o", name); err != nil {
		return fail(&t.stages.Link, "TARGET.0007", err.Error())
	}
	exe, err := os.ReadFile(filepath.Join(t.work, name))
	if err != nil {
		return fail(&t.stages.Link, "TARGET.0007", err.Error())
	}
	t.stages.Link = result.Stage{Outcome: "ok", Artifact: plan.FileDigest(exe)}
	return filepath.Join(abs, name)
}

// lowerTests emits one LLVM unit for the modules that define the tests and
// their import closure, giving each selected test the external symbol
// __pert_test_N that the generated entry calls.
func (t *testRun) lowerTests(cases []testCase) (string, string, error) {
	selected := make(map[*syntax.FnDecl]bool)
	symbols := make(map[string]string)
	grants := make(map[string]*types.Named)
	seen := make(map[*check.Module]bool)
	var modules []*check.Module
	for i, tc := range cases {
		selected[tc.fn] = true
		symbols[tc.id] = fmt.Sprintf("__pert_test_%d", i)
		grants[tc.id] = t.threadTestGrant(tc)
		for _, m := range productModules(tc.module) {
			if !seen[m] {
				seen[m] = true
				modules = append(modules, m)
			}
		}
	}
	native := &ir.Module{Path: t.plan.Package, Target: t.target.ID}
	exports := make(map[string]bool)
	allocatorEntries := make(map[string]bool)
	// A9, A27: a test with grants runs through an entry that supplies them.
	for _, tc := range cases {
		if len(tc.fn.Params) != 0 && grants[tc.id] == nil {
			entry := lower.TestEntry(t.program, tc.fn, tc.id+"$entry")
			entry.Exported = symbols[tc.id]
			exports[entry.Exported] = true
			if len(entry.Params) > 0 {
				allocatorEntries[tc.id] = true
			}
			delete(symbols, tc.id)
			native.Funcs = append(native.Funcs, entry)
		}
	}
	lower.TestClosure(t.program.Info, selected)
	for _, m := range t.program.Packages[0].Modules { // bytewise path order
		if !seen[m] {
			continue
		}
		lowered, err := lower.TestModule(t.program, m, t.target.ID, selected)
		if err != nil {
			return "", "", err
		}
		for _, fn := range lowered.Funcs {
			entry := fn
			if symbol, ok := symbols[fn.Name]; ok {
				if grant := grants[fn.Name]; grant != nil {
					entry = threadTestEntry(fn, symbol, grant)
					native.Funcs = append(native.Funcs, entry)
				} else {
					fn.Exported = symbol
				}
			}
			if entry.Exported == "" {
				continue
			}
			if exports[entry.Exported] {
				return "", "", fmt.Errorf("duplicate external definition %q", entry.Exported)
			}
			exports[entry.Exported] = true
		}
		native.Funcs = append(native.Funcs, lowered.Funcs...)
	}
	ll, err := llvm.Emit(native, t.target.ID, t.target.MinOS)
	if err != nil {
		return "", "", err
	}

	var entry strings.Builder
	entry.WriteString("#include <string.h>\n#include <unistd.h>\n\n")
	if len(allocatorEntries) > 0 {
		entry.WriteString(systemTestAllocator)
	}
	for i, tc := range cases {
		if !allocatorEntries[tc.id] {
			fmt.Fprintf(&entry, "extern void __pert_test_%d(void);\n", i)
			continue
		}
		fmt.Fprintf(&entry, "extern void __pert_test_%d(void *);\n", i)
		fmt.Fprintf(&entry, "static void run_test_%d(void) { void *grant = &system_allocator; __pert_test_%d(&grant); }\n", i, i)
	}
	entry.WriteString("\nstatic const struct { const char *id; void (*run)(void); } tests[] = {\n")
	for i, tc := range cases {
		if allocatorEntries[tc.id] {
			fmt.Fprintf(&entry, "    {%q, run_test_%d},\n", tc.id, i)
		} else {
			fmt.Fprintf(&entry, "    {%q, __pert_test_%d},\n", tc.id, i)
		}
	}
	fmt.Fprintf(&entry, `};

int main(int argc, char **argv) {
    if (argc != 2) return 2;
    for (unsigned long i = 0; i < sizeof tests / sizeof tests[0]; i++) {
        if (strcmp(argv[1], tests[i].id) == 0) {
            write(3, %q, %d);
            tests[i].run();
            write(3, %q, %d);
            return 0;
        }
    }
    return 2;
}
`, entryMarker, len(entryMarker), returnMarker, len(returnMarker))
	return ll, entry.String(), nil
}

// G19, C2: the system grant pairs malloc with nonallocating free.
const systemTestAllocator = `
#include <stdlib.h>

static void *test_alloc(void *identity, size_t length) { return malloc(length); }
static void test_release(void *identity, void *data, size_t length) { free(data); }

static struct {
    void *identity;
    void *(*allocate)(void *, size_t);
    void (*release)(void *, void *, size_t);
} system_allocator = { &system_allocator, test_alloc, test_release };
`

// runTest runs one test in its own child process under its deadline and
// judges it (X5, X7, X11, E12, E13).
func (t *testRun) runTest(exe string, tc testCase, item *testItem) []diag.Occurrence {
	target := t.target.ID
	finding := func(code, msg string) []diag.Occurrence {
		return []diag.Occurrence{itemFinding(code, tc, target, msg)}
	}
	markers, markerWriter, err := os.Pipe()
	if err != nil {
		item.Outcome, item.Reason = "unavailable", "the runner could not create its entry channel"
		return finding("TEST.0009", fmt.Sprintf("Test %s could not be launched by its runner.", tc.id))
	}
	defer markers.Close()
	var stdout, stderr bytes.Buffer
	// X4: the child receives no environment and no other capability.
	cmd := exec.Command(exe, tc.id)
	cmd.Dir, cmd.Env = t.work, []string{}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.ExtraFiles = []*os.File{markerWriter}
	err = cmd.Start()
	markerWriter.Close()
	if err != nil {
		item.Outcome, item.Reason = "unavailable", "the test executable did not start"
		return finding("TEST.0009", fmt.Sprintf("Test %s could not be launched by its runner.", tc.id))
	}
	received := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(markers)
		received <- data
	}()
	var timedOut atomic.Bool
	arm := t.arm
	if arm == nil {
		arm = func(d time.Duration, expire func()) func() bool { return time.AfterFunc(d, expire).Stop }
	}
	stop := arm(time.Duration(item.DeadlineMS)*time.Millisecond, func() {
		timedOut.Store(true)
		cmd.Process.Kill()
	})
	cmd.Wait()
	stop()
	marks := string(<-received)

	item.Stdout = testStream{Digest: plan.FileDigest(stdout.Bytes()), Bytes: stdout.Len()}
	item.Stderr = testStream{Digest: plan.FileDigest(stderr.Bytes()), Bytes: stderr.Len()}
	item.Entered = strings.HasPrefix(marks, entryMarker)
	returned := marks == entryMarker+returnMarker
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if item.Entered && status.Signaled() && status.Signal() == syscall.SIGABRT {
		item.Trap = t.trapEvidence(stderr.Bytes())
	}
	exited := status.Exited() && status.ExitStatus() == 0

	item.Outcome = "fail"
	switch {
	case timedOut.Load():
		item.Outcome = "timeout"
		return finding("TEST.0007", fmt.Sprintf("Test %s exceeded its deadline of %d ms.", tc.id, item.DeadlineMS))
	case tc.trap != "" && item.Trap != nil && item.Trap.Kind == tc.trap:
		item.Outcome = "pass"
	case tc.trap != "" && item.Trap != nil:
		return finding("TEST.0006", fmt.Sprintf("Test %s expected the trap %s and trapped with %s.", tc.id, tc.trap, item.Trap.Kind))
	case tc.trap != "":
		return finding("TEST.0006", fmt.Sprintf("Test %s expected the trap %s and ended %s.", tc.id, tc.trap, termination(status, item.Entered)))
	case item.Trap != nil:
		return finding("TEST.0005", fmt.Sprintf("Test %s trapped with %s.", tc.id, item.Trap.Kind))
	case exited && returned:
		item.Outcome = "pass"
	case exited:
		return finding("TEST.0010", fmt.Sprintf("Test %s exited without evidence that its body was entered and returned.", tc.id))
	default:
		return finding("TEST.0008", fmt.Sprintf("Test %s ended %s without a language trap.", tc.id, termination(status, item.Entered)))
	}
	return nil
}

func termination(status syscall.WaitStatus, entered bool) string {
	switch {
	case !entered:
		return "before its body was entered"
	case status.Signaled():
		return "by the signal " + status.Signal().String()
	case status.Exited():
		return fmt.Sprintf("with the exit status %d", status.ExitStatus())
	}
	return "abnormally"
}

// trapEvidence accepts E11's final record only when the compiler emitted
// its kind and span in this build (E13), with an X6 suffix for assert_eq.
func (t *testRun) trapEvidence(stderr []byte) *testTrap {
	text, ok := bytes.CutSuffix(stderr, []byte("\n"))
	if !ok {
		return nil
	}
	line := text[bytes.LastIndexByte(text, '\n')+1:]
	record, ok := bytes.CutPrefix(line, []byte("pert-trap "))
	if !ok {
		return nil
	}
	linked := string(line) + "\n"
	var operands []string
	if i := bytes.Index(line, []byte(llvm.AssertOperandsMarker)); i >= 0 {
		end := i + len(llvm.AssertOperandsMarker)
		linked = string(line[:end])
		if !bytes.HasSuffix(line, []byte("]}")) ||
			len(line)-end > 2*llvm.AssertOperandMaxBytes+len(`"",""]}`) ||
			json.Unmarshal(line[end-1:len(line)-1], &operands) != nil || len(operands) != 2 {
			return nil
		}
		for _, operand := range operands {
			if len(operand) == 0 || len(operand) > llvm.AssertOperandMaxBytes {
				return nil
			}
		}
	}
	if !strings.Contains(t.ll, `c"`+llvmText(linked)+`"`) {
		return nil
	}
	var parsed struct {
		Kind string            `json:"kind"`
		Span []json.RawMessage `json:"span"`
	}
	if err := json.Unmarshal(record, &parsed); err != nil || len(parsed.Span) != 3 {
		return nil
	}
	var span diag.Span
	if json.Unmarshal(parsed.Span[0], &span.Path) != nil ||
		json.Unmarshal(parsed.Span[1], &span.Start) != nil ||
		json.Unmarshal(parsed.Span[2], &span.End) != nil {
		return nil
	}
	return &testTrap{Kind: parsed.Kind, Span: span, Termination: "SIGABRT", Operands: operands}
}

// llvmText escapes s as the LLVM emitter writes constant byte strings.
func llvmText(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < ' ' || b > '~' || b == '"' || b == '\\' {
			fmt.Fprintf(&out, `\%02X`, b)
		} else {
			out.WriteByte(b)
		}
	}
	return out.String()
}

// A9, A27, H20: the runner issues a Threads grant only to a test that
// declares it. Its native representation is an opaque empty value.
func (t *testRun) threadTestGrant(tc testCase) *types.Named {
	if len(tc.fn.Params) != 1 {
		return nil
	}
	typ := t.program.Info.TypeOf[tc.fn.Params[0].Type]
	if optional, ok := typ.(*types.Option); ok {
		typ = optional.Elem
	}
	if named, ok := typ.(*types.Named); ok && named.Obj.Decl == nil && named.Obj.Name == "Threads" {
		return named
	}
	return nil
}

func threadTestEntry(test *ir.Func, symbol string, grant *types.Named) *ir.Func {
	value := &ir.Value{Type: grant}
	block := &ir.Block{Ops: []*ir.Op{{Kind: ir.MakeStruct, Result: value}}, Term: &ir.Return{}}
	entry := &ir.Func{Name: symbol, Exported: symbol, Result: types.Typ[types.Unit], Blocks: []*ir.Block{block}}
	arg := value
	switch typ := test.Params[0].Type.(type) {
	case *types.RawPtr: // A27: a write parameter receives stable runner storage.
		slot := &ir.Slot{Name: "threads", Type: grant}
		entry.Slots = []*ir.Slot{slot}
		arg = &ir.Value{ID: 1, Type: typ}
		block.Ops = append(block.Ops,
			&ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{value}},
			&ir.Op{Kind: ir.SlotAddr, Slot: slot, Result: arg},
		)
	case *types.Option:
		arg = &ir.Value{ID: 1, Type: typ}
		block.Ops = append(block.Ops, &ir.Op{Kind: ir.MakeVariant, Variant: 1, Args: []*ir.Value{value}, Result: arg})
	}
	block.Ops = append(block.Ops, &ir.Op{Kind: ir.Call, Callee: test.Name, Args: []*ir.Value{arg}})
	return entry
}
