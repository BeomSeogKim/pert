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
				c := analyzeOwnership(prog, target, fn)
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
	shadowed            int // S16: depth of known-shadowed arms inside this loop
	rangeBinding        *Local
	taskDepth           int
	breaks, continues   ownershipState
	breakAt, continueAt source.Span
	ownerDepth          int
}

type ownershipChecker struct {
	info *Info
	// partWork counts the part entries the analysis reads and writes; it
	// follows the parts a program names, never an array's length (T146).
	partWork int
	// mixedOK holds the conditionals, including their nested value arms,
	// read where a cleanup edge is known (O36, O37).
	mixedOK, mixedInner map[syntax.Expr]bool
	// ranges are the enclosing integer-range loops (E32).
	ranges []*rangeLoop
	// matched is the match subject being evaluated; projectedAway maps
	// the base of a matched projection to it (tempResult, T161).
	matched       syntax.Expr
	projectedAway map[syntax.Expr]syntax.Expr
	// fullTemps are the temporaries with cleanup that a projection read in
	// place; each ends with its full expression (O37, E4).
	fullTemps []syntax.Expr
	// fullCond is the statement condition or subject whose evaluation ends
	// a full expression (endFull).
	fullCond syntax.Expr
	// conditional counts the conditional arms and operands of the current
	// full expression being walked; a temporary there may not exist on
	// every path, so its full-expression end is guarded (endFull).
	conditional  int
	owners       []cleanupOwner
	cleanup      CleanupPlan
	state        ownershipState
	borrowed     map[Object]bool
	arguments    []ownershipTemporary                // I1, I5: evaluated temporaries awaiting their enclosing operation
	movedResults map[*syntax.MoveExpr]argumentResult // E4: an evaluated move transfers the source's obligation
	abandoned    map[syntax.Expr]bool                // I5, O37: an evaluated temporary already reported at cleanup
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
	depth := len(c.owners)
	defer func() { c.owners = c.owners[:depth] }()
	for _, s := range b.Stmts {
		if c.state == nil {
			return
		}
		c.stmt(s)
	}
	c.releaseOwners(b, scopeEnd(b.Sp), depth)
	for _, s := range b.Stmts {
		if let, ok := s.(*syntax.LetStmt); ok {
			delete(c.state, c.info.Defs[let.Name])
		}
	}
}

func (c *ownershipChecker) stmt(s syntax.Stmt) {
	saved := c.conditional
	c.conditional = 0 // a statement starts its own full expressions
	defer func() { c.conditional = saved }()
	switch s := s.(type) {
	case *syntax.Block:
		c.block(s)
	case *syntax.LetStmt:
		depth := len(c.fullTemps)
		c.expr(s.Value, ownershipTake)
		if c.state != nil {
			c.bind(s.Name, false)
			c.setResult(c.info.Defs[s.Name], c.argumentResult(s.Value))
			c.initResultParts(c.info.Defs[s.Name], s.Value)
			c.addOwner(s.Name, c.info.Types[s.Value])
		}
		c.endFull(s, depth)
	case *syntax.AssignStmt:
		depth := len(c.fullTemps)
		c.assign(s)
		c.endFull(s, depth)
	case *syntax.SplitStmt:
		c.split(s)
	case *syntax.SpawnStmt:
		c.spawn(s)
	case *syntax.ReturnStmt:
		depth := len(c.fullTemps)
		c.expr(s.Value, ownershipTake)
		c.releaseExit(s, s.Sp, 0)
		c.fullTemps = c.fullTemps[:depth]
		c.finishTasks(0, s.Sp)
		c.state = nil
	case *syntax.DiscardStmt:
		depth := len(c.fullTemps)
		c.allowMixed(s.Value)
		c.expr(s.Value, ownershipRead)
		if t := c.info.Types[s.Value]; c.state != nil && (HasCleanup(t) || ownsResult(t)) {
			_, result := t.(*types.Result)
			if result {
				// S28, E4, E5, E31, D6: Bodies reported this discard.
				// For error recovery, remove only this place's obligation
				// so its owner does not report it again at exit.
				if root, levels, ok := c.fieldPart(s.Value); ok {
					c.updateResultPart(root, levels, noArgumentResult)
				}
			}
			c.endValue(s, s.Value, s.Sp, !result)
		}
		c.endFull(s, depth)
	case *syntax.ExprStmt:
		depth := len(c.fullTemps)
		c.expr(s.X, ownershipRead)
		c.endFull(s, depth)
	case *syntax.IfStmt:
		c.fullCond = s.Cond
		c.branch(s.Cond, s.Then.Sp, cleanupElseSpan(s), func() {
			if !c.armExcluded(s.Then) {
				c.block(s.Then)
			}
		}, func() {
			if s.Else == nil && !c.armExcluded(implicitElse{s}) || s.Else != nil && !c.armExcluded(s.Else) {
				c.stmt(s.Else)
			}
		})
	case *syntax.MatchStmt:
		c.fullCond = s.Subject
		c.match(s.Subject, len(s.Arms), func(i int, borrowed bool) source.Span {
			arm := s.Arms[i]
			if !c.armExcluded(arm) {
				shadowed := matchShadowed(matchKey(c.info, s.Subject), i, func(j int) []syntax.Pattern { return s.Arms[j].Pats })
				c.shadowArm(shadowed, func() {
					c.matchArm(s.Subject, arm.Pats, borrowed, arm.Sp, func() { c.block(arm.Body) })
				})
			}
			return arm.Sp
		})
	case *syntax.ForStmt:
		iter := c.info.Types[s.Iter]
		if s.End == nil && (iterable(iter) || iter == bodyNever) || s.End != nil && c.typed(s.Iter) && c.typed(s.End) {
			c.forStmt(s)
		}
	case *syntax.WhileStmt:
		if c.typed(s.Cond) {
			c.whileStmt(s)
		}
	case *syntax.BreakStmt:
		c.transfer(s, s.Sp, true)
	case *syntax.ContinueStmt:
		c.transfer(s, s.Sp, false)
	}
}

