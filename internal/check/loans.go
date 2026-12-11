package check

import (
	"maps"
	"sort"
	"strconv"
	"strings"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Loans checks origin contracts and live loans after body type checking.
func Loans(prog *Program) []diag.Occurrence { return loansFor(prog, "") }

func loansFor(prog *Program, target string) []diag.Occurrence {
	contracts := loanContracts{
		info: prog.Info, byFn: make(map[*types.Func]loanContract), seen: make(map[syntax.Type]bool),
	}
	var functions []*syntax.FnDecl
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			for _, decl := range mod.File.Decls {
				contracts.decl(decl)
				if f, ok := decl.(*syntax.FnDecl); ok && f.Body != nil {
					functions = append(functions, f)
				}
			}
		}
	}
	// Register function result contexts before checking annotations that
	// remain outside signatures, including those in unreachable bodies.
	for t := range prog.Info.TypeOf {
		if _, ok := t.(*syntax.FnType); ok {
			contracts.annotation(t)
		}
	}
	for t := range prog.Info.TypeOf {
		contracts.annotation(t)
	}
	ds := contracts.ds
	for _, f := range functions {
		c := newLoanWalk(&contracts, f, prog.excludedArms[target].nodes)
		if c != nil {
			ds = append(ds, c.check()...)
		}
	}
	sort.SliceStable(ds, func(i, j int) bool {
		a, b := ds[i].Span.(diag.Span), ds[j].Span.(diag.Span)
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Start != b.Start {
			return a.Start < b.Start
		}
		if a.End != b.End {
			return a.End < b.End
		}
		return ds[i].Code < ds[j].Code
	})
	return ds
}

type loanSlot int

type loanKind uint8

const (
	loanStorage   loanKind = iota // a place, without an active loan
	loanTemporary                 // a fresh value, borrowable for a full expression
	loanBorrowed                  // a read/write parameter's place
	loanViewPlace                 // an element place reached through a view
	loanBinder                    // a shared match or iteration binding
	loanView
	loanPointer // A30: carries provenance without a loan
	loanShared
	loanTraversal         // S14: a shared loan of a directly traversed array or slice
	loanTraversalReborrow // S14: shared traversal through an existing loan
	loanExclusive
	loanReserved // I6: compatible with reads
	loanSplit    // O15: an exclusive split binding, which may be reborrowed
	loanThreadRead
	loanThreadWrite
	loanThreadView   // a view a worker reads, retagged from loanView (T162)
	loanThreadResult // H10: carried view origin, usable after joining
)

// A root is a resolved storage binding, temporary expression, or the
// distinguished static/invocation origin. A path selects a component within
// a value, separately from the storage region covered by its loan. A field
// is that region: the struct field path of the place within its root, ""
// for the whole root (O14). Inline variant payload storage is materialized
// in a local slot by stage 0 and cannot supply a caller's returned view.
type loanRef struct {
	root          any
	kind          loanKind
	path          string
	field         string
	inlinePayload *Local
}

// B7, O36, I5: fresh backing storage for a checked slice, distinct
// from the call-scoped argument borrow of the same expression.
type loanSliceTemp struct{ source syntax.Expr }

// O13, O14: two regions of one root overlap unless they select distinct
// fields; a field overlaps every place that contains it.
func loanFieldsOverlap(a, b string) bool {
	for a != "" && b != "" {
		left, restA, _ := strings.Cut(a, ".")
		right, restB, _ := strings.Cut(b, ".")
		if left != right {
			leftSplit, rightSplit := strings.HasPrefix(left, "@"), strings.HasPrefix(right, "@")
			switch {
			case leftSplit && rightSplit:
				// O15: only siblings of the same split prove disjoint ranges.
				splitA, _, _ := strings.Cut(left, ":")
				splitB, _, _ := strings.Cut(right, ":")
				return splitA != splitB
			case leftSplit:
				// A range cannot make an array disjoint from a projection
				// of the same array. Compare the underlying fields.
				a = restA
				continue
			case rightSplit:
				b = restB
				continue
			default:
				return false
			}
		}
		a, b = restA, restB
	}
	return true
}

// O8, O13, O15: on a traversal reborrow, a write parameter or a split
// range (marked by an @ component) supplies the exclusive parent loan.
func (ref loanRef) hasExclusiveParent() bool {
	param, ok := ref.root.(*Param)
	return ok && param.Mode == syntax.Write || strings.Contains(ref.field, "@")
}

// O4, O8, O21: a view held in a parameter's incoming value points into
// caller storage, which outlives the invocation: moving or destroying the
// parameter does not invalidate it. The parameter remains its origin for
// O19.
type loanCaller struct{ param *Param }

