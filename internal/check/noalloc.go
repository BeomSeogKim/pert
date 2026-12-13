package check

import (
	"cmp"
	"slices"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// NoallocResult is the outcome for one function.
type NoallocResult struct {
	Func        *Func
	Declared    bool
	Status      string // P13, C27
	Witness     []WitnessStep
	Assumptions []NoallocAssumption
}

// NoallocAssumption is one C52 origin, with its D23 owner and decoded V35 basis.
type NoallocAssumption struct {
	Owner string
	Span  source.Span
	Basis string
}

// WitnessStep is one C10 tuple.
type WitnessStep struct {
	Span   source.Span
	Kind   string // call, cleanup, allocation or unavailable
	Owner  string
	Callee string
}

type noallocStatus int

// C27: a larger status takes precedence over a smaller one.
const (
	noallocVerified noallocStatus = iota
	noallocTrustDependent
	// D6: keep unknown from failed checking distinct from independently
	// unavailable evidence so it cannot by itself produce a COST diagnostic.
	noallocFailedPremise
	noallocUnknown
	noallocMayAllocate
)

var noallocNames = [...]string{"verified", "trust_dependent", "unknown", "unknown", "may_allocate"}

type noallocNode struct {
	fn       *Func
	id       string
	span     source.Span
	declared bool
	sites    []noallocSite
	callers  []noallocCall
	status   noallocStatus

	assumptions []NoallocAssumption

	distance int // number of steps to the chosen terminal, or zero without a witness
	first    WitnessStep
	next     *noallocNode
}

type noallocSite struct {
	span   source.Span
	status noallocStatus
	basis  string // nonempty at a C52 origin
}

type noallocCall struct {
	from     *noallocNode
	span     source.Span
	indirect bool
}

// C48, C50, C51: join formations and invocations of the exact type. Only
// the invocations become edges, directly between declarations.
type noallocCallbacks []*noallocCallbackType

type noallocCallbackType struct {
	typ    *types.Func
	calls  []noallocCall
	formed map[*noallocNode]bool
}

func (callbacks *noallocCallbacks) matching(typ *types.Func) *noallocCallbackType {
	for _, group := range *callbacks {
		if types.Identical(group.typ, typ) {
			return group
		}
	}
	group := &noallocCallbackType{typ: typ, formed: make(map[*noallocNode]bool)}
	*callbacks = append(*callbacks, group)
	return group
}

func (group *noallocCallbackType) form(fn *noallocNode) {
	if !group.formed[fn] {
		group.formed[fn] = true
		fn.callers = append(fn.callers, group.calls...)
	}
}

func (group *noallocCallbackType) invoke(from *noallocNode, span source.Span) {
	call := noallocCall{from: from, span: span, indirect: true}
	group.calls = append(group.calls, call)
	for fn := range group.formed {
		fn.callers = append(fn.callers, call)
	}
}

// Noalloc computes every program function's status after Collect and Resolve
// (C4, C9, P28). It reports COST.0001 and COST.0002 for failed @noalloc promises.
func Noalloc(prog *Program) ([]NoallocResult, []diag.Occurrence) { return noallocFor(prog, "") }

func noallocFor(prog *Program, target string) ([]NoallocResult, []diag.Occurrence) {
	var nodes []*noallocNode
	byFunc := map[*Func]*noallocNode{}
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			for _, decl := range mod.File.Decls {
				var name *syntax.Ident
				var attrs []*syntax.Attr
				var span source.Span
				switch d := decl.(type) {
				case *syntax.FnDecl:
					name, attrs, span = d.Name, d.Attrs, d.Sp
				case *syntax.ExternDecl:
					name, attrs, span = d.Name, d.Attrs, d.Sp
				default:
					continue
				}
				fn := prog.Info.Defs[name].(*Func)
				node := &noallocNode{fn: fn, id: noallocID(fn), span: span, declared: hasAttr(attrs, "noalloc")}
				nodes = append(nodes, node)
				byFunc[fn] = node
			}
		}
	}
	var callbacks noallocCallbacks
	var conversions []*noallocConversion
	desc := prog.TargetDescriptor(target)
	ptrBits := desc.PointerBits
	if target == "" {
		ptrBits = 64 // The target-neutral evaluator uses the stage-0 width.
	}
	flow := completionWalk{prog: prog, target: target, c: &bodyChecker{
		typeChecker: newTypeChecker(prog), ptrBits: ptrBits, target: desc,
	}}
	for _, node := range nodes {
		if prog.declFailed(target, node.fn.Decl) {
			node.sites = []noallocSite{{span: node.span, status: noallocFailedPremise}}
			continue
		}
		flow.c.mod = node.fn.Module
		walk := noallocWalk{node: node, info: prog.Info, byFunc: byFunc, excluded: prog.excludedArms[target].nodes, flow: &flow,
			callbacks: &callbacks, conversions: &conversions}
		walk.body()
	}
	propagateNoalloc(nodes)
	// C6, C7: a conversion to a @noalloc type needs verified or
	// trust-dependent evidence, as the converting module sees the
	// function. Reached admitted candidates join their C48 groups and
	// enable calls through their C32 bindings before propagation resumes.
	var diagnostics []diag.Occurrence
	admitted := false
	for _, conv := range conversions {
		ok := true
		if conv.opaque {
			ok = false
			diagnostics = append(diagnostics, diag.At("COST.0003", diag.Error, conv.span,
				"conversion of a function value to a @noalloc function type has no evidence: only a function name carries it"))
		}
		for _, fn := range conv.funcs {
			switch status := fn.statusFor(noallocCall{from: conv.from}); {
			case status == noallocFailedPremise:
				ok = false // D6: the callee's own failure is reported there
			case status > noallocTrustDependent:
				ok = false
				diagnostics = append(diagnostics, diag.At("COST.0003", diag.Error, conv.span,
					"conversion of "+fn.id+" to a @noalloc function type lacks a verified or trust-dependent guarantee"))
			}
		}
		if ok {
			for _, fn := range conv.formed {
				fn.callers = append(fn.callers, conv.namedCalls...)
				conv.group.form(fn)
				admitted = true
			}
		}
	}
	if admitted {
		propagateNoalloc(nodes)
	}
	chooseNoallocWitnesses(nodes)
	collectNoallocAssumptions(nodes)

	var results []NoallocResult
	for _, node := range nodes {
		result := NoallocResult{
			Func: node.fn, Declared: node.declared, Status: noallocNames[node.status],
			Assumptions: node.assumptions,
		}
		for step := node; step != nil && step.distance != 0; step = step.next {
			result.Witness = append(result.Witness, step.first)
		}
		results = append(results, result)
		if node.declared && node.status >= noallocUnknown {
			code, message := "COST.0002", " reaches an operation with unknown allocation status"
			if node.status == noallocMayAllocate {
				code, message = "COST.0001", " reaches an allocation request"
			}
			d := diag.At(code, diag.Error, node.span, "@noalloc function "+node.id+message)
			for _, step := range result.Witness {
				d.Related = append(d.Related, diag.Related{Role: step.Kind, Span: diag.FromSource(step.Span)})
			}
			diagnostics = append(diagnostics, d)
		}
	}
	return results, diagnostics
}

