package driver

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/result"
)

func executionCheck(dir string) checkRun {
	return checkRun{dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool)}
}

func executionResult(c *checkRun, command string, args []string, config, outcome string) *result.Result {
	reason := outcome
	if outcome == "invalid_invocation" {
		reason = "plan_error"
	}
	if outcome != "invalid_invocation" && outcome != "internal_failure" && outcome != "missing_prerequisite" {
		reason = "not_observable"
	}
	r := result.New(command, args, reason)
	r.Configuration = config
	r.Outcome = outcome
	c.populateResult(r)
	return r
}

func executionFailure(command string, args []string, stage, fingerprint string, target any) *result.Failure {
	return &result.Failure{Stage: stage, Fingerprint: fingerprint, Target: target,
		Flags: unavailable("not_observable"), Replay: replayInvocation(command, args)}
}

func hostTarget(p *plan.Plan) (plan.Target, bool) {
	if p != nil && runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		for _, target := range p.Targets {
			if buildable(target.ID) {
				return target, true
			}
		}
	}
	return plan.Target{}, false
}

func nativeRunner() testRunner {
	return testRunner{OS: "macos", Arch: "aarch64", Mode: "native"}
}

func executionFinding(target, code, msg string, severity diag.Severity, fact ...string) diag.Occurrence {
	return diag.Occurrence{Target: target, Code: code, Sev: severity, Span: unavailable("not_observable"), Msg: msg, Fact: fact}
}

// G13, G20: native linking needs a usable SDK and C driver.
func nativeSDK() (xcrun, sdk string, err error) {
	xcrun, err = exec.LookPath("xcrun")
	if err != nil {
		return "", "", fmt.Errorf("cannot locate xcrun for the macOS SDK")
	}
	out, err := exec.Command(xcrun, "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		return "", "", fmt.Errorf("cannot locate the macOS SDK with xcrun")
	}
	sdk = strings.TrimSpace(string(out))
	if info, err := os.Stat(sdk); err != nil || !info.IsDir() {
		return "", "", fmt.Errorf("the macOS SDK directory is unavailable")
	}
	if err := exec.Command(xcrun, "--find", "clang").Run(); err != nil {
		return "", "", fmt.Errorf("cannot locate clang with xcrun")
	}
	return xcrun, sdk, nil
}

type nativeImage struct {
	path, llvm, build string
}

type nativeSource func() (llvm, harness string, err error)

// G20, G21, G23: emit and link separately in a private build directory.
func (c *checkRun) linkExecutable(target plan.Target, config, instrumentation, entrySymbol, work string, stages *result.Stages, source nativeSource) (nativeImage, string, *diag.Occurrence) {
	fail := func(stage *result.Stage, outcome, code string, err error) (nativeImage, string, *diag.Occurrence) {
		reason := "not_observable"
		stage.Outcome = "failed"
		if outcome == "missing_prerequisite" {
			reason = outcome
			stage.Outcome, stage.Reason = "unavailable", reason
		}
		stage.Artifact = unavailable(reason)
		d := executionFinding(target.ID, code, err.Error(), diag.Error)
		return nativeImage{}, outcome, &d
	}
	xcrun, sdk, err := nativeSDK()
	if err != nil {
		return fail(&stages.Emit, "missing_prerequisite", "TARGET.0004", err)
	}

	opt := "-O0"
	if config == "release" {
		opt = "-O2"
	}
	cpu := "-mcpu=" + c.programFor(target.ID).TargetDescriptor(target.ID).CPUBaseline
	entryFlag := "-DPERT_ENTRY=" + entrySymbol
	flags := []string{"-target", "arm64-apple-macosx" + target.MinOS, opt,
		cpu, "-isysroot", sdk, "-ffile-prefix-map=" + work + "=."}
	clang := func(args ...string) error {
		cmd := exec.Command(xcrun, append([]string{"clang"}, append(slices.Clone(flags), args...)...)...)
		cmd.Dir = work
		if output, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("clang: %w\n%s", err, strings.TrimSpace(string(output)))
		}
		return nil
	}

	emitDone := c.measure("emit")
	ll, harness, err := source()
	if err == nil {
		err = os.WriteFile(filepath.Join(work, "program.ll"), []byte(ll), 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(work, "entry.c"), []byte(harness), 0o600)
	}
	if err == nil {
		err = clang("-c", "program.ll", "-o", "program.o")
	}
	if err == nil {
		err = clang("-c", entryFlag, "entry.c", "-o", "entry.o")
	}
	emitDone()
	if err != nil {
		if _, duplicate := err.(duplicateExternalDefinition); duplicate {
			return fail(&stages.Emit, "build_failed", "ABI.0005", err)
		}
		return fail(&stages.Emit, "build_failed", "TARGET.0007", err)
	}
	obj, err := os.ReadFile(filepath.Join(work, "program.o"))
	if err != nil {
		return fail(&stages.Emit, "build_failed", "TARGET.0007", err)
	}
	stages.Emit = result.Stage{Outcome: "ok", Artifact: plan.FileDigest(obj)}

	defer c.measure("link")()
	// G22: identify the native linker before requesting the link.
	if err := exec.Command(xcrun, "--find", "ld").Run(); err != nil {
		return fail(&stages.Link, "missing_prerequisite", "TARGET.0004", fmt.Errorf("cannot locate ld with xcrun"))
	}
	if err := clang("program.o", "entry.o", "-o", "program"); err != nil {
		return fail(&stages.Link, "build_failed", "TARGET.0007", err)
	}
	path := filepath.Join(work, "program")
	data, err := os.ReadFile(path)
	if err != nil {
		return fail(&stages.Link, "build_failed", "TARGET.0007", err)
	}
	stages.Link = result.Stage{Outcome: "ok", Artifact: plan.FileDigest(data)}
	return nativeImage{path: path, llvm: ll, build: c.executableIdentity(target.ID, config, instrumentation, []string{opt, cpu}, entryFlag, xcrun, sdk)}, "", nil
}