// S15: a loop exit carries the current state to the loop's join.
func (c *ownershipChecker) transfer(node any, span source.Span, isBreak bool) {
	if c.loop != nil {
		c.releaseExit(node, span, c.loop.ownerDepth)
		c.finishTasks(c.loop.taskDepth, span)
		if c.loop.shadowed > 0 {
			// S16: an arm no value selects never reaches the loop exit.
		} else if isBreak {
			c.loop.breaks = c.join(span, c.loop.breakAt, span, c.loop.breaks, c.state)
			c.loop.breakAt = span
		} else {
			c.loop.continues = c.join(span, c.loop.continueAt, span, c.loop.continues, c.state)
			c.loop.continueAt = span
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
	c.noteStore(c.rootObject(target), s) // E32 (T162): every store, whole or part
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
			c.replace(s)
			return
		}
		obj, ok := c.placeObject(target).(*Local)
		if !ok || !obj.Var {
			return
		}
		c.expr(s.Value, ownershipTake)
		if c.state != nil {
			if c.state[obj].flags&ownershipInitialized != 0 {
				c.replace(s)
			}
			c.state[obj] = ownershipStatus{flags: ownershipInitialized}
			c.setResult(obj, c.argumentResult(s.Value))
			c.initResultParts(obj, s.Value)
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
		if !c.readObject(c.rootObject(target), bodySpan(target)) {
			return
		}
		c.replace(s)
		if c.updateRangeStore(s) {
			return
		}
		if s.Op == "=" && (c.storeResultPart(target, s.Value) || c.storeDynamicPart(target, s.Value)) {
			return
		}
		if ownershipContains(c.info.Types[target], ownershipResultType, make(map[*types.TypeName]bool)) {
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
func (c *ownershipChecker) branch(cond syntax.Expr, thenAt, elseAt source.Span, then, otherwise func()) {
	t := c.info.Types[cond]
	if t != bodyBool && t != bodyNever {
		return
	}
	depth := len(c.fullTemps)
	c.expr(cond, ownershipRead)
	if cond == c.fullCond {
		c.endFull(cond, depth) // O37: a statement condition is a full expression
	}
	if c.state == nil {
		return
	}
	c.conditional++
	defer func() { c.conditional-- }()
	depth = len(c.fullTemps)
	if value, known := knownBool(c.info, cond); known {
		entry := maps.Clone(c.state)
		selected, unselected := then, otherwise
		if !value {
			selected, unselected = otherwise, then
		}
		selected()
		live := c.state
		temps := c.takeBranchTemps(depth, nil)
		c.state = entry
		c.shadowArm(true, unselected)
		c.fullTemps = append(c.fullTemps, temps...)
		c.state = live
		return
	}
	otherEntry := maps.Clone(c.state)
	then()
	first := c.state
	temps := c.takeBranchTemps(depth, nil)
	c.state = otherEntry
	otherwise()
	temps = c.takeBranchTemps(depth, temps)
	c.fullTemps = append(c.fullTemps, temps...)
	c.state = c.join(bodySpan(cond), thenAt, elseAt, first, c.state)
}

// I2, E4: only continuing arms contribute their evaluated temporaries
// to the join, and an exit in one arm cannot abandon a sibling's owner.
func (c *ownershipChecker) takeBranchTemps(depth int, continuing []syntax.Expr) []syntax.Expr {
	if c.state != nil {
		continuing = append(continuing, c.fullTemps[depth:]...)
	}
	c.fullTemps = c.fullTemps[:depth]
	return continuing
}

func cleanupElseSpan(s *syntax.IfStmt) source.Span {
	switch other := s.Else.(type) {
	case *syntax.IfStmt:
		return other.Sp
	case *syntax.Block:
		return other.Sp
	default:
		return bodySpan(s.Cond)
	}
}

// knownBool is the value of a Boolean that selects under I2 and G30: a
// literal, or a value that constant evaluation established in Bodies.
func knownBool(info *Info, e syntax.Expr) (value, known bool) {
	return info.KnownBool(e)
}

// KnownBool reports the checked selection under I2 and G30.
func (info *Info) KnownBool(e syntax.Expr) (value, known bool) {
	if value, known := ownershipBool(e); known {
		return value, true
	}
	value, known = info.ConstantBools[ungroupOwnership(e)]
	return value, known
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
func (c *ownershipChecker) match(subject syntax.Expr, count int, arm func(int, bool) source.Span) {
	if !c.typed(subject) {
		return
	}
	depth := len(c.fullTemps)
	c.allowMixed(subject) // T153: a mixed subject lives through the arms
	c.matched = ungroupOwnership(subject)
	c.expr(subject, ownershipRead)
	c.matched = nil
	if subject == c.fullCond {
		c.endFull(subject, depth) // O37: a statement subject is a full expression
	}
	mixedDepth := len(c.fullTemps)
	if c.mixed(subject) != nil {
		// O36, F1, O37 (T153): its owned value, which payload bindings
		// borrow, ends after the arms (MatchEnd), or on an exit from one.
		c.fullTemps = append(c.fullTemps, subject)
		if subject == c.fullCond {
			defer func() {
				if c.state != nil {
					c.endFull(MatchEnd{Subject: subject}, mixedDepth)
				} else {
					c.fullTemps = c.fullTemps[:min(mixedDepth, len(c.fullTemps))]
				}
			}()
		}
	}
	c.conditional++
	defer func() { c.conditional-- }()
	base := c.state
	if base == nil {
		return
	}
	borrowed := c.matchBorrows(subject)
	depth = len(c.fullTemps)
	var temps []syntax.Expr
	var joined ownershipState
	var previous source.Span
	for i := 0; i < count; i++ {
		c.state = maps.Clone(base)
		at := arm(i, borrowed)
		temps = c.takeBranchTemps(depth, temps)
		joined = c.join(bodySpan(subject), previous, at, joined, c.state)
		if c.state != nil {
			previous = at
		}
	}
	c.fullTemps = append(c.fullTemps, temps...)
	c.state = joined
}

// S16: a known-shadowed arm is checked as ordinary code, but neither its
// end nor a break or continue it takes out of an enclosing loop reaches a
// join.
func (c *ownershipChecker) shadowArm(shadowed bool, check func()) {
	if !shadowed {
		check()
		return
	}
	loop := c.loop
	if loop != nil {
		loop.shadowed++
	}
	depth := len(c.fullTemps)
	check()
	// G30, E4: check temporaries made inside the unselected code, even
	// when the selected path cannot finish the enclosing full expression.
	depth = min(depth, len(c.fullTemps))
	if c.state != nil {
		for _, temp := range slices.Backward(c.fullTemps[depth:]) {
			c.checkFullTempResult(temp, bodySpan(temp))
		}
	}
	c.fullTemps = c.fullTemps[:depth]
	if loop != nil {
		loop.shadowed--
	}
	c.state = nil
}

// S16, G10: for a known subject only the first arm with a matching
// pattern is selected (a final `_` matches only values no earlier arm
// matched). Every other arm is checked as ordinary code, but its
// transfers do not reach the join.
// ArmUnselected reports whether arm i of a match is never selected: its
// subject is a literal, unit or variant key that an earlier arm, or no
// arm up to i, matches (S16, I2). The checker checks such an arm (G30);
// lowering prunes it (C3), as the arm selection proves.
func ArmUnselected(info *Info, subject syntax.Expr, i int, pats func(int) []syntax.Pattern) bool {
	return matchShadowed(matchKey(info, subject), i, pats)
}

func matchShadowed(key string, i int, pats func(int) []syntax.Pattern) bool {
	if key == "" {
		return false
	}
	for j := range i + 1 {
		if slices.ContainsFunc(pats(j), func(p syntax.Pattern) bool { return matchPatternKey(p, key) }) {
			return j < i
		}
	}
	return true
}

func (c *ownershipChecker) matchArm(subject syntax.Expr, pats []syntax.Pattern, borrowed bool, armEnd source.Span, body func()) {
	if borrowed && c.projectsFreshCleanup(subject) {
		// F1, O36 (R12-1): matching a projection of a fresh temporary owns
		// the subject; a non-copy payload binding moves a component out of
		// the temporary, which ends with its full expression.
		if pat, ok := pats[0].(*syntax.VariantPat); ok {
			for _, id := range pat.Bindings {
				if local, ok := c.info.Defs[id].(*Local); ok && local.Type != nil && !bodyCopies(local.Type) {
					c.report("OWN.0004", id.Sp, "cannot move a payload out of a component of a temporary")
				}
			}
		}
	}
	c.dischargeResult(subject, pats)
	if t := c.info.Types[subject]; !borrowed && (len(pats) > 1 || HasCleanup(t) || ownsResult(t)) {
		c.checkIgnoredMatchPayloads(subject, pats)
	}
	depth := len(c.owners)
	defer func() { c.owners = c.owners[:depth] }()
	if !borrowed {
		c.ignoredCleanup(subject, pats)
	}
	// Y14: all alternatives initialize the same local bindings with the
	// same ownership modes, so the body has one ownership entry state.
	pat, bound := pats[0].(*syntax.VariantPat)
	if bound {
		for j, id := range pat.Bindings {
			c.bind(id, borrowed)
			if local, ok := c.info.Defs[id].(*Local); ok {
				c.addOwner(id, local.Type)
			}
			if !borrowed && ownershipContains(c.info.Types[subject], ownershipResultType, make(map[*types.TypeName]bool)) {
				if local, ok := c.info.Defs[id].(*Local); ok && ownershipContains(local.Type, ownershipResultType, make(map[*types.TypeName]bool)) {
					c.setResult(local, c.ignoredPayloadObligation(subject, matchKnownVariant(c.info, subject), local.Type, j))
				}
			}
		}
	}
	body()
	if c.state != nil {
		c.releaseOwners(pats[0], scopeEnd(armEnd), depth)
	}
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
				c.report("RESULT.0001", id.Sp, "an ignored owned payload may contain a pending Result") // E31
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
	fullDepth := len(c.fullTemps)
	if s.End == nil {
		c.allowMixed(s.Iter) // T153: the owned value ends with the loop
	}
	c.expr(s.Iter, ownershipRead)
	if s.End != nil {
		c.expr(s.End, ownershipRead)
		// O22, O37 (R12-2): the bounds are values evaluated once; their
		// temporaries end before the loop.
		c.endFull(s.End, fullDepth)
	}
	entry := c.state
	if entry == nil {
		return
	}
	// S14, O22, O34, E4: a traversed array temporary is an owner of the
	// for statement: break and continue leave it to the statement's end,
	// return and ? release it with the other owners.
	depth := len(c.owners)
	// O36 (T153): a conditional of places is borrowed, and a mixed one's
	// owned value is released on its own path (CleanupPlan.Mixed).
	if t, ok := c.info.Types[s.Iter].(*types.Array); ok && s.End == nil && !IterBorrows(c.info, s.Iter) &&
		t.Len > 0 && (HasCleanup(t) || ownsResult(t)) && !projectedTemporary(c.info, s.Iter) &&
		(!c.matchBorrows(s.Iter) || c.mixed(s.Iter) != nil) {
		c.owners = append(c.owners, cleanupOwner{typ: t, value: s.Iter})
	}
	// O37, S14: a temporary that the traversed projection is part of ends
	// with the for statement, not with the source expression.
	for _, temp := range c.fullTemps[fullDepth:] {
		c.owners = append(c.owners, cleanupOwner{typ: c.info.Types[temp], value: temp})
	}
	c.fullTemps = c.fullTemps[:fullDepth]
	if len(c.owners) > depth {
		defer func() {
			c.releaseOwners(s, scopeEnd(s.Sp), depth)
			c.owners = c.owners[:depth]
		}()
	}

	outer, wasSolving := c.loop, c.solvingLoop
	c.solvingLoop = true
	var ranged *rangeLoop
	if local, ok := c.info.Defs[s.Binding].(*Local); ok && s.End != nil {
		ranged = &rangeLoop{binding: local, stores: make(map[Object]map[any]bool)}
		c.ranges = append(c.ranges, ranged)
		defer func() { c.ranges = c.ranges[:len(c.ranges)-1] }()
	}
	head := entry
	for {
		c.forIteration(s, head, ranged)
		if ranged != nil && ranged.stores != nil {
			entry = c.prepareRangeStores(ranged, entry)
			if len(ranged.arrays) != 0 {
				head = entry // restart with E32's per-iteration element state
				continue
			}
		}
		back := joinOwnership(c.state, c.loop.continues)
		next := joinOwnership(entry, back)
		if maps.Equal(head, next) {
			break
		}
		head = next
	}
	c.solvingLoop = wasSolving
	c.forIteration(s, head, ranged)
	c.checkLoopHead(s.Sp, s.Body.Sp, entry, head)
	c.state = c.join(s.Sp, bodySpan(s.Iter), c.loop.breakAt, head, c.loop.breaks)
	if ranged != nil {
		for _, array := range ranged.arrays {
			delete(c.state, array.key(rangeAlias))
		}
	}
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
	c.checkLoopHead(s.Sp, s.Body.Sp, entry, head)
	c.state = c.join(s.Sp, bodySpan(s.Cond), c.loop.breakAt, exit, c.loop.breaks)
	c.loop = outer
}

// whileIteration runs one iteration from head and returns the state in
// which the condition is false.
func (c *ownershipChecker) whileIteration(s *syntax.WhileStmt, head ownershipState) ownershipState {
	c.loop = &ownershipLoop{taskDepth: len(c.tasks), ownerDepth: len(c.owners)}
	c.state = maps.Clone(head)
	depth := len(c.fullTemps)
	c.expr(s.Cond, ownershipRead)
	c.endFull(s.Cond, depth) // O37: each evaluation of the condition
	exit := maps.Clone(c.state)
	if value, known := knownBool(c.info, s.Cond); known {
		if !value {
			// G9, G10, S16: the body is checked as unselected code.
			c.shadowArm(true, func() { c.block(s.Body) })
			return exit
		}
		exit = nil
	}
	if c.state != nil {
		c.block(s.Body)
	}
	return exit
}

func (c *ownershipChecker) forIteration(s *syntax.ForStmt, head ownershipState, ranged *rangeLoop) {
	c.loop = &ownershipLoop{taskDepth: len(c.tasks), ownerDepth: len(c.owners)}
	c.state = maps.Clone(head)
	if ranged != nil {
		c.loop.rangeBinding = ranged.binding
		for _, array := range ranged.arrays {
			array.set(c.state, rangeOther, c.rangeArrayResult(array))
			array.set(c.state, rangeCurrent, max(array.entry, array.result(head, rangeAlias)))
		}
	}
	c.bind(s.Binding, true)
	c.block(s.Body)
}

// projectsFreshCleanup reports a field or element projection whose root is
// a fresh temporary with cleanup (O36): not a place, so not borrowed.
func (c *ownershipChecker) projectsFreshCleanup(e syntax.Expr) bool {
	projected := false
	for {
		switch x := ungroupOwnership(e).(type) {
		case *syntax.SelectExpr:
			e, projected = x.X, true
			continue
		case *syntax.IndexExpr:
			if x.Index == nil {
				return false
			}
			e, projected = x.X, true
			continue
		}
		return projected && !c.matchBorrows(e) && HasCleanup(c.info.Types[e])
	}
}
