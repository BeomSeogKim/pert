package driver

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/syntax"
	"pert/internal/types"
)

type benchOptions struct {
	config, against, againstConfig string
	ids                            []string
	seed                           uint64
	compare                        bool
	instrumentation                string
}

func parseBenchArgs(args []string) (benchOptions, error) {
	opts := benchOptions{config: "debug", seed: 1, instrumentation: "none"}
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if seen[arg] {
			return opts, fmt.Errorf("repeated benchmark argument %q", arg)
		}
		seen[arg] = true
		if selectorName.MatchString(arg) {
			opts.ids = append(opts.ids, arg)
			continue
		}
		if i+1 == len(args) {
			return opts, fmt.Errorf("invalid benchmark argument %q", arg)
		}
		value := args[i+1]
		switch arg {
		case "--config":
			if !validConfig(value) {
				return opts, fmt.Errorf("invalid benchmark configuration %q", value)
			}
			opts.config = value
		case "--against":
			if value == "" || strings.HasPrefix(value, "--") {
				return opts, fmt.Errorf("expected a package directory after %s", arg)
			}
			opts.against, opts.compare = value, true
		case "--against-config":
			if !validConfig(value) {
				return opts, fmt.Errorf("invalid comparison configuration %q", value)
			}
			opts.againstConfig, opts.compare = value, true
		case "--seed":
			seed, err := strconv.ParseUint(value, 10, 64)
			if err != nil {
				return opts, fmt.Errorf("invalid benchmark seed %q", value)
			}
			opts.seed = seed
		case "--instrument":
			if value != "allocation" {
				return opts, fmt.Errorf("invalid instrumentation mode %q", value)
			}
			opts.instrumentation = value
		default:
			return opts, fmt.Errorf("invalid benchmark argument %q", arg)
		}
		i++
	}
	if seen["--seed"] && !opts.compare {
		return opts, fmt.Errorf("--seed requires a comparison")
	}
	if opts.againstConfig == "" {
		opts.againstConfig = opts.config
	}
	return opts, nil
}

type benchCase struct {
	plan.Benchmark
	module  *check.Module
	fn      *syntax.FnDecl
	fixture []byte
	index   int
}

type benchBuild struct {
	checkRun
	config   string
	target   plan.Target
	record   result.Target
	outcome  string
	findings []diag.Occurrence
	cases    map[string]*benchCase
	order    []string
	selected []string
	failure  *result.Failure
	image    nativeImage
	work     string
	opaque   bool
}

// Bench checks the selected builds and runs the declared protocol
// (X12, C18–C26, C28, C30–C31).
func Bench(dir string, args []string) *result.Result {
	evidence := result.BenchEvidence{Bench: []result.Bench{}}
	opts, err := parseBenchArgs(args)
	if err != nil {
		r := result.New("bench", args, "invalid_invocation")
		r.Outcome, r.End.Complete, r.Evidence = "invalid_invocation", false, evidence
		recordDiagnostics(r, nil, inputError("BENCH.0004", "invalid_invocation", err.Error()))
		return r
	}

	a := prepareBench(dir, opts.config, opts.ids, args)
	r := executionResult(&a.checkRun, "bench", args, opts.config, a.outcome)
	var b *benchBuild
	if opts.compare {
		against := opts.against
		if !filepath.IsAbs(against) {
			against = filepath.Join(dir, against)
		}
		b = prepareBench(against, opts.againstConfig, a.selected, args)
	}
	outcome, findings := a.outcome, a.findings
	if b != nil {
		outcome = benchCheckOutcome(outcome, b.outcome)
		if a.planID == "" || b.planID != a.planID || b.outcome != a.outcome {
			findings = append(findings, b.findings...)
		}
		if a.cases != nil && b.cases != nil {
			for _, id := range a.selected {
				if a.cases[id] != nil && b.cases[id] != nil && !matchingProtocol(a.cases[id], b.cases[id]) {
					outcome = benchCheckOutcome(outcome, "invalid_invocation")
					findings = append(findings, executionFinding(a.target.ID, "BENCH.0004",
						"The comparison protocol differs for "+id+".", diag.Error, "bench", id))
				}
			}
		}
	}

	if outcome == "satisfied" {
		defer a.cleanup()
		a.build(opts.instrumentation, args)
		outcome = a.outcome
		findings = append(findings, a.findings...)
		if b != nil && outcome == "satisfied" {
			defer b.cleanup()
			b.build(opts.instrumentation, args)
			outcome = b.outcome
			findings = append(findings, b.findings...)
		}
		if outcome == "satisfied" {
			var runtimeFindings []diag.Occurrence
			evidence.Bench, outcome, runtimeFindings = a.measureBenchmarks(b, opts, args)
			findings = append(findings, runtimeFindings...)
		}
	}
	r.Outcome = outcome
	a.recordExecutionTargets(r, &a.record)
	if b != nil {
		for stage, elapsed := range b.elapsed {
			r.ElapsedMS[stage] += elapsed
		}
	}
	if outcome == "internal_failure" {
		evidence.Failure = a.failure
		if evidence.Failure == nil && b != nil {
			evidence.Failure = b.failure
		}
	}
	if outcome == "internal_failure" || outcome == "invalid_invocation" ||
		(b != nil && !b.complete) {
		r.End.Complete = false
	}
	r.Evidence = evidence
	recordDiagnostics(r, a.targets(), findings)
	return r
}

