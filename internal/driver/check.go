// Package driver assembles the stages of a Pert command.
package driver

import (
	"bytes"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/format"
	"pert/internal/inputfs"
	"pert/internal/lex"
	"pert/internal/load"
	"pert/internal/plan"
	"pert/internal/policy"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/toolchain"
)

// Check runs pert check on the package whose build.plan.json is in dir.
func Check(dir string, args ...string) *result.Result {
	return CheckWith(dir, Options{}, args...)
}

// CheckWith runs pert check on the package whose build.plan.json is in dir,
// taking its fact rows and check diagnostics from opts.
func CheckWith(dir string, opts Options, args ...string) *result.Result {
	configuration, expected, problem := checkArgs(args)
	if problem != "" {
		r := result.New("check", args, "invalid_invocation")
		r.Outcome = "invalid_invocation"
		r.Evidence = result.CheckEvidence{Items: []any{}}
		r.End.Complete = false
		recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation", problem))
		return r
	}
	c := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool), expected: expected,
		factSource: opts.FactSource,
	}
	outcome, findings := c.run()

	reason := "stage_not_reached"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("check", args, reason) // V1
	r.Outcome = outcome
	r.Configuration = configuration
	c.populateResult(r)
	items := c.fixtureItems()
	// V15: nested occurrences use the final envelope's plan and configuration.
	for i := range items {
		item := &items[i]
		for j, d := range rankOccurrences(r, item.ID, item.Diagnostics) {
			item.Diagnostics[j] = d.Occurrence
		}
	}
	evidence := result.CheckEvidence{Items: items}
	if outcome == "internal_failure" {
		// D22, V19: an unproved dependency route retains the pre-target refusal.
		evidence.Failure = &result.Failure{
			Stage: "dependencies", Fingerprint: "dependencies-unsupported",
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: replayInvocation("check", args),
		}
	}
	r.Evidence = evidence

	targets := c.targets()
	for _, target := range targets {
		stageReason := reason
		if c.missingPins[target] {
			stageReason = "missing_prerequisite"
		} else if c.toolchainID != "" && !c.missingSource {
			stageReason = "stage_not_reached"
		}
		r.Targets = append(r.Targets, targetResult(target, c.failed[target], c.checked[target], stageReason))
	}
	recordDiagnostics(r, targets, findings)
	for _, d := range r.Diagnostics {
		if d.Code != "RULE.0006" || len(d.Fact) < 2 || d.Fact[0] != "item" {
			continue
		}
		for i := range items {
			if items[i].ID == d.Fact[1] && items[i].Target == d.Target {
				items[i].Occurrences = append(items[i].Occurrences, d.ID)
				break
			}
		}
	}
	return r
}

// C16, P19, TOOL.0001: check accepts --config and --expect-policy, each at
// most once and in either order; a malformed digest is an invalid invocation.
func checkArgs(args []string) (configuration, expected, problem string) {
	configuration = "debug" // C16, owner proposal Q-E.
	seen := make(map[string]bool)
	for i := 0; i < len(args); i += 2 {
		option := args[i]
		if seen[option] || i+1 == len(args) {
			return "", "", "Expected --config NAME and --expect-policy DIGEST, each at most once with its value."
		}
		seen[option] = true
		switch value := args[i+1]; option {
		case "--config":
			if value != "debug" && value != "release" {
				return "", "", "Expected --config debug or --config release."
			}
			configuration = value
		case "--expect-policy":
			if !isPolicyDigest(value) {
				return "", "", "Expected --expect-policy sha256: followed by 64 lowercase hexadecimal digits."
			}
			expected = value
		default:
			return "", "", "Unknown option " + option + "."
		}
	}
	return configuration, expected, ""
}

// P18: the policy identity is sha256: and 64 lowercase hexadecimal digits.
func isPolicyDigest(s string) bool {
	h, ok := strings.CutPrefix(s, "sha256:")
	return ok && len(h) == 64 && strings.Trim(h, "0123456789abcdef") == ""
}

type checkRun struct {
	dir           string
	fs            fs.FS
	plan          *plan.Plan
	planFile      *source.File
	packages      []plan.ResolvedPackage
	program       *check.Program
	programs      map[string]*check.Program
	fixtures      []ruleFixture
	items         []result.CheckFixture
	complete      bool
	elapsed       map[string]float64
	format        string
	toolchainID   string
	planDigest    string
	lockDigest    string
	inputHash     string
	planID        string
	ruleSetID     string
	missingPins   map[string]bool
	targetInputs  map[string]toolchain.TargetInputs
	stdlibPin     string
	toolchain     *toolchain.Toolchain
	missingSource bool
	failed        map[string]bool
	checked       map[string]bool
	policy        *result.Policy
	expected      string     // P19: the --expect-policy digest, owner run only
	factSource    FactSource // nil: the Pert source stages produce the facts
	factSets      map[string]*facts.Set

	missingFixtureSource bool
}

