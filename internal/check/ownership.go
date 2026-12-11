package check

import (
	"maps"
	"slices"
	"sort"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Ownership checks moves, initialization and parameter modes of every
// body after Bodies, for the subset Bodies accepts.
func Ownership(prog *Program) []diag.Occurrence { return ownershipFor(prog, "") }

func ownershipFor(prog *Program, target string) []diag.Occurrence {
	var ds []diag.Occurrence
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			start := len(ds)
			for _, decl := range mod.File.Decls {
				fn, ok := decl.(*syntax.FnDecl)
				if !ok || fn.Body == nil {
					continue
				}
				c := ownershipChecker{
					info:         prog.Info,
					state:        make(ownershipState),
					borrowed:     make(map[Object]bool),
					movedResults: make(map[*syntax.MoveExpr]argumentResult),
					excluded:     prog.excludedArms[target].nodes,
				}
				for _, p := range fn.Params {
					obj, ok := c.info.Defs[p.Name].(*Param)
					if ok && obj.Type != nil && obj.Type != invalid {
						c.state[obj] = ownershipStatus{flags: ownershipInitialized}
						c.borrowed[obj] = p.Mode != syntax.NoMode
						if !c.borrowed[obj] {
							c.setResult(obj, receivedResult(obj.Type))
						}
					}
				}
				c.block(fn.Body)
				ds = append(ds, c.diagnostics...)
			}
			local := ds[start:]
			sort.SliceStable(local, func(i, j int) bool {
				return local[i].Span.(diag.Span).Start < local[j].Span.(diag.Span).Start
			})
		}
	}
	return ds
}

type ownershipFlags uint8

const (
	ownershipInitialized ownershipFlags = 1 << iota
	ownershipMoved
	ownershipPendingResult
	ownershipUnknownResult
)

// O6, T30: a nil state is an unreachable edge. The union of the states
// of a binding on reaching edges distinguishes a definite move from a
// read that is initialized only on some paths.
type ownershipStatus struct {
	flags    ownershipFlags
	joinedAt source.Span // H3, Q4: first explicit consumption on a reaching edge
}

type ownershipState map[Object]ownershipStatus

func joinOwnership(a, b ownershipState) ownershipState {
	if a == nil {
		return maps.Clone(b)
	}
	if b == nil {
		return maps.Clone(a)
	}
	joined := make(ownershipState, len(a))
	for obj, state := range a {
		if other, ok := b[obj]; ok {
			state.flags |= other.flags
			if state.joinedAt.File == nil || other.joinedAt.File != nil && other.joinedAt.Start < state.joinedAt.Start {
				state.joinedAt = other.joinedAt
			}
			joined[obj] = state
		}
	}
	return joined
}

type ownershipLoop struct {
	taskDepth         int
	breaks, continues ownershipState
}

type ownershipChecker struct {
	info         *Info
	state        ownershipState
	borrowed     map[Object]bool
	arguments    []ownershipTemporary                // I1, I5: evaluated temporaries awaiting their enclosing operation
	movedResults map[*syntax.MoveExpr]argumentResult // E4: an evaluated move transfers the source's obligation
	loop         *ownershipLoop
	solvingLoop  bool
	diagnostics  []diag.Occurrence
	excluded     map[any]bool // G10: arms excluded from the target's checking
	tasks        []*Local
}

// armExcluded marks the edge into an arm that G10 excludes as unreachable.
func (c *ownershipChecker) armExcluded(arm any) bool {
	if c.excluded[arm] {
		c.state = nil
		return true
	}
	return false
}

func (c *ownershipChecker) report(code string, span source.Span, message string) {
	if !c.solvingLoop {
		c.diagnostics = append(c.diagnostics, diag.At(code, diag.Error, span, message))
	}
}

func (c *ownershipChecker) block(b *syntax.Block) {
	for _, s := range b.Stmts {
		if c.state == nil {
			return
		}
		c.stmt(s)
	}
	for _, s := range b.Stmts {
		if let, ok := s.(*syntax.LetStmt); ok {
			delete(c.state, c.info.Defs[let.Name])
		}
	}
}