type loanOrigin uint8

const (
	loanStatic loanOrigin = iota
	loanInvocation
)

type loanRefs map[loanRef]struct{}
type loanState map[loanSlot]loanRefs
type loanLive map[loanSlot]source.Span

type loanEvent struct {
	prev, next []int
	at         source.Span
	uses       []loanSlot
	def        loanSlot
	value      func(loanState) loanRefs
	access     loanKind
	places     func(loanState) loanRefs
	kill       any
	escape     loanSlot
	result     loanSlot
	rawData    loanSlot
	threadRead loanSlot
	commit     loanSlot // I6: the reservation this event's store commits
}

// O3, O12, I2, I5: solve reachable uses backwards first, then propagate
// the origins of those values forwards. Both equations join branch edges
// and revisit loop edges until stable. Each definition kills the old slot.
func (c *loanWalk) check() []diag.Occurrence {
	events := c.events
	liveIn := make([]loanLive, len(events))
	liveOut := make([]loanLive, len(events))
	loanWorklist(len(events), true, func(i int) []int {
		e := events[i]
		out := make(loanLive)
		for _, next := range e.next {
			for slot, at := range liveIn[next] {
				loanUse(out, slot, at)
			}
		}
		liveOut[i] = out
		in := maps.Clone(out)
		delete(in, e.def)
		for _, slot := range e.uses {
			loanUse(in, slot, e.at)
		}
		if maps.Equal(liveIn[i], in) {
			return nil
		}
		liveIn[i] = in
		return e.prev
	})

	// A projected component path can grow around a loop in a recursive
	// aggregate. An acyclic path fits in the syntactic type and expression
	// nodes. Widen a recursive suffix to keep the loop domain finite.
	pathDepth := len(events) + len(c.info.TypeOf)
	before := make([]loanState, len(events))
	after := make([]loanState, len(events))
	loanWorklist(len(events), false, func(i int) []int {
		e := events[i]
		in := make(loanState)
		for _, prev := range e.prev {
			for slot := range liveIn[i] {
				if refs := after[prev][slot]; len(refs) != 0 {
					if in[slot] == nil {
						in[slot] = make(loanRefs)
					}
					maps.Copy(in[slot], refs)
				}
			}
		}
		before[i] = in
		out := make(loanState)
		for slot := range liveOut[i] {
			if slot != e.def {
				out[slot] = in[slot]
			} else if e.value != nil {
				out[slot] = loanBoundPaths(e.value(in), pathDepth)
			}
		}
		if maps.EqualFunc(after[i], out, maps.Equal[loanRefs]) {
			return nil
		}
		after[i] = out
		return e.next
	})

	for i, event := range events {
		c.checkEvent(event, before[i], liveIn[i])
	}
	return c.ds
}

func loanWorklist(n int, reverse bool, update func(int) []int) {
	queue := make([]int, n)
	pending := make([]bool, n)
	for i := range queue {
		queue[i], pending[i] = i, true
		if reverse {
			queue[i] = n - 1 - i
		}
	}
	for len(queue) != 0 {
		i := queue[0]
		queue = queue[1:]
		pending[i] = false
		for _, j := range update(i) {
			if !pending[j] {
				queue = append(queue, j)
				pending[j] = true
			}
		}
	}
}

func loanUse(live loanLive, slot loanSlot, at source.Span) {
	if slot != 0 {
		if previous, ok := live[slot]; !ok || at.Start < previous.Start || at.Start == previous.Start && at.End < previous.End {
			live[slot] = at
		}
	}
}