func prepareBench(dir, config string, ids, args []string) *benchBuild {
	b := &benchBuild{checkRun: executionCheck(dir), config: config}
	b.outcome, b.findings = b.run()
	if b.outcome == "internal_failure" {
		b.failure = executionFailure("bench", args, "dependencies", "dependencies-unsupported", unavailable("not_observable"))
		return b
	}
	if b.plan == nil || b.outcome == "invalid_invocation" {
		return b
	}
	var ok bool
	b.target, ok = hostTarget(b.plan)
	if ok {
		b.program = b.programFor(b.target.ID)
		b.record = b.buildTarget(b.target.ID, "", "stage_not_reached")
		b.record.Product = unavailable("not_requested")
	}
	b.cases = make(map[string]*benchCase)
	benchmarks := slices.Clone(b.plan.Benchmarks)
	sortBenchmarks(benchmarks)
	for i, spec := range benchmarks {
		b.cases[spec.ID] = &benchCase{Benchmark: spec, index: i}
		b.order = append(b.order, spec.ID)
	}
	b.selected = b.order
	if len(ids) != 0 {
		b.selected = slices.Clone(ids)
		slices.Sort(b.selected)
	}
	for _, id := range b.selected {
		if b.cases[id] == nil {
			b.outcome = "invalid_invocation"
			b.findings = append(b.findings, executionFinding(b.target.ID, "BENCH.0004",
				"No declared benchmark has ID "+id+".", diag.Error, "bench", id))
		}
	}
	if len(b.selected) == 0 {
		b.outcome = "invalid_invocation"
		b.findings = append(b.findings, inputError("BENCH.0004", "invalid_invocation", "No benchmarks are declared.")...)
	}
	if b.outcome == "invalid_invocation" {
		return b
	}

	for _, id := range b.order {
		b.validateCase(b.cases[id])
	}
	if !ok && b.outcome == "satisfied" {
		b.outcome = "invalid_invocation"
		b.findings = append(b.findings, inputError("BENCH.0004", "invalid_invocation",
			"Bench requires a plan target supported by the native host.")...)
	}
	return b
}

// C18, C25, J13: verify fixture bytes through the contained input reader
// and keep the verified snapshot for the native harness.
func (b *benchBuild) validateCase(item *benchCase) {
	data, err := fs.ReadFile(b.fs, item.Fixture)
	if err != nil {
		if b.outcome == "satisfied" {
			b.outcome = "missing_prerequisite"
			b.findings = append(b.findings, declaredInputErrors(err)...)
		}
	} else if plan.FileDigest(data) != item.FixtureDigest {
		b.outcome = "invalid_invocation"
		b.findings = append(b.findings, executionFinding(b.target.ID, "BENCH.0002",
			"The fixture digest differs for "+item.ID+".", diag.Error, "bench", item.ID))
	} else {
		item.fixture = data
	}
	if b.program == nil || !b.checked[b.target.ID] {
		return
	}
	module, name, _ := cutDeclaration(item.Function)
	item.module = moduleByPath(b.program, module)
	item.fn = findFunction(item.module, name)
	if item.fn == nil || !slices.ContainsFunc(item.fn.Attrs, func(a *syntax.Attr) bool { return a.Name.Name == "bench" }) {
		b.outcome = "invalid_invocation"
		b.findings = append(b.findings, executionFinding(b.target.ID, "PLAN.0017",
			"The declaration "+item.Function+" is not a benchmark function of the root package.", diag.Error, "bench", item.ID))
		return
	}
	if b.outcome != "satisfied" && b.outcome != "violated" {
		return
	}
	fn, ok := b.program.Info.Defs[item.fn.Name].(*check.Func)
	if ok && fn.Type != nil && len(fn.Type.Params) == 1 && fn.Type.Result == types.Typ[types.U64] && item.fn.Params[0].Mode == syntax.Read {
		if param, ok := fn.Type.Params[0].Type.(*types.Slice); ok && param.Elem == types.Typ[types.U8] {
			return
		}
	}
	b.outcome = "violated"
	b.record.Stages.Check = result.Stage{Outcome: "failed", Artifact: unavailable("not_observable")}
	d := diag.At("BENCH.0001", diag.Error, item.fn.Sp, "A benchmark must accept read Bytes and return u64.")
	d.Target = b.target.ID
	b.findings = append(b.findings, d)
}

func cutDeclaration(decl string) (module, name string, ok bool) {
	i := strings.LastIndex(decl, "::")
	if i < 0 {
		return "", "", false
	}
	return decl[:i], decl[i+2:], true
}

func matchingProtocol(a, b *benchCase) bool {
	return a != nil && b != nil && a.FixtureDigest == b.FixtureDigest &&
		a.Checksum == b.Checksum && a.Unit == b.Unit && a.Units == b.Units &&
		a.Warmup == b.Warmup && a.Samples == b.Samples && a.Batch == b.Batch &&
		(a.Margin == nil && b.Margin == nil || a.Margin != nil && b.Margin != nil && *a.Margin == *b.Margin)
}

func (b *benchBuild) cleanup() {
	if b.work != "" {
		os.RemoveAll(b.work)
	}
}

// V4: choose the earliest applicable pre-execution outcome across arms.
func benchCheckOutcome(a, b string) string {
	order := []string{"internal_failure", "invalid_invocation", "missing_prerequisite", "unsupported", "violated", "satisfied"}
	if slices.Index(order, b) < slices.Index(order, a) {
		return b
	}
	return a
}