func (c *ownershipChecker) stmt(s syntax.Stmt) {
	switch s := s.(type) {
	case *syntax.Block:
		c.block(s)
	case *syntax.LetStmt:
		c.expr(s.Value, ownershipTake)
		if c.state != nil {
			c.bind(s.Name, false)
			c.setResult(c.info.Defs[s.Name], c.argumentResult(s.Value))
		}
	case *syntax.AssignStmt:
		c.assign(s)
	case *syntax.SplitStmt:
		c.split(s)
	case *syntax.SpawnStmt:
		c.spawn(s)
	case *syntax.ReturnStmt:
		c.expr(s.Value, ownershipTake)
		c.finishTasks(0, s.Sp)
		c.state = nil
	case *syntax.DiscardStmt:
		c.expr(s.Value, ownershipRead)
	case *syntax.ExprStmt:
		c.expr(s.X, ownershipRead)
	case *syntax.IfStmt:
		c.branch(s.Cond, func() {
			if !c.armExcluded(s.Then) {
				c.block(s.Then)
			}
		}, func() {
			if s.Else == nil && !c.armExcluded(implicitElse{s}) || s.Else != nil && !c.armExcluded(s.Else) {
				c.stmt(s.Else)
			}
		})
	case *syntax.MatchStmt:
		c.match(s.Subject, len(s.Arms), func(i int, borrowed bool) {
			arm := s.Arms[i]
			if c.armExcluded(arm) {
				return
			}
			c.matchArm(s.Subject, arm.Pats, borrowed, func() { c.block(arm.Body) })
		})
	case *syntax.ForStmt:
		iter := c.info.Types[s.Iter]
		_, view := iter.(*types.View)
		if s.End == nil && (view || iter == bodyNever) || s.End != nil && c.typed(s.Iter) && c.typed(s.End) {
			c.forStmt(s)
		}
	case *syntax.WhileStmt:
		if c.typed(s.Cond) {
			c.whileStmt(s)
		}
	case *syntax.BreakStmt:
		c.transfer(true, s.Sp)
	case *syntax.ContinueStmt:
		c.transfer(false, s.Sp)
	}
}

// S15: a loop exit carries the current state to the loop's join.
func (c *ownershipChecker) transfer(isBreak bool, at source.Span) {
	if c.loop != nil {
		c.finishTasks(c.loop.taskDepth, at)
		if isBreak {
			c.loop.breaks = joinOwnership(c.loop.breaks, c.state)
		} else {
			c.loop.continues = joinOwnership(c.loop.continues, c.state)
		}
	}
	c.state = nil
}

// I3, I4, O6: identifying the destination does not read its value, except
// that a compound assignment reads the old value before the right-hand
// side, and a field is replaced only inside an initialized aggregate.
// Only an assignment to a whole var reinitializes it. O35, Y23: the
// destination is mutable storage.
func (c *ownershipChecker) assign(s *syntax.AssignStmt) {
	if !c.typed(s.Target) || !c.typed(s.Value) {
		return
	}
	target := ungroupOwnership(s.Target)
	if c.state != nil && !c.mutable(target) {
		c.report("LOAN.0002", bodySpan(target), "an assignment requires mutable storage")
		c.expr(s.Value, ownershipTake)
		return
	}
	if _, whole := target.(*syntax.PathExpr); whole && s.Op == "=" {
		if param, ok := c.placeObject(target).(*Param); ok && param.Mode == syntax.Write {
			// O8, O35: the caller's storage stays initialized; the
			// replacement is installed in it.
			c.expr(s.Value, ownershipTake)
			return
		}
		obj, ok := c.placeObject(target).(*Local)
		if !ok || !obj.Var {
			return
		}
		c.expr(s.Value, ownershipTake)
		if c.state != nil {
			c.state[obj] = ownershipStatus{flags: ownershipInitialized}
			c.setResult(obj, c.argumentResult(s.Value))
		}
		return
	}
	if !c.readPlace(target) {
		c.expr(s.Value, ownershipTake)
		return
	}
	c.expr(s.Value, ownershipTake)
	if c.state != nil {
		// I6: the right-hand side cannot invalidate the destination.
		if c.readPlace(target) && ownershipContains(c.info.Types[target], ownershipResultType, make(map[*types.TypeName]bool)) {
			if root := c.rootObject(target); !c.borrowed[root] {
				c.setResult(root, unknownArgumentResult)
			}
		}
	}
}

func (c *ownershipChecker) bind(id *syntax.Ident, borrowed bool) {
	if local, ok := c.info.Defs[id].(*Local); ok && local.Type != nil && local.Type != invalid {
		c.state[local] = ownershipStatus{flags: ownershipInitialized}
		c.borrowed[local] = borrowed && !bodyCopies(local.Type)
	}
}

