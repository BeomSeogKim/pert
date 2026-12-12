package check

import (
	"maps"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

type loanWalk struct {
	*loanContracts
	// splitSources locates the original array within a local (O15, O20).
	splitSources map[Object]splitSource
	contract     loanContract
	result       types.Type
	origin       Object
	// ownedOrigin is the by-value parameter the contract names (T162).
	ownedOrigin *Param
	objects     map[Object]loanSlot
	nextSlot    loanSlot
	events      []loanEvent
	tails       []int
	locals      []Object
	sliceTemps  []loanSliceTemp
	returned    source.Span // the call whose value a return statement takes
	loop        *loanLoop
	tasks       []loanSlot
	ds          []diag.Occurrence
	reported    map[struct {
		code string
		span source.Span
	}]int
	excluded map[any]bool // G10: arms excluded from the target's checking

	// S14, O33: the source of each traversal loan.
	traversalSources map[loanSlot]source.Span
}

// armExcluded marks the edge into an arm that G10 excludes as unreachable.
func (c *loanWalk) armExcluded(arm any) bool {
	if c.excluded[arm] {
		c.tails = nil
		return true
	}
	return false
}

type loanLoop struct {
	unselected  int // G10, S16: depth of unselected arms inside this loop
	head, depth int
	taskDepth   int
	breaks      []int
}

func newLoanWalk(contracts *loanContracts, f *syntax.FnDecl, excluded map[any]bool) *loanWalk {
	fn, _ := contracts.info.Defs[f.Name].(*Func)
	if fn == nil || fn.Type == nil {
		return nil
	}
	c := &loanWalk{
		loanContracts: contracts, contract: contracts.byFn[fn.Type], result: fn.Type.Result,
		objects: make(map[Object]loanSlot), excluded: excluded,
		reported: make(map[struct {
			code string
			span source.Span
		}]int),
	}
	c.events = append(c.events, loanEvent{})
	c.tails = []int{0}
	for i, p := range f.Params {
		obj, ok := c.info.Defs[p.Name].(*Param)
		if !ok || obj.Type == nil || obj.Type == invalid {
			continue
		}
		if c.contract.valid && c.contract.param == i {
			c.origin = obj
		}
		if c.contract.owned == i {
			c.ownedOrigin = obj
		}
		c.define(c.objectSlot(obj), p.Sp, nil, func(loanState) loanRefs {
			return loanTypedRefs(obj.Type, loanCaller{obj})
		})
	}
	c.block(f.Body)
	return c
}

func (c *loanWalk) slot() loanSlot {
	c.nextSlot++
	return c.nextSlot
}

func (c *loanWalk) objectSlot(obj Object) loanSlot {
	if c.objects[obj] == 0 {
		c.objects[obj] = c.slot()
	}
	return c.objects[obj]
}

func (c *loanWalk) edge(from, to int) {
	c.events[from].next = append(c.events[from].next, to)
	c.events[to].prev = append(c.events[to].prev, from)
}

func (c *loanWalk) emit(e loanEvent) int {
	if len(c.tails) == 0 {
		return -1
	}
	i := len(c.events)
	// H9: a worker's loans are still live if the parent never reaches
	// a normal exit (including where the parent traps).
	e.uses = append(e.uses, c.tasks...)
	c.events = append(c.events, e)
	for _, prev := range c.tails {
		c.edge(prev, i)
	}
	c.tails = []int{i}
	return i
}

func (c *loanWalk) define(def loanSlot, at source.Span, uses []loanSlot, value func(loanState) loanRefs) {
	c.emit(loanEvent{at: at, uses: uses, def: def, value: value})
}

func (c *loanWalk) typed(e syntax.Expr) bool {
	t := c.info.Types[e]
	return t != nil && t != invalid
}

func (c *loanWalk) block(b *syntax.Block) {
	if b == nil {
		return
	}
	depth := len(c.locals)
	for _, s := range b.Stmts {
		c.stmt(s)
	}
	c.dropLocals(depth, loanEnd(b.Sp))
	c.locals = c.locals[:depth]
}

func loanEnd(at source.Span) source.Span {
	at.Start = at.End - 1
	return at
}

func (c *loanWalk) dropLocals(depth int, at source.Span) {
	for i := len(c.locals) - 1; i >= depth; i-- {
		obj := c.locals[i]
		c.emit(loanEvent{at: at, kill: obj, def: c.objectSlot(obj)})
	}
}

// B7, O12, O36, O37, I5: end a checked slice's fresh source at the
// full-expression edge. Outgoing uses expose any surviving views.
func (c *loanWalk) endSliceTemps(depth int, at source.Span) {
	for i := len(c.sliceTemps) - 1; i >= depth; i-- {
		c.emit(loanEvent{at: loanEnd(at), kill: c.sliceTemps[i]})
	}
	c.sliceTemps = c.sliceTemps[:depth]
}

func (c *loanWalk) fullExpr(e syntax.Expr) {
	depth := len(c.sliceTemps)
	c.expr(e, false)
	c.endSliceTemps(depth, bodySpan(e))
}

func (c *loanWalk) stmt(s syntax.Stmt) {
	if len(c.tails) == 0 {
		return
	}
	switch s := s.(type) {
	case *syntax.Block:
		c.block(s)
	case *syntax.LetStmt:
		obj, _ := c.info.Defs[s.Name].(*Local)
		if obj != nil && obj.Type != invalid && c.typed(s.Value) {
			depth := len(c.sliceTemps)
			v := c.take(s.Value)
			c.endSliceTemps(depth, bodySpan(s.Value))
			c.locals = append(c.locals, obj)
			c.store(c.objectSlot(obj), bodySpan(s.Value), v, nil, 0)
		}
	case *syntax.AssignStmt:
		c.assign(s)
	case *syntax.SplitStmt:
		c.split(s)
	case *syntax.SpawnStmt:
		c.spawn(s)
	case *syntax.ReturnStmt:
		c.returnValue(s.Value, s.Sp)
	case *syntax.DiscardStmt:
		c.fullExpr(s.Value)
	case *syntax.ExprStmt:
		c.fullExpr(s.X)
	case *syntax.IfStmt:
		c.branch(s.Cond, true, func() {
			if !c.armExcluded(s.Then) {
				c.block(s.Then)
			}
		}, func() {
			if s.Else == nil && !c.armExcluded(implicitElse{s}) || s.Else != nil && !c.armExcluded(s.Else) {
				c.stmt(s.Else)
			}
		})
	case *syntax.MatchStmt:
		c.match(s.Subject, true, len(s.Arms), func(i int) []syntax.Pattern { return s.Arms[i].Pats }, func(i int, pats []syntax.Pattern, subject loanSlot) {
			arm := s.Arms[i]
			if c.armExcluded(arm) {
				return
			}
			c.arm(pats, subject, arm.Sp, func() { c.block(arm.Body) })
		})
	case *syntax.ForStmt:
		c.forStmt(s)
	case *syntax.WhileStmt:
		c.whileStmt(s)
	case *syntax.BreakStmt:
		c.loopExit(s.Sp, false)
	case *syntax.ContinueStmt:
		c.loopExit(s.Sp, true)
	}
}

func (c *loanWalk) store(def loanSlot, at source.Span, value loanSlot, kill Object, hold loanSlot) {
	c.emit(loanEvent{
		at: at, uses: []loanSlot{value, hold}, def: def, kill: kill, commit: hold,
		value: func(in loanState) loanRefs { return loanComponents(in[value]) },
	})
}

// I3, I4, I6: reserve the destination while evaluating the RHS. The old
// value remains in place until the replacement is installed.
func (c *loanWalk) assign(s *syntax.AssignStmt) {
	if !(&ownershipChecker{info: c.info}).mutable(s.Target) {
		return // LOAN.0002 (ownership pass)
	}
	if _, whole := ungroupOwnership(s.Target).(*syntax.PathExpr); !whole {
		c.assignField(s)
		return
	}
	var obj Object
	switch o := c.object(s.Target).(type) {
	case *Local:
		if o.Var {
			obj = o
		}
	case *Param:
		// O21, O35: replacing the storage lent through a write parameter
		// invalidates views of it as replacing a var does.
		if o.Mode == syntax.Write {
			obj = o
		}
	}
	if obj == nil || !c.typed(s.Target) || !c.typed(s.Value) {
		return
	}
	at := bodySpan(s.Target)
	hold := c.reserve(at, func(loanState) loanRefs { return loanRefs{{root: obj}: {}} })
	depth := len(c.sliceTemps)
	value := c.takeReserved(s.Value, hold)
	c.endSliceTemps(depth, bodySpan(s.Value))
	if s.Op != "=" {
		// I4, H13: the RHS may read the old value; the final write
		// still conflicts with a shared worker loan.
		c.emit(loanEvent{at: at, uses: []loanSlot{value, hold}})
		c.emit(loanEvent{at: at, access: loanExclusive,
			places: func(loanState) loanRefs { return loanRefs{{root: obj}: {}} },
		})
		return
	}
	c.store(c.objectSlot(obj), at, value, obj, hold)
}

// I3, I6: reserve the identity of a destination before its RHS. The
// reservation is compatible with shared reads; it lasts through the RHS
// and ends where its slot is last used.
func (c *loanWalk) reserve(at source.Span, places func(loanState) loanRefs) loanSlot {
	hold := c.slot()
	c.emit(loanEvent{
		at: at, def: hold, access: loanReserved, places: places,
		value: func(in loanState) loanRefs { return loanRetag(places(in), loanReserved) },
	})
	return hold
}

// I3, I6: the reservation is used by every event of the RHS, so it
// stays live on a path that leaves the RHS by return, break, continue
// or `?` before reaching the store, as an iteration loan does.
func (c *loanWalk) takeReserved(e syntax.Expr, hold loanSlot) loanSlot {
	depth := len(c.tasks)
	c.tasks = append(c.tasks, hold)
	value := c.take(e)
	c.tasks = c.tasks[:depth]
	return value
}

// O13, O14, O21, I3, I4, I6: a field or element destination is reserved
// before its RHS; storing is then an exclusive access to that place. The
// stored value replaces the views at an exact destination (O20); a
// computed index adds its views to those already held.
func (c *loanWalk) assignField(s *syntax.AssignStmt) {
	if !c.typed(s.Target) || !c.typed(s.Value) {
		return
	}
	at := bodySpan(s.Target)
	depth := len(c.sliceTemps)
	place := c.expr(s.Target, true)
	hold := c.reserve(at, func(in loanState) loanRefs { return loanPlace(in[place]) })
	value := c.takeReserved(s.Value, hold)
	c.endSliceTemps(depth, bodySpan(s.Value))
	c.emit(loanEvent{at: at, uses: []loanSlot{value, hold}})
	store := loanEvent{
		at: at, uses: []loanSlot{place, value}, access: loanExclusive,
		places: func(in loanState) loanRefs { return loanPlace(in[place]) },
	}
	if root, parts, exact := c.fieldPath(s.Target); root != nil && s.Op == "=" {
		slot, path := c.objectSlot(root), strings.Join(parts, "/")
		store.def = slot
		store.uses = append(store.uses, slot)
		store.value = func(in loanState) loanRefs {
			refs := make(loanRefs)
			for ref := range in[slot] {
				if exact && (ref.kind == loanView || ref.kind == loanPointer) {
					loanKeepOtherComponents(refs, ref, parts, "")
				} else {
					refs[ref] = struct{}{}
				}
			}
			maps.Copy(refs, loanWrap(in[value], path))
			return refs
		}
	}
	c.emit(store)
}

// fieldPath returns the root object of a projected destination, the path
// components that select the destination within it, and whether they
// identify a single place.
func (c *loanWalk) fieldPath(e syntax.Expr) (Object, []string, bool) {
	var parts []string
	exact := true
	for {
		switch x := ungroupOwnership(e).(type) {
		case *syntax.SelectExpr:
			parts = append([]string{x.Name.Name}, parts...)
			e = x.X
			continue
		case *syntax.IndexExpr:
			if source := c.splitSource(x.X); source.root != nil && x.Index != nil {
				part, known := source.indexPart(loanIndexPart(x.Index))
				return source.root, source.elementPath(part, parts), exact && source.exactPath && known
			}
			array, ok := c.info.Types[x.X].(*types.Array)
			if !ok || x.Index == nil {
				return nil, nil, false // an element of borrowed storage
			}
			part := loanIndexPart(x.Index)
			if part == "*" {
				part = (loanIndices{end: array.Len}).part()
				exact = false
			}
			parts = append([]string{part}, parts...)
			e = x.X
			continue
		case *syntax.PathExpr:
			return c.object(x), parts, exact
		}
		return nil, nil, false
	}
}

func (c *loanWalk) returnValue(e syntax.Expr, sp source.Span) {
	if c.typed(e) {
		depth := len(c.sliceTemps)
		returned := c.returned
		c.returned = bodySpan(ungroupOwnership(e))
		v := c.take(e)
		c.returned = returned
		c.sliceTemps = c.sliceTemps[:depth] // checkResult handles the outgoing value.
		if bodyCompatible(c.result, c.info.Types[e]) {
			c.emit(loanEvent{at: bodySpan(e), uses: []loanSlot{v}, result: v})
		}
	}
	at := bodySpan(e)
	if e == nil {
		at = sp // S14: a bare return is where an iteration loan is last used.
	}
	c.finishTasks(0, at)
	c.tails = nil
}

func (c *loanWalk) branch(cond syntax.Expr, full bool, yes, no func()) {
	if t := c.info.Types[cond]; t != bodyBool && t != bodyNever {
		return
	}
	if full {
		c.fullExpr(cond)
	} else {
		c.expr(cond, false)
	}
	if value, known := knownBool(c.info, cond); known {
		entry := c.tails
		if value {
			yes()
			c.unselectedArm(entry, no)
		} else {
			no()
			c.unselectedArm(entry, yes)
		}
		return
	}
	branch := c.tails
	yes()
	first := c.tails
	c.tails = branch
	no()
	c.tails = append(first, c.tails...)
}

func (c *loanWalk) match(e syntax.Expr, full bool, count int, patterns func(int) []syntax.Pattern, arm func(int, []syntax.Pattern, loanSlot)) {
	if !c.typed(e) {
		return
	}
	depth := len(c.sliceTemps)
	v := c.expr(e, false)
	if full {
		c.endSliceTemps(depth, bodySpan(e))
	}
	entry := c.tails
	key := matchKey(c.info, e)
	var joined []int
	chosen := false
	for i := 0; i < count; i++ {
		pats := patterns(i)
		if key != "" {
			selected := slices.IndexFunc(pats, func(pat syntax.Pattern) bool { return matchPatternKey(pat, key) })
			if selected < 0 || chosen {
				c.unselectedArm(entry, func() { arm(i, pats, v) })
				continue
			}
			chosen = true
			pats = pats[selected : selected+1]
		}
		c.tails = entry
		arm(i, pats, v)
		joined = append(joined, c.tails...)
	}
	c.tails = joined
}

// G10, S16, I2: an arm that a constant condition or subject does not
// select is checked as ordinary code from the entry, but neither its end
// nor a break or continue it takes out of an enclosing loop reaches any
// code after it.
func (c *loanWalk) unselectedArm(entry []int, body func()) {
	tails := c.tails
	if c.loop != nil {
		c.loop.unselected++
		defer func(loop *loanLoop) { loop.unselected-- }(c.loop)
	}
	c.tails = entry
	body()
	c.tails = tails
}

// F1, O12, Y14: project each alternative's payload on its own edge, then
// check the shared body with the joined loan origins of the same bindings.
func (c *loanWalk) arm(pats []syntax.Pattern, subject loanSlot, at source.Span, body func()) {
	depth := len(c.locals)
	if pat, ok := pats[0].(*syntax.VariantPat); ok {
		for _, id := range pat.Bindings {
			if obj, ok := c.info.Defs[id].(*Local); ok && obj.Type != nil && obj.Type != invalid {
				c.locals = append(c.locals, obj)
			}
		}
	}
	if len(c.locals) != depth {
		entry := c.tails
		var joined []int
		for _, pattern := range pats {
			c.tails = entry
			if pat, ok := pattern.(*syntax.VariantPat); ok {
				c.armBindings(pat, subject)
			}
			joined = append(joined, c.tails...)
		}
		c.tails = joined
	}
	body()
	c.dropLocals(depth, loanEnd(at))
	c.locals = c.locals[:depth]
}

func (c *loanWalk) armBindings(pat *syntax.VariantPat, subject loanSlot) {
	name := pat.Head.Segs[len(pat.Head.Segs)-1].Name
	for j, id := range pat.Bindings {
		obj, ok := c.info.Defs[id].(*Local)
		if !ok || obj.Type == nil || obj.Type == invalid {
			continue
		}
		key := loanPayloadKey(name, j, len(pat.Bindings))
		c.define(c.objectSlot(obj), id.Sp, []loanSlot{subject}, func(in loanState) loanRefs {
			refs := loanProject(in[subject], key)
			if !bodyCopies(obj.Type) {
				for ref := range loanPlace(in[subject]) {
					ref.kind, ref.inlinePayload = loanBinder, obj
					refs[ref] = struct{}{}
				}
				ownedPath(refs, in[subject], obj)
			}
			return refs
		})
	}
}

// S14: keep the traversal loan through each next-element access and
// every loop exit. Break leaves the loop and continue re-enters through
// the same head. A range evaluates its integer bounds once, left to
// right, and lends nothing.
func (c *loanWalk) forStmt(s *syntax.ForStmt) {
	owner := ownershipChecker{info: c.info, excluded: c.excluded}
	mixed := s.End == nil && owner.placeOrOwned(ungroupOwnership(s.Iter)) != nil
	ranged := s.End != nil && c.typed(s.Iter) && c.typed(s.End)
	if s.End == nil && !iterable(c.info.Types[s.Iter]) || s.End != nil && !ranged {
		return
	}
	var iter loanSlot
	fullDepth := len(c.sliceTemps)
	at := bodySpan(s.Iter)
	switch c.info.Types[s.Iter].(type) {
	case *types.Slice, *types.Array:
		// S14, O36: traverse the selected storage directly. A temporary
		// array does not borrow any existing place.
		iter = c.slot()
		if c.traversalSources == nil {
			c.traversalSources = make(map[loanSlot]source.Span)
		}
		c.traversalSources[iter] = at
		c.wholeSequence(s.Iter, at, iter, loanTraversal, false)
	default:
		iter = c.expr(s.Iter, false)
	}
	uses := []loanSlot{iter}
	if ranged {
		uses = append(uses, c.expr(s.End, false))
		c.endSliceTemps(fullDepth, bodySpan(s.End))
	}
	head := c.emit(loanEvent{at: at, uses: uses})
	if head < 0 {
		c.sliceTemps = c.sliceTemps[:fullDepth]
		return
	}
	outer, depth, tasks := c.loop, len(c.locals), len(c.tasks)
	if !ranged {
		// S14: the shared loan is held through loop exit, so it is used
		// by every event of the body, whichever exit the body takes.
		c.tasks = append(c.tasks, iter)
	}
	loop := &loanLoop{head: head, depth: depth, taskDepth: len(c.tasks)}
	c.loop = loop
	if obj, ok := c.info.Defs[s.Binding].(*Local); ok && obj.Type != nil && obj.Type != invalid {
		c.locals = append(c.locals, obj)
		c.define(c.objectSlot(obj), s.Binding.Sp, []loanSlot{iter}, func(in loanState) loanRefs {
			if ranged {
				return make(loanRefs)
			}
			refs := loanViewElement(in[iter], "*", obj.Type)
			if !bodyCopies(obj.Type) {
				maps.Copy(refs, loanRetag(loanBacking(in[iter]), loanBinder))
				if mixed {
					// T154: an element of the owned path's array ends with
					// the loop variable, never with the place of another path.
					refs[loanRef{root: obj, kind: loanStorage}] = struct{}{}
				}
			}
			return refs
		})
	}
	c.block(s.Body)
	c.dropLocals(depth, loanEnd(s.Body.Sp))
	for _, tail := range c.tails {
		c.edge(tail, head)
	}
	c.locals = c.locals[:depth]
	c.tasks = c.tasks[:tasks]
	c.tails = append([]int{head}, loop.breaks...)
	c.loop = outer
	// S14: the traversed source's storage is held through the loop.
	c.endSliceTemps(fullDepth, s.Sp)
}

// S13, S15: the head precedes the condition, so continue and the back
// edge evaluate it again; the loop leaves where it is false or at a break.
func (c *loanWalk) whileStmt(s *syntax.WhileStmt) {
	if t := c.info.Types[s.Cond]; t != bodyBool && t != bodyNever {
		return
	}
	head := c.emit(loanEvent{at: bodySpan(s.Cond)})
	if head < 0 {
		return
	}
	outer := c.loop
	loop := &loanLoop{head: head, depth: len(c.locals), taskDepth: len(c.tasks)}
	c.loop = loop
	c.fullExpr(s.Cond)
	exit := c.tails
	if value, known := knownBool(c.info, s.Cond); known && !value {
		// G9, G10, S16: the body is checked as unselected code and
		// reaches neither the head nor the exit.
		c.unselectedArm(c.tails, func() { c.block(s.Body) })
		c.tails = nil
	} else {
		if known {
			exit = nil
		}
		c.block(s.Body)
	}
	for _, tail := range c.tails {
		c.edge(tail, head)
	}
	c.tails = append(exit, loop.breaks...)
	c.loop = outer
}

func (c *loanWalk) loopExit(at source.Span, repeat bool) {
	if c.loop != nil {
		c.finishTasks(c.loop.taskDepth, at)
		c.dropLocals(c.loop.depth, at)
		if c.loop.unselected > 0 {
			// G10, S16: an unselected arm reaches no loop edge.
		} else if repeat {
			for _, tail := range c.tails {
				c.edge(tail, c.loop.head)
			}
		} else {
			c.loop.breaks = append(c.loop.breaks, c.tails...)
		}
	}
	c.tails = nil
}

func (c *loanWalk) object(e syntax.Expr) Object {
	if path := bodyPath(e); path != nil {
		return c.info.Uses[path.Segs[len(path.Segs)-1]]
	}
	return nil
}

func loanTypedRefs(t types.Type, root any) loanRefs {
	return loanTypeRefs(t, root, make(map[*types.TypeName]bool))
}

func loanTypeRefs(t types.Type, root any, active map[*types.TypeName]bool) loanRefs {
	switch t := t.(type) {
	case *types.View:
		return loanRefs{{root: root, kind: loanView}: {}}
	case *types.Array:
		if t.Len == 0 {
			return nil
		}
		return loanWrap(loanTypeRefs(t.Elem, root, active), (loanIndices{end: t.Len}).part())
	case *types.Slice:
		// O19 (T142): an element of a borrowed slice derives from the
		// caller's storage, as an element of an array parameter does;
		// its length is unknown, so the component is any element.
		return loanWrap(loanTypeRefs(t.Elem, root, active), "*")
	case *types.Option:
		return loanWrap(loanTypeRefs(t.Elem, root, active), "Some")
	case *types.Result:
		out := loanWrap(loanTypeRefs(t.Ok, root, active), "Ok")
		maps.Copy(out, loanWrap(loanTypeRefs(t.Err, root, active), "Err"))
		return out
	case *types.Named:
		out := make(loanRefs)
		if !active[t.Obj] {
			active[t.Obj] = true
			for _, v := range t.Obj.Variants {
				for j, p := range v.Payloads {
					maps.Copy(out, loanWrap(loanTypeRefs(p, root, active), loanPayloadKey(v.Name, j, len(v.Payloads))))
				}
			}
			for _, f := range t.Obj.Fields {
				maps.Copy(out, loanWrap(loanTypeRefs(f.Type, root, active), f.Name))
			}
			delete(active, t.Obj)
		}
		return out
	default:
		return nil
	}
}

func loanRetag(refs loanRefs, kind loanKind) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		out[loanRef{root: ref.root, kind: kind, field: ref.field, inlinePayload: ref.inlinePayload}] = struct{}{}
	}
	return out
}

// ownedPath gives a binding of a payload or element its own storage as a
// root when the value it is part of may be a temporary on some path, as
// for a mixed conditional's owned arm. A view of it then ends with the
// binding, as for a fresh subject or source, never with a place it may
// stand for on another path (O13, O21, O36, O37; T154, R14 1).
func ownedPath(refs, value loanRefs, binding *Local) {
	if _, temporary := value[loanRef{kind: loanTemporary}]; temporary && len(loanPlace(value)) != 0 {
		refs[loanRef{root: binding, kind: loanStorage}] = struct{}{}
	}
}