// V6–V12: check and commands that depend on it report the same input evidence.
func (c *checkRun) populateResult(r *result.Result) {
	r.ElapsedMS = c.elapsed
	r.Format = c.format
	r.End.Complete = c.complete
	if c.inputHash != "" {
		r.InputHash = c.inputHash
	} else if c.lockDigest != "" {
		r.InputHash = unavailable("missing_prerequisite")
	}
	if c.planID != "" {
		r.PlanID = c.planID
	} else if c.lockDigest != "" {
		r.PlanID = unavailable("missing_prerequisite")
	}
	if c.toolchainID != "" {
		r.Toolchain = c.toolchainID
	}
	if c.ruleSetID != "" {
		r.RuleSet = c.ruleSetID
	} else if c.lockDigest != "" {
		r.RuleSet = unavailable("missing_prerequisite")
	}
	requested := c.plan != nil && (len(c.plan.Policy) != 0 || c.expected != "")
	if c.plan != nil && !requested && r.Outcome != "invalid_invocation" {
		r.Policy = unavailable("not_requested") // V11
	} else if c.policy != nil {
		if c.ruleSetID != "" {
			c.policy.Identity = c.ruleSetID
			compareBaseline(c.policy, c.expected)
			r.Policy = *c.policy
		} else {
			r.Policy = unavailable("missing_prerequisite")
		}
	} else if requested && r.Outcome != "invalid_invocation" {
		r.Policy = unavailable("stage_not_reached") // V11
	}
}

func unavailable(reason string) diag.Unavailable {
	return diag.Unavailable{Reason: reason}
}

// V3: time.Since observes elapsed time on the monotonic clock.
func (c *checkRun) measure(stage string) func() {
	start := time.Now()
	return func() { c.elapsed[stage] += float64(time.Since(start)) / float64(time.Millisecond) }
}

func (c *checkRun) targets() []string {
	var targets []string
	if c.plan != nil {
		for _, t := range c.plan.Targets {
			if !slices.Contains(targets, t.ID) {
				targets = append(targets, t.ID)
			}
		}
	}
	return targets
}

// V4, J15–J17, G7, S19: pins are verified first; pin errors gate the
// semantic stages of the affected targets, while parsing and format status
// are source evidence for the targets that remain.
func (c *checkRun) run() (string, []diag.Occurrence) {
	if ds := c.readPlan(); len(ds) != 0 {
		return "invalid_invocation", ds
	}
	c.readFixtureMappings()
	lock, outcome, ds := c.acquireLock(plan.GraphPins)
	if len(ds) != 0 {
		c.ruleSetID = policyIdentity(c.fs, c.plan, "")
		if outcome == "missing_prerequisite" {
			return c.sourcePlanOrMissing(ds)
		}
		return outcome, ds
	}
	// J17: verify pins before discovering modules. V6–V10 still identify
	// the declared inputs when the installed pins fail verification.
	verified, pins := c.verifyLock(lock)
	c.toolchainID = toolchainIdentity(lock.Toolchains[c.plan.Toolchain].Components)
	c.ruleSetID = policyIdentity(c.fs, c.plan, c.lockDigest)
	var inputErrs []error
	c.inputHash, inputErrs = inputIdentity(c.fs, c.plan, c.planDigest, c.lockDigest, c.packages...)
	c.planID = planIdentity(c.plan, lock, c.inputHash, c.toolchainID, c.ruleSetID)
	if len(verified) == 0 && len(pins) != 0 {
		return c.sourcePlanOrMissing(pins) // V13: no later target stage was reached.
	}
	if findings := c.validateFixtures(); len(findings) != 0 {
		return "invalid_invocation", append(pins, findings...)
	}
	policies, policyErrors := c.readPolicies()
	if !hasError(policyErrors) {
		if mismatch := c.checkFixtureRules(policies); len(mismatch) != 0 {
			return "invalid_invocation", append(pins, mismatch...)
		}
	}
	loaded, frontEnd, invalidPlan := c.sourceStages(verified, policies)
	if invalidPlan {
		return "invalid_invocation", append(frontEnd, pins...)
	}
	verified = slices.DeleteFunc(verified, func(id string) bool { return c.missingPins[id] })
	ds = append(append(frontEnd, pins...), scopeDiagnostics(policyErrors, verified)...)
	fixturesComplete := len(c.fixtures) == 0
	if !hasError(policyErrors) {
		var fixtureErrors []diag.Occurrence
		fixturesComplete, fixtureErrors = c.runFixtures(verified, policies)
		ds = append(ds, fixtureErrors...)
	}
	// P22, Q8: a baseline mismatch is an error of each checked target.
	ds = append(ds, scopeDiagnostics(c.baselineMismatch(), verified)...)
	for _, d := range ds {
		if d.Sev == diag.Error && d.Target != "" && !c.missingPins[d.Target] {
			c.failed[d.Target] = true
		}
	}
	c.complete = loaded && len(c.checked) == len(c.targets()) && !hasError(policyErrors) &&
		(len(policies) == 0 || c.policy != nil) && fixturesComplete
	inputErrs = slices.DeleteFunc(inputErrs, func(err error) bool { return c.inputErrorReported(err, ds) })
	// J40, V4: a policy acquisition failure still determines the outcome
	// when its diagnostic already covers the input identity error.
	if len(inputErrs) != 0 || slices.ContainsFunc(policyErrors, unreadablePlanInput) {
		c.complete = false
		return "missing_prerequisite", append(ds, declaredInputErrors(inputErrs...)...)
	}
	if len(c.missingPins) != 0 || c.missingSource || c.missingFixtureSource {
		return "missing_prerequisite", ds
	}
	// V4: an unsupported construct precedes the other errors.
	if slices.ContainsFunc(ds, func(d diag.Occurrence) bool { return d.Code == check.UnsupportedCode }) {
		return "unsupported", ds
	}
	if hasError(ds) {
		return "violated", ds
	}
	return "satisfied", ds
}