// Q4, Q6, O33: find the most specific conflict, then attach a surviving
// use. Choose deterministically when several origins or uses overlap.
func (c *loanWalk) checkEvent(e loanEvent, in loanState, live loanLive) {
	if e.escape != 0 {
		for ref := range in[e.escape] {
			if ref.kind == loanBinder || ref.kind == loanBorrowed || ref.kind == loanViewPlace || ref.kind == loanSplit {
				c.report("LOAN.0004", e.at, "a loan cannot be stored, returned, or passed by value", source.Span{})
				break
			}
		}
	}
	if e.threadRead != 0 {
		if _, temporary := in[e.threadRead][loanRef{kind: loanTemporary}]; temporary {
			c.report("THREAD.0006", e.at, "a temporary read argument cannot outlive dispatch through the join", source.Span{})
		}
	}
	if e.result != 0 {
		c.checkResult(e.at, in[e.result])
	}
	places := loanRefs(nil)
	if e.places != nil {
		places = e.places(in)
	}
	if e.kill == nil && len(places) == 0 {
		return
	}
	var best struct {
		priority int
		code     string
		root     string
		use      source.Span
	}
	const traversalReborrowPriority = 4
	// The choice is a total order, independent of map iteration: priority,
	// then the earlier surviving use, the root's name and the code.
	record := func(priority int, code string, root any, use source.Span) {
		name := loanRootName(root)
		if best.priority == 0 || priority < best.priority || priority == best.priority &&
			(use.Start < best.use.Start || use.Start == best.use.Start &&
				(name < best.root || name == best.root && code < best.code)) {
			best.priority, best.code, best.root, best.use = priority, code, name, use
		}
	}
	for slot, refs := range in {
		for ref := range refs {
			switch ref.kind {
			case loanView, loanBinder, loanShared, loanTraversal, loanTraversalReborrow, loanExclusive, loanReserved, loanSplit, loanThreadRead, loanThreadWrite, loanThreadView:
			default:
				continue
			}
			// H9, O13, O15 (VOTE12): a worker's shared reborrow of a
			// split range conflicts with exclusive access through its parent.
			sharedSplitRead := ref.kind == loanThreadRead && strings.Contains(ref.field, "@")
			// I6: only the committing store may replace a reserved
			// destination; a move during its RHS invalidates it.
			if e.kill != nil && ref.root == e.kill && ref.kind == loanReserved && slot != e.commit {
				record(2, "LOAN.0009", ref.root, live[slot]) // Q33: below LOAN.0007
				continue
			}
			if e.kill != nil && ref.root == e.kill && sharedSplitRead {
				record(5, "LOAN.0008", ref.root, live[slot])
				continue
			}
			if e.kill != nil && ref.root == e.kill && (ref.kind == loanTraversal || ref.kind == loanThreadRead || ref.kind == loanThreadWrite) {
				// S14, H4, H9, O13, Q2, Q4 (VOTE10 2, VOTE11 3): a direct
				// loan conflicts with moves and replacements as with other
				// exclusive accesses. A view or reborrow takes precedence.
				record(6, "LOAN.0010", ref.root, live[slot])
				continue
			}
			if e.kill != nil && ref.root == e.kill && ref.kind != loanReserved {
				record(1, "LOAN.0007", ref.root, live[slot])
				continue
			}
			for place := range places {
				if place.root != ref.root || !loanFieldsOverlap(place.field, ref.field) {
					continue
				}
				exclusive := e.access == loanExclusive || e.access == loanThreadWrite
				switch {
				case ref.kind == loanSplit && (place.field == ref.field || strings.HasPrefix(place.field, ref.field+".")):
					// Access through the split binding itself (including descendants).
				case exclusive && (ref.kind == loanView || ref.kind == loanThreadView):
					record(3, "LOAN.0001", ref.root, live[slot])
				case exclusive && ref.kind == loanTraversalReborrow && ref.hasExclusiveParent():
					// S14, O13, O33, Q4 (VOTE12): identify the live
					// traversal even if its split parent is also live.
					record(traversalReborrowPriority, "LOAN.0008", ref.root, c.traversalSources[slot])
				case ref.kind == loanSplit || exclusive && sharedSplitRead:
					record(5, "LOAN.0008", ref.root, live[slot])
				case exclusive || ref.kind == loanExclusive || ref.kind == loanThreadWrite:
					// Q4: LOAN.0010 applies only absent the more specific
					// reborrow trigger, LOAN.0008.
					record(6, "LOAN.0010", ref.root, live[slot])
				}
			}
		}
	}
	switch best.code {
	case "LOAN.0001":
		c.report(best.code, e.at, "exclusive access overlaps a live view of "+best.root, best.use)
	case "LOAN.0007":
		c.report(best.code, e.at, "invalidation of "+best.root+" while a derived loan is live", best.use)
	case "LOAN.0009":
		c.report(best.code, e.at, "invalidation of the reserved destination "+best.root+" before its store", best.use)
	case "LOAN.0008", "LOAN.0010":
		d := c.report(best.code, e.at, "incompatible overlapping accesses to "+best.root, best.use)
		if best.priority == traversalReborrowPriority {
			// I6, O33: the reservation may have already reported the
			// split conflict at the same store. Attach the traversal.
			d.Related = append(d.Related[:0], diag.Related{Role: "surviving_use", Span: diag.FromSource(best.use)})
		}
	}
}

