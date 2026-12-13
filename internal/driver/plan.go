package driver

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
	"pert/internal/toolchain"
)

// Plan runs pert plan on the package whose build.plan.json is in dir
// (X12): it resolves the plan and its lock and shows the inputs. With
// --write-lock it writes build.lock.json after resolving its inputs
// (J36, J37). Plain plan neither writes the lock nor
// verifies its pins: J17 does not list plan.
func Plan(dir string, args []string) *result.Result {
	return PlanWith(dir, Options{}, args)
}

// PlanWith resolves the plan using opts for source-backed validation.
func PlanWith(dir string, opts Options, args []string) *result.Result {
	writeLock := false
	for _, a := range args {
		if a != "--write-lock" || writeLock {
			r := result.New("plan", args, "invalid_invocation")
			r.Outcome = "invalid_invocation"
			r.Evidence = result.PlanEvidence{Plan: unavailable("invalid_invocation")}
			r.End.Complete = false
			recordDiagnostics(r, nil, inputError("TOOL.0001", "invalid_invocation", "Expected no argument or --write-lock once."))
			return r
		}
		writeLock = true
	}
	c := checkRun{
		dir: dir, fs: inputfs.Dir(dir), elapsed: make(map[string]float64),
		format: "unavailable", missingPins: make(map[string]bool),
		factSource: opts.FactSource,
	}
	outcome, view, failure, findings := c.resolve(writeLock, args)

	reason := "not_requested"
	switch outcome {
	case "invalid_invocation":
		reason = "plan_error"
	case "missing_prerequisite", "internal_failure":
		reason = outcome
	}
	r := result.New("plan", args, reason)
	r.Outcome = outcome
	c.populateResult(r)
	// C16: plan takes no configuration; V10: no identity depends on one.
	r.Configuration = unavailable("not_requested")
	evidence := result.PlanEvidence{Plan: unavailable(reason), Failure: failure}
	if view != nil {
		evidence.Plan = *view
	}
	r.Evidence = evidence
	// G14, V13: plan requests no stage of any target.
	notRequested := unavailable("not_requested")
	stage := result.Stage{Outcome: "not_requested", Artifact: notRequested}
	for _, target := range c.targets() {
		r.Targets = append(r.Targets, result.Target{
			Target: target, Product: notRequested, Build: notRequested, Runner: notRequested,
			Stages: result.Stages{Check: stage, Emit: stage, Link: stage, Exec: stage},
		})
	}
	recordDiagnostics(r, c.targets(), findings)
	return r
}

// resolve validates the plan and lock (J15, J16), computes the identities
// (V6-V8, P18), and publishes the requested lock after resolution (J36). The
// failure is the D22 evidence of an internal failure.
func (c *checkRun) resolve(writeLock bool, args []string) (string, *planView, *result.Failure, []diag.Occurrence) {
	if ds := c.readPlan(); len(ds) != 0 {
		return "invalid_invocation", nil, nil, ds
	}
	// D22, V19: an internal failure has a stable stage and fingerprint.
	failure := func(stage, fingerprint string) *result.Failure {
		return &result.Failure{
			Stage: stage, Fingerprint: fingerprint,
			Target: unavailable("not_observable"), Flags: unavailable("not_observable"),
			Replay: replayInvocation("plan", args),
		}
	}
	var candidate []byte
	var lock *plan.Lock
	var outcome string
	var ds []diag.Occurrence
	if writeLock {
		candidate, lock, outcome, ds = c.createLock()
	} else {
		lock, outcome, ds = c.acquireLock(plan.GraphOrdinary)
	}
	if len(ds) != 0 {
		c.ruleSetID = policyIdentity(c.fs, c.plan, "")
		switch outcome {
		case "internal_failure":
			return outcome, nil, failure("dependencies", "dependencies-unsupported"), ds
		case "missing_prerequisite":
			outcome, ds = c.sourcePlanOrMissing(ds)
		}
		return outcome, nil, nil, ds
	}
	if findings := c.readSourcePlanDiagnostics(); len(findings) != 0 {
		return "invalid_invocation", nil, nil, findings
	}
	if c.factSource != nil && len(c.plan.Products) != 0 {
		// X12, V4: check findings only qualify the evidence of absence.
		_, _, complete := c.readFacts(c.targets())
		if findings := c.factProductPlanDiagnostics(complete); len(findings) != 0 {
			return "invalid_invocation", nil, nil, findings
		}
	}
	c.toolchainID = toolchainIdentity(lock.Toolchains[c.plan.Toolchain].Components)
	files, inputErrs := inputFiles(c.fs, c.plan, c.planDigest, c.lockDigest, c.packages...)
	ruleSetID, err := policyDigest(c.fs, c.plan, c.lockDigest)
	// J21, J36, V4: a malformed fixture plan invalidates resolution.
	var fixturePlanErr *ruleFixturePlanError
	if errors.As(err, &fixturePlanErr) {
		findings := append(fixturePlanErr.diagnostics, declaredInputErrors(inputErrs...)...)
		return "invalid_invocation", nil, nil, findings
	}
	if len(inputErrs) != 0 {
		c.ruleSetID = ruleSetID
		return "missing_prerequisite", nil, nil, declaredInputErrors(inputErrs...)
	}
	if err != nil {
		return "missing_prerequisite", nil, nil, declaredInputErrors(err)
	}
	if writeLock {
		if outcome, ds := c.writeLock(candidate); len(ds) != 0 {
			var f *result.Failure
			if outcome == "internal_failure" {
				f = failure("write_lock", "lock-write-failed")
			}
			return outcome, nil, f, ds
		}
	}
	c.ruleSetID = ruleSetID
	c.inputHash = plan.TreeDigest(files)
	c.planID = planIdentity(c.plan, lock, c.inputHash, c.toolchainID, c.ruleSetID)
	c.complete = true
	view := newPlanView(c.plan, files, c.packages)
	return "resolved", &view, nil, nil
}