func noallocID(fn *Func) string { return fn.Module.Path + "::" + fn.Name() }

// C7 and C8: an ordinary module boundary can expose only a passing declared
// contract. An extern uses its own foreign-call summary in every module.
func (n *noallocNode) availableTo(call noallocCall) bool {
	// C48 uses the summary of the formed value, whose contract was
	// declared or admitted under C6 where it was formed.
	return call.indirect || n.fn.Fn == nil || n.fn.Module == call.from.fn.Module || n.declared && n.status < noallocFailedPremise
}

func (n *noallocNode) statusFor(call noallocCall) noallocStatus {
	// C7, D6: a missing annotation is independently unknown, but a
	// declaration with an unchecked promise carries the failed premise.
	if n.availableTo(call) || (n.declared && n.status == noallocFailedPremise) {
		return n.status
	}
	return noallocUnknown
}

// C4 and C27: start from the local summaries and propagate only increases.
// Losing a cross-module proof maps may_allocate to unknown, which preserves
// monotonicity at the boundary.
func propagateNoalloc(nodes []*noallocNode) {
	for _, node := range nodes {
		for _, site := range node.sites {
			node.status = max(node.status, site.status)
		}
	}
	queue := append([]*noallocNode(nil), nodes...)
	for i := 0; i < len(queue); i++ {
		callee := queue[i]
		for _, call := range callee.callers {
			status := callee.statusFor(call)
			if status > call.from.status {
				call.from.status = status
				queue = append(queue, call.from)
			}
		}
	}
}