// I2: only the selected path runs. For an unknown condition, keep the
// states from the arms that can fall through.
func (c *ownershipChecker) branch(cond syntax.Expr, then, otherwise func()) {
	t := c.info.Types[cond]
	if t != bodyBool && t != bodyNever {
		return
	}
	c.expr(cond, ownershipRead)
	if c.state == nil {
		return
	}
	if value, known := ownershipBool(cond); known {
		if value {
			then()
		} else {
			otherwise()
		}
		return
	}
	otherEntry := maps.Clone(c.state)
	then()
	first := c.state
	c.state = otherEntry
	otherwise()
	c.state = joinOwnership(first, c.state)
}

func ownershipBool(e syntax.Expr) (value, known bool) {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.Lit:
		if e.Kind == "bool" {
			return e.Text == "true", true
		}
	case *syntax.UnaryExpr:
		if e.Op == "!" {
			value, known := ownershipBool(e.X)
			return !value, known
		}
	}
	return false, false
}

// F1: match inspects a named place and transfers a temporary or the
// result of an explicit move. A non-copy payload of inspected storage
// is a shared loan.
func (c *ownershipChecker) match(subject syntax.Expr, count int, arm func(int, bool)) {
	if !c.typed(subject) {
		return
	}
	c.expr(subject, ownershipRead)
	base := c.state
	if base == nil {
		return
	}
	borrowed := c.matchBorrows(subject)
	var joined ownershipState
	for i := 0; i < count; i++ {
		c.state = maps.Clone(base)
		arm(i, borrowed)
		joined = joinOwnership(joined, c.state)
	}
	c.state = joined
}

func (c *ownershipChecker) matchArm(subject syntax.Expr, pats []syntax.Pattern, borrowed bool, body func()) {
	if key := matchKey(c.info, subject); key != "" && !slices.ContainsFunc(pats, func(pat syntax.Pattern) bool { return matchPatternKey(pat, key) }) {
		c.state = nil
		return
	}
	c.dischargeResult(subject, pats)
	if len(pats) > 1 && !borrowed {
		c.checkIgnoredMatchPayloads(subject, pats)
	}
	// Y14: all alternatives initialize the same local bindings with the
	// same ownership modes, so the body has one ownership entry state.
	pat, bound := pats[0].(*syntax.VariantPat)
	if bound {
		for j, id := range pat.Bindings {
			c.bind(id, borrowed)
			if !borrowed && ownershipContains(c.info.Types[subject], ownershipResultType, make(map[*types.TypeName]bool)) {
				if local, ok := c.info.Defs[id].(*Local); ok && ownershipContains(local.Type, ownershipResultType, make(map[*types.TypeName]bool)) {
					c.setResult(local, c.ignoredPayloadObligation(subject, matchKnownVariant(c.info, subject), local.Type, j))
				}
			}
		}
	}
	body()
	if bound {
		for _, id := range pat.Bindings {
			delete(c.state, c.info.Defs[id])
		}
	}
}

// E5, F1, F12: ignoring a transferred payload cannot discharge even one
// pending Result inside it. A borrowed payload stays with its owner.
func (c *ownershipChecker) checkIgnoredMatchPayloads(subject syntax.Expr, pats []syntax.Pattern) {
	selected := matchKnownVariant(c.info, subject)
	for _, pattern := range pats {
		pat, ok := pattern.(*syntax.VariantPat)
		if !ok {
			continue
		}
		v, ok := c.info.Uses[pat.Head.Segs[len(pat.Head.Segs)-1]].(*VariantObj)
		if !ok || len(pat.Bindings) != variantArity(v) || (selected != nil && selected.Variant != v.Variant) {
			continue
		}
		payload, same := variantPayload(v, c.info.Types[subject])
		if !same {
			continue
		}
		for j, id := range pat.Bindings {
			if id.Name != "_" {
				continue
			}
			if !genericVariant(v) {
				payload = v.Variant.Payloads[j] // F4: the payload at this position
			}
			if !ownershipContains(payload, ownershipResultType, make(map[*types.TypeName]bool)) {
				continue
			}
			switch c.ignoredPayloadObligation(subject, selected, payload, j) {
			case pendingArgumentResult:
				c.report("RESULT.0001", id.Sp, "an ignored owned payload contains a pending Result")
			case unknownArgumentResult:
				c.report(UnsupportedCode, id.Sp, "discarding an owned payload with unresolved Result obligations not supported in stage 0")
			}
		}
	}
}