// V4, J17: after the prerequisite check, a source-backed plan error that
// can be established independently takes precedence over a missing pin.
func (c *checkRun) sourcePlanOrMissing(findings []diag.Occurrence) (string, []diag.Occurrence) {
	if invalid := c.readSourcePlanDiagnostics(); len(invalid) != 0 {
		return "invalid_invocation", append(findings, invalid...)
	}
	return "missing_prerequisite", findings
}

func (c *checkRun) readSourcePlanDiagnostics() []diag.Occurrence {
	if len(c.plan.Products) == 0 && len(c.plan.Tests.Deadlines) == 0 {
		return nil
	}
	if c.factSource != nil {
		// J11, J21, P9: fixture IDs are independent of source discovery;
		// ordinary check facts do not describe the test plan's declarations.
		return c.sourcePlanDiagnostics(nil, nil)
	}
	prog, findings := c.parseRoot()
	return c.sourcePlanDiagnostics(prog, findings)
}

// J6, S32, J11, X9, J21: validate the plan against the root modules and
// declared fixtures without doing semantic checking or running a test.
func (c *checkRun) sourcePlanDiagnostics(prog *check.Program, sourceFindings []diag.Occurrence) []diag.Occurrence {
	var findings []diag.Occurrence
	if prog != nil {
		for _, product := range c.plan.Products {
			entry := moduleByPath(prog, product.Entry)
			missingMain := entry != nil && product.Kind == "executable" && !slices.ContainsFunc(sourceFindings, func(d diag.Occurrence) bool {
				span, ok := d.Span.(diag.Span)
				return d.Sev == diag.Error && (!ok || span.Path == entry.Src.Path)
			}) && !slices.ContainsFunc(entry.File.Decls, func(decl syntax.Decl) bool {
				fn, ok := decl.(*syntax.FnDecl)
				return ok && fn.Name.Name == "main"
			})
			findings = append(findings, productPlanDiagnostics(product, entry == nil, missingMain)...)
		}
	}
	if len(c.plan.Tests.Deadlines) == 0 {
		return findings
	}
	known := make(map[string]bool)
	for _, fixture := range c.plan.Fixtures {
		known[c.plan.Package+"/"+fixture.Pass] = true
		known[c.plan.Package+"/"+fixture.Fail] = true
	}
	for _, fixture := range c.plan.CompileFixtures {
		known[c.plan.Package+"/"+fixture.Path] = true
	}
	complete := prog != nil && !hasError(sourceFindings)
	if complete {
		for _, tc := range discoverTests(c.plan, prog) {
			known[tc.id] = true
		}
	}
	for _, id := range slices.Sorted(maps.Keys(c.plan.Tests.Deadlines)) {
		if !known[id] && (complete || strings.Contains(id, "/")) {
			findings = append(findings, inputError("PLAN.0016", "plan_error",
				fmt.Sprintf("Deadline override %q names no test or fixture ID.", id))...)
		}
	}
	return findings
}

