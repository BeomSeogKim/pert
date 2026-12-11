package check

import (
	"cmp"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
)

// NoallocResult is the outcome for one function.
type NoallocResult struct {
	Func     *Func
	Declared bool
	Status   string // P13, C27
	Witness  []WitnessStep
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

	distance int // number of steps to the chosen terminal, or zero without a witness
	first    WitnessStep
	next     *noallocNode
}

type noallocSite struct {
	span   source.Span
	status noallocStatus
}

type noallocCall struct {
	from *noallocNode
	span source.Span
}

// Noalloc computes every root-package function's status after Collect and
// Resolve. It reports COST.0001 and COST.0002 for failed @noalloc promises.
func Noalloc(prog *Program) ([]NoallocResult, []diag.Occurrence) { return noallocFor(prog, "") }

func noallocFor(prog *Program, target string) ([]NoallocResult, []diag.Occurrence) {
	var nodes, roots []*noallocNode
	byFunc := map[*Func]*noallocNode{}
	for i, pkg := range prog.Packages {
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
				if i == 0 {
					roots = append(roots, node)
				}
			}
		}
	}
	// C4 (T143): one node stands for every call through a @noalloc type.
	indirect := &noallocNode{id: "indirect @noalloc call"}
	var conversions []*noallocConversion
	for _, node := range nodes {
		if prog.declFailed(target, node.fn.Decl) {
			node.sites = []noallocSite{{span: node.span, status: noallocFailedPremise}}
			continue
		}
		walk := noallocWalk{node: node, info: prog.Info, byFunc: byFunc, excluded: prog.excludedArms[target].nodes,
			indirect: indirect, conversions: &conversions}
		walk.body()
	}
	all := append(append([]*noallocNode(nil), nodes...), indirect)
	propagateNoalloc(all)
	// C6, C7: a conversion to a @noalloc type needs verified or
	// trust-dependent evidence, as the converting module sees the
	// function; an admitted one joins the indirect node's callees, and
	// the summaries are propagated again (they only increase).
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
			switch status := fn.statusFor(conv.from); {
			case status == noallocFailedPremise:
				ok = false // D6: the callee's own failure is reported there
			case status > noallocTrustDependent:
				ok = false
				diagnostics = append(diagnostics, diag.At("COST.0003", diag.Error, conv.span,
					"conversion of "+fn.id+" to a @noalloc function type lacks a verified or trust-dependent guarantee"))
			}
		}
		if ok {
			for _, fn := range conv.funcs {
				fn.callers = append(fn.callers, noallocCall{from: indirect, span: conv.span})
				admitted = true
			}
		}
	}
	if admitted {
		propagateNoalloc(all)
	}
	chooseNoallocWitnesses(all)

	var results []NoallocResult
	for _, node := range roots {
		result := NoallocResult{Func: node.fn, Declared: node.declared, Status: noallocNames[node.status]}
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
func (n *noallocNode) availableTo(from *noallocNode) bool {
	if n.fn == nil || from.fn == nil {
		// C4, C6 (T143): the indirect node and its callees: each callee
		// is a declared contract or a conversion admitted with evidence.
		return true
	}
	return n.fn.Fn == nil || n.fn.Module == from.fn.Module || n.declared && n.status < noallocFailedPremise
}

func (n *noallocNode) statusFor(from *noallocNode) noallocStatus {
	// C7, D6: a missing annotation is independently unknown, but a
	// declaration with an unchecked promise carries the failed premise.
	if n.availableTo(from) || (n.declared && n.status == noallocFailedPremise) {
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
			status := callee.statusFor(call.from)
			if status > call.from.status {
				call.from.status = status
				queue = append(queue, call.from)
			}
		}
	}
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
			if !node.availableTo(call.from) && call.from.status == node.statusFor(call.from) {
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
			if from.status != callee.status || !callee.availableTo(from) {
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