// E4, E30: a freshly constructed payload exposes its obligations directly.
// Moving a local can transfer a Result already matched by a previous owner.
func (c *ownershipChecker) ignoredPayloadObligation(subject syntax.Expr, selected *VariantObj, payload types.Type, position int) argumentResult {
	switch e := ungroupOwnership(subject).(type) {
	case *syntax.CallExpr:
		if selected != nil && position < len(e.Args) {
			return c.argumentResult(e.Args[position].X)
		}
		if alwaysContainsResult(payload, make(map[*types.TypeName]bool)) {
			return pendingArgumentResult
		}
	case *syntax.MoveExpr:
		if _, ok := c.placeObject(e.Place).(*Param); ok && alwaysContainsResult(payload, make(map[*types.TypeName]bool)) {
			return pendingArgumentResult
		}
	}
	return unknownArgumentResult
}

// E4: the type alone proves the presence of a Result in a required field,
// a nonempty array element, or an enum whose every variant contains one.
func alwaysContainsResult(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Result:
		return true
	case *types.Array:
		return t.Len != 0 && alwaysContainsResult(t.Elem, active)
	case *types.Named:
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, field := range t.Obj.Fields {
			if alwaysContainsResult(field.Type, active) {
				return true
			}
		}
		for _, variant := range t.Obj.Variants {
			if !slices.ContainsFunc(variant.Payloads, func(p types.Type) bool { return alwaysContainsResult(p, active) }) {
				return false
			}
		}
		return len(t.Obj.Variants) != 0
	}
	return false
}

// S14, O6: the source, or the two range bounds left to right, is
// evaluated once. Fall-through and continue feed the next iteration, while
// break joins the exhausted and empty paths. Issue diagnostics only after
// the loop head reaches its fixed point.
func (c *ownershipChecker) forStmt(s *syntax.ForStmt) {
	c.expr(s.Iter, ownershipRead)
	if s.End != nil {
		c.expr(s.End, ownershipRead)
	}
	entry := c.state
	if entry == nil {
		return
	}

	outer, wasSolving := c.loop, c.solvingLoop
	head := entry
	c.solvingLoop = true
	for {
		c.forIteration(s, head)
		back := joinOwnership(c.state, c.loop.continues)
		next := joinOwnership(entry, back)
		if maps.Equal(head, next) {
			break
		}
		head = next
	}
	c.solvingLoop = wasSolving
	c.forIteration(s, head)
	c.state = joinOwnership(head, c.loop.breaks)
	c.loop = outer
}

// S13, O6: the condition is evaluated before every iteration, and the
// loop ends when it is false or at a break.
func (c *ownershipChecker) whileStmt(s *syntax.WhileStmt) {
	entry := c.state
	if entry == nil {
		return
	}
	outer, wasSolving := c.loop, c.solvingLoop
	head := entry
	c.solvingLoop = true
	for {
		c.whileIteration(s, head)
		back := joinOwnership(c.state, c.loop.continues)
		next := joinOwnership(entry, back)
		if maps.Equal(head, next) {
			break
		}
		head = next
	}
	c.solvingLoop = wasSolving
	exit := c.whileIteration(s, head)
	c.state = joinOwnership(exit, c.loop.breaks)
	c.loop = outer
}

// whileIteration runs one iteration from head and returns the state in
// which the condition is false.
func (c *ownershipChecker) whileIteration(s *syntax.WhileStmt, head ownershipState) ownershipState {
	c.loop = &ownershipLoop{taskDepth: len(c.tasks)}
	c.state = maps.Clone(head)
	c.expr(s.Cond, ownershipRead)
	exit := maps.Clone(c.state)
	if value, known := ownershipBool(s.Cond); known && value {
		exit = nil
	}
	if c.state != nil {
		c.block(s.Body)
	}
	return exit
}

func (c *ownershipChecker) forIteration(s *syntax.ForStmt, head ownershipState) {
	c.loop = &ownershipLoop{taskDepth: len(c.tasks)}
	c.state = maps.Clone(head)
	c.bind(s.Binding, true)
	c.block(s.Body)
}