// J6, S32: report only an entry or main established to be absent.
func productPlanDiagnostics(product plan.Product, missingEntry, missingMain bool) []diag.Occurrence {
	if missingEntry {
		return inputError("PLAN.0014", "plan_error",
			fmt.Sprintf("Product %q names absent entry module %q.", product.Name, product.Entry))
	}
	if missingMain {
		return inputError("PLAN.0014", "plan_error",
			fmt.Sprintf("Executable product %q has no main function in %q.", product.Name, product.Entry))
	}
	return nil
}

// J36–J38: compute all pins from the plan and the installed toolchain.
// J15, J36: use only the proved writer view and validate the fresh
// candidate. Neither graph acquisition nor candidate validation reads the
// previous lock.
func (c *checkRun) createLock() ([]byte, *plan.Lock, string, []diag.Occurrence) {
	graph := plan.ResolveGraphEvidence(c.plan, c.dir, plan.GraphPins)
	if graph.Outcome != "" {
		return nil, nil, graph.Outcome, graph.Diagnostics
	}
	packages, gaps := graph.WriterPackages()
	if len(gaps) != 0 || packages == nil {
		return nil, nil, "internal_failure", unprovedDependencies()
	}
	c.packages = packages
	candidate, findings := c.prepareLock()
	if len(findings) != 0 {
		return nil, nil, "missing_prerequisite", findings
	}
	lock, digest, outcome, findings := c.readLock(candidate, "")
	if len(findings) != 0 {
		return nil, nil, outcome, findings
	}
	if findings := plan.CheckLockInventory(lock, graph); len(findings) != 0 {
		return nil, nil, "invalid_invocation", findings
	}
	c.lockDigest = digest
	return candidate, lock, "", nil
}

func (c *checkRun) prepareLock() ([]byte, []diag.Occurrence) {
	defer c.measure("write_lock")()
	tc, root, ds := openToolchain(c.plan.Toolchain, c.dir)
	if len(ds) != 0 {
		return nil, ds
	}
	var b []byte
	var failures []error
	dir := c.dir
	if len(c.packages) > 1 {
		dir = c.packages[0].Dir
		var err error
		b, err = toolchain.WriteLockWithDependencies(c.plan, tc, dir, resolvedDependencies(c.packages))
		if err != nil {
			failures = []error{err}
		}
	} else {
		p := *c.plan
		p.Bindings = logicalBindings(c.plan)
		b, failures = toolchain.WriteRootLock(&p, tc, dir)
	}
	if len(failures) == 0 {
		return b, nil
	}
	findings := make([]diag.Occurrence, 0, len(failures))
	for _, err := range failures {
		// J38: absence differs from a symlink or an entry of the wrong kind.
		code := "PLAN.0020"
		if errors.Is(err, inputfs.ErrPath) {
			code = "PLAN.0008"
		}
		findings = append(findings, diag.Occurrence{
			Code: code, Sev: diag.Error, Span: unavailable("missing_prerequisite"),
			Msg: "cannot write the lock: " + err.Error() + " (J36)",
		})
	}
	return nil, localPinDiagnostics(findings, dir, root, "")
}

// J36: publish the validated candidate only after its inputs resolve.
func (c *checkRun) writeLock(b []byte) (string, []diag.Occurrence) {
	defer c.measure("write_lock")()
	pkg, err := os.OpenRoot(c.dir)
	if err != nil {
		return "internal_failure", inputError("TOOL.0011", "internal_failure", "Cannot write build.lock.json.")
	}
	defer pkg.Close()
	// J15, J36: the lock is beside the root plan, including when replaced.
	const name = "build.lock.json"
	info, err := pkg.Lstat(name)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "missing_prerequisite", inputError("PLAN.0008", "missing_prerequisite", "Cannot write through a symbolic link at build.lock.json.")
		}
		// A case-folding host can find a different directory entry in Lstat.
		if _, err := fs.Stat(c.fs, name); errors.Is(err, fs.ErrNotExist) {
			return "missing_prerequisite", inputError("PLAN.0020", "missing_prerequisite", "Cannot write build.lock.json with the required spelling.")
		}
	}
	if err == nil || errors.Is(err, fs.ErrNotExist) {
		err = publishLock(pkg, name, info, b)
	}
	if err != nil {
		message := "Cannot write build.lock.json."
		if errors.Is(err, errLockCleanup) {
			message = "Cannot write build.lock.json or remove unpublished lock data."
		}
		return "internal_failure", inputError("TOOL.0011", "internal_failure", message)
	}
	return "", nil
}