// C17, C29, V9: exclude physical SDK and work paths from the identity.
// Target, SDK and source/output names are fixed by the other components.
func (c *checkRun) executableIdentity(target, config, instrumentation string, flags []string, entryFlag, xcrun, sdk string) string {
	var id strings.Builder
	fmt.Fprintf(&id, "pert-build 1\nplan %s\ntarget %s\nconfiguration %s\ninstrumentation %s\nprofile none\n",
		c.planID, target, config, instrumentation)
	write := func(kind, key, value string) {
		k, _ := json.Marshal(key)
		v, _ := json.Marshal(value)
		fmt.Fprintf(&id, "%s %s %s\n", kind, k, v)
	}
	for _, phase := range []string{"emit", "link"} {
		for _, flag := range flags {
			write("flag", phase, flag)
		}
		if phase == "emit" {
			write("flag", phase, entryFlag)
		}
	}
	for _, name := range []string{"clang", "ld"} {
		path, err := exec.Command(xcrun, "--find", name).Output()
		if err != nil {
			return ""
		}
		digest, err := nativeToolDigest(strings.TrimSpace(string(path)))
		if err != nil {
			return ""
		}
		write("tool", name, digest)
	}
	sdkSettings, err := os.ReadFile(filepath.Join(sdk, "SDKSettings.json"))
	if err != nil {
		return ""
	}
	write("tool", "sdk", plan.FileDigest(sdkSettings))
	return plan.FileDigest([]byte(id.String()))
}

func setExecutionStage(t *result.Target, ok bool) {
	t.Stages.Exec = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
	if ok {
		t.Stages.Exec.Outcome = "ok"
	}
}

func sortBenchmarks(items []plan.Benchmark) {
	slices.SortFunc(items, func(a, b plan.Benchmark) int { return cmp.Compare(a.ID, b.ID) })
}

// G24: identify the actual tool binary without including its install path.
func nativeToolDigest(path string) (string, error) {
	binary, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer binary.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, binary); err != nil {
		return "", err
	}
	return fmt.Sprintf("sha256:%x", digest.Sum(nil)), nil
}

// G14, J17, V13: other declared targets can be checked or lack pins even
// when only one target was selected for native execution.
func (c *checkRun) recordExecutionTargets(r *result.Result, selected *result.Target) {
	for _, target := range sortedTargets(c.plan) {
		if target.ID == selected.Target {
			r.Targets = append(r.Targets, *selected)
			continue
		}
		reason := "stage_not_reached"
		if c.missingPins[target.ID] || c.missingSource || r.Outcome == "missing_prerequisite" && !c.checked[target.ID] {
			reason = "missing_prerequisite"
		}
		r.Targets = append(r.Targets, targetResult(target.ID, c.failed[target.ID], c.checked[target.ID], reason))
	}
}