func (c *loanWalk) checkResult(at source.Span, refs loanRefs) {
	if c.ownedOrigin != nil {
		// O19, O20, O21 (T162): the by-value origin's storage ends with
		// the invocation; a view into it outlives it.
		for ref := range refs {
			if ref.kind == loanView && !loanViewContents(ref.path) && ref.root == c.ownedOrigin {
				c.report("LOAN.0007", at, "returned view outlives the storage of by-value parameter "+c.ownedOrigin.Name(), at)
				return
			}
		}
	}
	if !c.contract.valid {
		return
	}
	wrong, sliceTemp, otherOrigin := false, false, false
	for ref := range refs {
		if ref.kind != loanView || loanViewContents(ref.path) {
			continue
		}
		if _, temp := ref.root.(loanSliceTemp); temp {
			sliceTemp = true
			continue
		}
		otherOrigin = true
		if ref.root == loanStatic {
			continue
		}
		if ref.root == loanInvocation {
			c.report("LOAN.0006", at, "a trusted-invocation view escapes through the result", source.Span{})
			return
		}
		root := ref.root
		if caller, ok := root.(loanCaller); ok {
			root = caller.param
		}
		wrong = wrong || c.contract.static || root != c.origin
	}
	// O19, O21, D6: report a definitely temporary return as an
	// escape from the full expression. A mixed return still fails its
	// single declared origin contract (including the temporary path).
	if sliceTemp && !otherOrigin {
		c.report("LOAN.0007", at, "returned view outlives its temporary source", at)
	} else if wrong || sliceTemp {
		c.report("LOAN.0006", at, "returned view does not derive from the declared origin", source.Span{})
	}
}

func (c *loanWalk) report(code string, at source.Span, msg string, related source.Span) *diag.Occurrence {
	key := struct {
		code string
		span source.Span
	}{code, at}
	if index, ok := c.reported[key]; ok {
		return &c.ds[index]
	}
	c.reported[key] = len(c.ds)
	d := diag.At(code, diag.Error, at, msg)
	if related.File != nil {
		d.Related = []diag.Related{{Role: "surviving_use", Span: diag.FromSource(related)}}
	}
	c.ds = append(c.ds, d)
	return &c.ds[len(c.ds)-1]
}

func loanRootName(root any) string {
	if obj, ok := root.(Object); ok {
		return obj.Name()
	}
	if caller, ok := root.(loanCaller); ok {
		return caller.param.Name()
	}
	switch root {
	case loanStatic:
		return "static storage"
	case loanInvocation:
		return "trusted invocation storage"
	default:
		return "temporary storage"
	}
}

func loanComponents(refs loanRefs) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if ref.kind == loanView || ref.kind == loanPointer {
			out[ref] = struct{}{}
		}
	}
	return out
}

// A view can be indexed to recover views already present in its sequence.
// The @ component marks referents of that sequence, outside the view value
// itself for O19.
func loanViewContents(path string) bool {
	return strings.Contains("/"+path, "/@/")
}

// loanPayloadKey is the path component of payload j of a variant with n
// payloads: the variant name, with the position when there are several.
func loanPayloadKey(variant string, j, n int) string {
	if n <= 1 {
		return variant
	}
	return variant + "#" + strconv.Itoa(j)
}

func loanWrap(refs loanRefs, part string) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if ref.kind != loanView && ref.kind != loanPointer {
			continue
		}
		ref.path = part + "/" + ref.path
		out[ref] = struct{}{}
	}
	return out
}

func loanBoundPaths(refs loanRefs, depth int) loanRefs {
	var out loanRefs
	for ref := range refs {
		if strings.Count(ref.path, "/") > depth {
			if out == nil {
				out = maps.Clone(refs)
			}
			delete(out, ref)
			parts := strings.SplitN(ref.path, "/", depth+1)
			parts[depth] = "?"
			ref.path = strings.Join(parts, "/")
			out[ref] = struct{}{}
		}
	}
	if out == nil {
		return refs
	}
	return out
}

func loanProject(refs loanRefs, part string) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if ref.kind != loanView && ref.kind != loanPointer {
			continue
		}
		first, rest, ok := strings.Cut(ref.path, "/")
		if ref.path == "?" {
			out[ref] = struct{}{}
		}
		if ok && loanPartsOverlap(part, first) {
			ref.path = rest
			out[ref] = struct{}{}
		}
	}
	return out
}

func loanPlace(refs loanRefs) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if ref.kind == loanStorage || ref.kind == loanBorrowed || ref.kind == loanViewPlace || ref.kind == loanBinder || ref.kind == loanSplit {
			out[ref] = struct{}{}
		}
	}
	return out
}

func loanBacking(refs loanRefs) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if (ref.kind == loanView || ref.kind == loanTraversal || ref.kind == loanTraversalReborrow) && ref.path == "" {
			out[ref] = struct{}{}
		}
	}
	if len(out) == 0 {
		return loanPlace(refs)
	}
	return out
}