// J36: only truncate an existing regular lock if its open file has one name.
func publishLock(pkg *os.Root, name string, old fs.FileInfo, b []byte) error {
	if old == nil {
		f, err := pkg.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return err
		}
		info, err := f.Stat()
		if err == nil {
			err = writeLockBytes(f, b)
		}
		if err = errors.Join(err, f.Close()); err != nil {
			current, statErr := pkg.Lstat(name)
			if errors.Is(statErr, fs.ErrNotExist) {
				return err
			}
			if statErr != nil || info == nil || !os.SameFile(info, current) {
				return errors.Join(err, errLockCleanup, statErr)
			}
			return discardLock(pkg, name, err)
		}
		return nil
	}
	if !old.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	f, err := pkg.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	current, err := pkg.Lstat(name)
	if err != nil || !os.SameFile(old, info) || !os.SameFile(info, current) || info.Mode() != current.Mode() {
		return errors.Join(fs.ErrInvalid, err, f.Close())
	}
	links, err := lockLinks(f, info)
	if err != nil || links == 0 {
		return errors.Join(errors.ErrUnsupported, err, f.Close())
	}
	if links == 1 {
		err = f.Truncate(0)
		if err == nil {
			err = writeLockBytes(f, b)
		}
		return errors.Join(err, f.Close())
	}
	access, err := readLockAccess(f)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return replaceSharedLock(pkg, name, info, access, b)
}

var errLockCleanup = errors.New("cannot remove unpublished lock data")

func discardLock(pkg *os.Root, name string, err error) error {
	if removeErr := pkg.Remove(name); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return errors.Join(err, errLockCleanup, removeErr)
	}
	return err
}

// J36: a multiply named lock must be replaced without rewriting its inode.
func replaceSharedLock(pkg *os.Root, name string, old fs.FileInfo, access lockFileAccess, b []byte) (err error) {
	// An extended directory restriction can prevent removal of the sibling.
	dir, err := pkg.Open(".")
	if err != nil {
		return err
	}
	_, err = readLockAccess(dir)
	if err = errors.Join(err, dir.Close()); err != nil {
		return err
	}
	tmp := ".pert-lock-" + rand.Text()
	f, err := pkg.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, old.Mode().Perm()&0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = discardLock(pkg, tmp, err)
		}
	}()
	replacement, err := readLockAccess(f)
	if err == nil && access != replacement {
		err = errors.ErrUnsupported
	}
	if err == nil {
		err = writeLockBytes(f, b)
	}
	if err == nil {
		err = f.Chmod(old.Mode().Perm())
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	current, err := pkg.Lstat(name)
	if err != nil || !os.SameFile(old, current) || old.Mode() != current.Mode() {
		return fs.ErrInvalid
	}
	return pkg.Rename(tmp, name)
}

func writeLockBytes(f *os.File, b []byte) error {
	n, err := f.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}

// planView is the plan view of V23: the plan of chapter 11 with every
// default resolved (G5), in the key order of the plan schema, and the added
// keys packages, files and tools.
type planView struct {
	Schema          string                     `json:"schema"`
	Package         string                     `json:"package"`
	SourceRoot      string                     `json:"source_root"`
	Products        []viewProduct              `json:"products"`
	Targets         []viewTarget               `json:"targets"`
	Dependencies    map[string]viewDependency  `json:"dependencies"`
	Toolchain       string                     `json:"toolchain"`
	Bindings        []string                   `json:"bindings"`
	Policy          []string                   `json:"policy"`
	Fixtures        map[string]viewRuleFixture `json:"fixtures"`
	CompileFixtures []viewCompileFixture       `json:"compile_fixtures"`
	Tests           viewTests                  `json:"tests"`
	Benchmarks      []viewBenchmark            `json:"benchmarks"`
	// V23: the root followed by dependencies in graph order.
	Packages []string          `json:"packages"`
	Files    map[string]string `json:"files"` // V6 input files by logical path
	// The V9 tool lines need identities of the SDK, linker and driver that
	// stage 0 observes only while a link runs.
	Tools any `json:"tools"`
}