// J22, G7, S19: both the owner and each isolated fixture use the same
// source pipeline, with the targets whose owner pins have been verified.
// It reports whether the package's modules were loaded.
func (c *checkRun) sourceStages(verified []string, policies []*policy.File) (loaded bool, findings []diag.Occurrence, invalidPlan bool) {
	if c.factSource != nil {
		if ds := c.readSourcePlanDiagnostics(); len(ds) != 0 {
			return false, ds, true
		}
		ds, invalidPlan := c.checkFacts(verified, policies)
		return !invalidPlan, ds, invalidPlan
	}
	prog, ds, invalidPlan := c.checkSources(verified, policies)
	c.program = prog
	return prog != nil, ds, invalidPlan
}

func (c *checkRun) checkSources(verified []string, policies []*policy.File) (*check.Program, []diag.Occurrence, bool) {
	prog, frontEnd := c.parse()
	if ds := c.sourcePlanDiagnostics(prog, frontEnd); len(ds) != 0 {
		return nil, append(ds, frontEnd...), true
	}
	ds := frontEnd
	c.failed = make(map[string]bool)
	c.checked = make(map[string]bool)
	c.missingSource = slices.ContainsFunc(frontEnd, unreadablePlanInput)
	if !c.missingSource {
		if hasError(frontEnd) {
			for _, target := range verified {
				c.failed[target] = true
			}
		} else if len(verified) != 0 {
			verified, ds = c.requireBindings(prog, verified, ds)
		}
		if !hasError(frontEnd) && len(verified) != 0 {
			findings := c.checkProgram(prog, verified, policies)
			ds = append(ds, findings...)
			for _, target := range verified {
				c.checked[target] = true
			}
		}
	}
	if !hasError(frontEnd) {
		c.checkFormat(prog.Packages[0].Modules)
	}
	return prog, ds, false
}

// G25, G26: load root modules first, then the proved non-root packages
// in graph order. Never supply a root-only program after a failed load.
func (c *checkRun) parse() (*check.Program, []diag.Occurrence) {
	prog, ds := c.parseRoot()
	if len(c.packages) <= 1 {
		return prog, ds
	}
	failed := prog == nil
	for _, resolved := range c.packages[1:] {
		fsys, err := dependencyFS(c.packages[0].Dir, resolved.RelativePath)
		if err != nil {
			ds = append(ds, declaredInputErrors(err)...)
			failed = true
			continue
		}
		pkg, findings := c.parsePackage(fsys, resolved.Plan)
		ds = append(ds, findings...)
		if pkg == nil {
			failed = true
		} else if prog != nil {
			prog.Packages = append(prog.Packages, pkg)
		}
	}
	if failed {
		return nil, ds
	}
	return prog, ds
}

func (c *checkRun) parseRoot() (*check.Program, []diag.Occurrence) {
	pkg, ds := c.parsePackage(c.fs, c.plan)
	if pkg == nil {
		return nil, ds
	}
	return &check.Program{Packages: []*check.Package{pkg}}, ds
}

func (c *checkRun) parsePackage(fsys fs.FS, p *plan.Plan) (*check.Package, []diag.Occurrence) {
	done := c.measure("load")
	modules, ds := load.Modules(fsys, p.Package, p.SourceRoot)
	done()
	if hasError(ds) {
		return nil, ds
	}
	// S41: even a package with no dependencies has a plan and grants no
	// external imports.
	pkg := &check.Package{Name: p.Package, DirectImports: make(map[string]bool, len(p.Dependencies))}
	for name := range p.Dependencies {
		pkg.DirectImports[name] = true
	}
	for _, m := range modules {
		done := c.measure("lex")
		tokens, lexical := lex.Lex(m.File)
		done()
		done = c.measure("parse")
		tree, syntactic := syntax.Parse(m.File, tokens)
		done()
		ds = append(ds, lexical...)
		ds = append(ds, syntactic...)
		pkg.Modules = append(pkg.Modules, &check.Module{Path: m.Path, Src: m.File, File: tree, Package: pkg})
	}
	return pkg, ds
}