// C52: follow each origin back through the final C4 call graph. C46 still
// limits which summaries cross a module boundary. The caller's own status
// and witness play no part in which origins it receives.
func collectNoallocAssumptions(nodes []*noallocNode) {
	for _, owner := range nodes {
		for _, site := range owner.sites {
			if site.basis == "" {
				continue
			}
			origin := NoallocAssumption{Owner: owner.id, Span: site.span, Basis: site.basis}
			seen := map[*noallocNode]bool{owner: true}
			queue := []*noallocNode{owner}
			for i := 0; i < len(queue); i++ {
				callee := queue[i]
				callee.assumptions = append(callee.assumptions, origin)
				for _, call := range callee.callers {
					if !seen[call.from] && callee.availableTo(call) {
						seen[call.from] = true
						queue = append(queue, call.from)
					}
				}
			}
		}
	}
	for _, node := range nodes {
		slices.SortFunc(node.assumptions, compareNoallocAssumptions)
		node.assumptions = slices.CompactFunc(node.assumptions, func(a, b NoallocAssumption) bool {
			return compareNoallocAssumptions(a, b) == 0
		})
	}
}

// V35 orders origins by their logical source position, owner and basis.
func compareNoallocAssumptions(a, b NoallocAssumption) int {
	return cmp.Or(
		cmp.Compare(a.Span.File.Path, b.Span.File.Path),
		cmp.Compare(a.Span.Start, b.Span.Start),
		cmp.Compare(a.Span.End, b.Span.End),
		cmp.Compare(a.Owner, b.Owner),
		cmp.Compare(a.Basis, b.Basis),
	)
}

// C10 and C27: seed the terminal sites for each node's final status, then
// walk backward through calls breadth-first to find the shortest witnesses.
func chooseNoallocWitnesses(nodes []*noallocNode) {
	for _, node := range nodes {
		for _, site := range node.sites {
			if site.status == node.status {
				kind := "unavailable"
				if site.status == noallocMayAllocate {
					kind = "allocation"
				}
				node.offerWitness(1, WitnessStep{Span: site.span, Kind: kind, Owner: node.id}, nil)
			}
		}
		for _, call := range node.callers {
			if !node.availableTo(call) && call.from.status == node.statusFor(call) {
				call.from.offerWitness(1, WitnessStep{
					Span: call.span, Kind: "unavailable", Owner: call.from.id, Callee: node.id,
				}, nil)
			}
		}
	}
	var queue []*noallocNode
	for _, node := range nodes {
		if node.distance != 0 {
			queue = append(queue, node)
		}
	}
	for i := 0; i < len(queue); i++ {
		callee := queue[i]
		for _, call := range callee.callers {
			from := call.from
			if from.status != callee.status || !callee.availableTo(call) {
				continue
			}
			if from.distance == 0 {
				queue = append(queue, from)
			}
			from.offerWitness(callee.distance+1, WitnessStep{
				Span: call.span, Kind: "call", Owner: from.id, Callee: callee.id,
			}, callee)
		}
	}
}

func (n *noallocNode) offerWitness(distance int, first WitnessStep, next *noallocNode) {
	// Identical first tuples identify the same edge and therefore share a suffix.
	if n.distance == 0 || distance < n.distance || distance == n.distance && witnessLess(first, n.first) {
		n.distance, n.first, n.next = distance, first, next
	}
}

func witnessLess(a, b WitnessStep) bool {
	return cmp.Or(
		cmp.Compare(a.Span.File.Path, b.Span.File.Path),
		cmp.Compare(a.Span.Start, b.Span.Start),
		cmp.Compare(a.Span.End, b.Span.End),
		cmp.Compare(a.Kind, b.Kind),
		cmp.Compare(a.Owner, b.Owner),
		cmp.Compare(a.Callee, b.Callee),
	) < 0
}