type viewProduct struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Entry string `json:"entry"`
}

type viewTarget struct {
	ID       string   `json:"id"`
	MinOS    string   `json:"min_os"`
	MinLibc  string   `json:"min_libc,omitempty"` // J7: Linux only
	Features []string `json:"features"`
}

type viewDependency struct {
	Path string `json:"path"`
}

type viewRuleFixture struct {
	Pass    string `json:"pass"`
	Fail    string `json:"fail"`
	Witness string `json:"witness"`
}

type viewCompileFixture struct {
	Path     string         `json:"path"`
	Spanless []viewSpanless `json:"spanless"`
}

type viewSpanless struct {
	Code   string `json:"code"`
	Rule   string `json:"rule,omitempty"`
	Target string `json:"target,omitempty"`
}

type viewTests struct {
	MaxParallel int            `json:"max_parallel"`
	DeadlineMS  int            `json:"deadline_ms"`
	Deadlines   map[string]int `json:"deadlines"`
	Inputs      []string       `json:"inputs"`
}

type viewBenchmark struct {
	ID            string   `json:"id"`
	Function      string   `json:"function"`
	Fixture       string   `json:"fixture"`
	FixtureDigest string   `json:"fixture_digest"`
	Checksum      string   `json:"checksum"`
	Unit          string   `json:"unit"`
	Units         int      `json:"units"`
	Warmup        int      `json:"warmup"`
	Samples       int      `json:"samples"`
	Batch         int      `json:"batch"`
	Margin        *float64 `json:"margin,omitempty"` // C28: absent when not given
}

func newPlanView(p *plan.Plan, files map[string]string, packages []plan.ResolvedPackage) planView {
	v := planView{
		Schema: p.Schema, Package: p.Package, SourceRoot: p.SourceRoot,
		Products: []viewProduct{}, Targets: []viewTarget{},
		Dependencies: map[string]viewDependency{}, Toolchain: p.Toolchain,
		Bindings: orEmpty(p.Bindings), Policy: orEmpty(p.Policy),
		Fixtures: map[string]viewRuleFixture{}, CompileFixtures: []viewCompileFixture{},
		Tests: viewTests{
			MaxParallel: p.Tests.MaxParallel, DeadlineMS: p.Tests.DeadlineMS,
			Deadlines: map[string]int{}, Inputs: orEmpty(p.Tests.Inputs),
		},
		Benchmarks: []viewBenchmark{},
		Packages:   []string{p.Package}, Files: files, Tools: unavailable("not_observable"),
	}
	if len(packages) > 1 {
		for _, pkg := range packages[1:] {
			v.Packages = append(v.Packages, pkg.Plan.Package)
		}
	}
	for _, x := range p.Products {
		v.Products = append(v.Products, viewProduct{Kind: x.Kind, Name: x.Name, Entry: x.Entry})
	}
	for _, t := range p.Targets {
		v.Targets = append(v.Targets, viewTarget{ID: t.ID, MinOS: t.MinOS, MinLibc: t.MinLibc, Features: orEmpty(t.Features)})
	}
	for name, d := range p.Dependencies {
		v.Dependencies[name] = viewDependency{Path: d.Path}
	}
	for rule, f := range p.Fixtures {
		v.Fixtures[rule] = viewRuleFixture{Pass: f.Pass, Fail: f.Fail, Witness: f.Witness}
	}
	for _, f := range p.CompileFixtures {
		cf := viewCompileFixture{Path: f.Path, Spanless: []viewSpanless{}}
		for _, s := range f.Spanless {
			cf.Spanless = append(cf.Spanless, viewSpanless{Code: s.Code, Rule: s.Rule, Target: s.Target})
		}
		v.CompileFixtures = append(v.CompileFixtures, cf)
	}
	for id, ms := range p.Tests.Deadlines {
		v.Tests.Deadlines[id] = ms
	}
	for _, b := range p.Benchmarks {
		v.Benchmarks = append(v.Benchmarks, viewBenchmark{
			ID: b.ID, Function: b.Function, Fixture: b.Fixture, FixtureDigest: b.FixtureDigest,
			Checksum: b.Checksum, Unit: b.Unit, Units: b.Units, Warmup: b.Warmup,
			Samples: b.Samples, Batch: b.Batch, Margin: b.Margin,
		})
	}
	return v
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