// S5: formatting evidence is independent of semantic and policy errors.
func (c *checkRun) checkFormat(modules []*check.Module) {
	defer c.measure("format")()
	c.format = "canonical"
	for _, m := range modules {
		canonical, ds := format.Source(m.Src)
		if len(ds) != 0 {
			c.format = "unavailable"
			return
		}
		if !bytes.Equal(canonical, m.Src.Bytes) {
			c.format = "not_canonical"
		}
	}
}

func hasError(ds []diag.Occurrence) bool {
	return slices.ContainsFunc(ds, func(d diag.Occurrence) bool { return d.Sev == diag.Error })
}

func (c *checkRun) readPlan() []diag.Occurrence {
	defer c.measure("plan")()
	const name = "build.plan.json"
	data, err := fs.ReadFile(c.fs, name)
	if err != nil {
		return inputError(inputCode(err, "PLAN.0022"), "invalid_invocation", "Cannot read build.plan.json.")
	}
	f := &source.File{Path: name, Bytes: data}
	p, ds := plan.Parse(f)
	c.plan = p
	if len(ds) == 0 {
		c.planDigest = plan.FileDigest(data)
	}
	if p != nil && p.Package != "" {
		f.Path = p.Package + "/" + name
	}
	c.planFile = f
	for i := range ds {
		// G25, D3, D13: the plan reader discovers its own path prefix.
		if p == nil || p.Package == "" {
			ds[i].Span = unavailable("plan_error")
			ds[i].At = ""
			continue
		}
		s := ds[i].Span.(diag.Span)
		span := source.Span{File: f, Start: s.Start, End: s.End}
		ds[i].Span, ds[i].At = diag.FromSource(span), span.At()
	}
	return ds
}

// J15, J36: validate the on-disk lock or the candidate about to be published.
func (c *checkRun) readLock(data []byte, missing string) (lock *plan.Lock, digest, outcome string, findings []diag.Occurrence) {
	defer c.measure("lock")()
	const name = "build.lock.json"
	if data == nil {
		var err error
		data, err = fs.ReadFile(c.fs, name)
		if err != nil {
			return nil, "", "missing_prerequisite", inputError(inputCode(err, missing), "missing_prerequisite", "Cannot read build.lock.json.")
		}
	}
	l, ds := plan.ParseLockForOperation(&source.File{Path: c.plan.Package + "/" + name, Bytes: data})
	if len(ds) != 0 {
		return nil, "", "invalid_invocation", ds
	}
	return l, plan.FileDigest(data), "", nil
}

func inputError(code, reason, msg string) []diag.Occurrence {
	return []diag.Occurrence{{Code: code, Sev: diag.Error, Span: unavailable(reason), Msg: msg}}
}

// J40, J38: an exact entry of the wrong kind or a forbidden symlink is a
// path violation. An absent exact entry keeps the input-specific code.
func inputCode(err error, missing string) string {
	if errors.Is(err, inputfs.ErrPath) {
		return "PLAN.0008"
	}
	return missing
}

func declaredInputErrors(errs ...error) []diag.Occurrence {
	var ds []diag.Occurrence
	for _, err := range errs {
		ds = append(ds, inputError(inputCode(err, "PLAN.0022"), "missing_prerequisite", "Cannot read a declared input: "+err.Error()+".")...)
	}
	return ds
}

func unreadablePlanInput(d diag.Occurrence) bool {
	return d.Code == "PLAN.0022" || d.Code == "PLAN.0008"
}

// G14, V13: check produces no file. The later stages are not requested.
func targetResult(target string, failed, checked bool, reason string) result.Target {
	check := result.Stage{Outcome: "unavailable", Reason: reason, Artifact: unavailable(reason)}
	if failed {
		check = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
	} else if checked {
		check = result.Stage{Outcome: "ok", Artifact: unavailable("not_observable")}
	}
	later := result.Stage{Outcome: "unavailable", Reason: "stage_not_reached", Artifact: unavailable("stage_not_reached")}
	notRequested := unavailable("not_requested")
	if check.Outcome == "ok" {
		later = result.Stage{Outcome: "not_requested", Artifact: notRequested}
	}
	return result.Target{
		Target: target, Product: notRequested, Build: notRequested, Runner: notRequested,
		Stages: result.Stages{Check: check, Emit: later, Link: later, Exec: later},
	}
}
