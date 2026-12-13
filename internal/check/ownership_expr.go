package check

import (
	"maps"
	"slices"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

type ownershipUse uint8

const (
	ownershipRead ownershipUse = iota
	ownershipTake
	ownershipMove
)

func (c *ownershipChecker) typed(e syntax.Expr) bool {
	t := c.info.Types[e]
	return t != nil && t != invalid
}

// D6: a match expression whose arms fail to type has no type of its own,
// but its subject is still evaluated, so a move in it still happens and
// the moved owner is not abandoned at the exit.
func (c *ownershipChecker) typedSubject(e syntax.Expr) bool {
	m, ok := ungroupOwnership(e).(*syntax.MatchExpr)
	return ok && c.typed(m.Subject)
}

// I1, I2, O36: visit operands in evaluation order and apply the use of a
// conditional value to each value-producing arm.
func (c *ownershipChecker) expr(e syntax.Expr, use ownershipUse) {
	if c.state == nil || !c.typed(e) && !c.typedSubject(e) {
		c.rejectedBorrow(e)
		if call, ok := e.(*syntax.CallExpr); ok && c.state != nil {
			for _, a := range call.Args {
				c.rejectedBorrow(a.X)
			}
			if local := calledTask(c.info, call); local != nil {
				// H3, D6, Q2 (T161): a rejected drop or join (THREAD.0002)
				// still consumes the handle, so the exit does not report
				// the same premise again.
				c.joinTask(local, call.Sp)
			}
		}
		return
	}
	switch e := e.(type) {
	case *syntax.ParenExpr:
		c.expr(e.X, use)
	case *syntax.PathExpr, *syntax.IndexExpr, *syntax.SelectExpr:
		c.place(e, use)
	case *syntax.MoveExpr:
		c.movedResults[e] = resultFromState(c.state[c.placeObject(e.Place)])
		c.expr(e.Place, ownershipMove)
	case *syntax.TryExpr:
		c.tryExpr(e)
	case *syntax.UnaryExpr:
		c.expr(e.X, ownershipRead)
	case *syntax.BinaryExpr:
		c.binary(e)
	case *syntax.ArrayExpr:
		// The repeat length is a required constant (T9).
		depth := len(c.arguments)
		for _, elem := range e.Elems {
			c.expr(elem, ownershipTake)
			c.holdTemporary(elem)
		}
		c.arguments = c.arguments[:depth]
	case *syntax.CallExpr:
		if local := calledTask(c.info, e); local != nil {
			c.joinTask(local, e.Sp)
			break
		}
		// T18, I1: field initializers take their values in written order.
		depth := len(c.arguments)
		for _, init := range e.Fields {
			c.expr(init.Value, ownershipTake)
			c.holdTemporary(init.Value)
		}
		c.expr(e.Fun, ownershipRead)
		if fn, ok := c.info.Types[e.Fun].(*types.Func); ok {
			for i, p := range fn.Params {
				if p.Mode == syntax.Read && !e.Args[i].Write {
					c.allowMixed(e.Args[i].X) // T142: it ends at call return
				}
				c.argument(e.Args[i], p.Mode)
			}
		}
		if c.state != nil && c.info.Types[e] != bodyNever {
			if p, ok := ungroupOwnership(e.Fun).(*syntax.PathExpr); ok {
				if fn, ok := c.info.Uses[p.Path.Segs[len(p.Path.Segs)-1]].(*Builtin); ok && fn.Name() == "drop" {
					arg := e.Args[0].X
					c.checkCleanupResult(c.argumentResult(arg), e.Sp)
					if HasCleanup(c.info.Types[arg]) {
						c.recordCleanup(e, Cleanup{Span: e.Sp, Type: c.info.Types[arg], Value: arg, Explicit: true})
					}
				}
			}
			if fn, ok := c.info.Types[e.Fun].(*types.Func); ok {
				for i := len(fn.Params) - 1; i >= 0; i-- {
					if fn.Params[i].Mode == syntax.Read {
						// O37: a temporary lent to a read parameter ends at
						// call return.
						c.endValue(e, e.Args[i].X, e.Sp, true)
					}
				}
			}
		}
		c.arguments = c.arguments[:depth]
	case *syntax.TypedCallExpr:
		// K3: Bodies records the result but no callee type for these calls.
		depth := len(c.arguments)
		for i, arg := range e.Args {
			c.argument(arg, typedIntrinsicMode(e.Head.Name, i))
		}
		c.arguments = c.arguments[:depth]
	case *syntax.IfExpr:
		if use == ownershipRead {
			c.checkCleanupArms(e, e.Sp)
		}
		c.branch(e.Cond, bodySpan(e.Then), bodySpan(e.Else), func() {
			if !c.armExcluded(e.Then) {
				c.expr(e.Then, use)
			}
		}, func() {
			if e.Else == nil || !c.armExcluded(e.Else) {
				c.expr(e.Else, use)
			}
		})
	case *syntax.MatchExpr:
		if use == ownershipRead && HasCleanup(c.info.Types[e]) {
			c.checkCleanupArms(e, e.Sp)
		}
		c.match(e.Subject, len(e.Arms), func(i int, borrowed bool) source.Span {
			arm := e.Arms[i]
			if !c.armExcluded(arm) {
				shadowed := matchShadowed(matchKey(c.info, e.Subject), i, func(j int) []syntax.Pattern { return e.Arms[j].Pats })
				c.shadowArm(shadowed, func() {
					c.matchArm(e.Subject, arm.Pats, borrowed, arm.Sp, func() { c.expr(arm.Value, use) })
				})
			}
			return arm.Sp
		})
	case *syntax.ArmReturn:
		c.expr(e.Value, ownershipTake)
		c.releaseExit(e, e.Sp, 0)
		c.finishTasks(0, e.Sp)
		c.state = nil
	case *syntax.ArmBreak:
		c.transfer(e, e.Sp, true)
	case *syntax.ArmContinue:
		c.transfer(e, e.Sp, false)
	}
	if c.info.Types[e] == bodyNever {
		c.state = nil
	}
}

// I2, S16, G10, O36: the value-producing arms of a conditional that can
// yield its value: the arm that a constant condition or subject selects,
// else every arm, less the arms excluded for the target. ok is false for
// an expression that is not a conditional.
func selectedArms(info *Info, excluded map[any]bool, e syntax.Expr) (arms []syntax.Expr, ok bool) {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.IfExpr:
		if value, known := knownBool(info, e.Cond); known {
			if value {
				return []syntax.Expr{e.Then}, true
			}
			return []syntax.Expr{e.Else}, true
		}
		for _, arm := range []syntax.Expr{e.Then, e.Else} {
			if arm != nil && !excluded[arm] {
				arms = append(arms, arm)
			}
		}
		return arms, true
	case *syntax.MatchExpr:
		key := matchKey(info, e.Subject)
		for _, arm := range e.Arms {
			if excluded[arm] {
				continue
			}
			if key == "" {
				arms = append(arms, arm.Value)
			} else if slices.ContainsFunc(arm.Pats, func(p syntax.Pattern) bool { return matchPatternKey(p, key) }) {
				return []syntax.Expr{arm.Value}, true // S16: the first matching arm
			}
		}
		return arms, true
	}
	return nil, false
}

func resultConstructor(info *Info, e syntax.Expr) string {
	return info.KnownResultConstructor(e)
}

// KnownResultConstructor reports the statically selected tag for E2 and E31.
func (info *Info) KnownResultConstructor(e syntax.Expr) string {
	if branch, ok := ungroupOwnership(e).(*syntax.IfExpr); ok {
		if value, known := knownBool(info, branch.Cond); known {
			if value {
				return info.KnownResultConstructor(branch.Then)
			}
			return info.KnownResultConstructor(branch.Else)
		}
	}
	if v := matchKnownVariant(info, e); v != nil && genericVariant(v) && v.Enum.Name == "Result" {
		return v.Name()
	}
	return ""
}

func matchKnownVariant(info *Info, e syntax.Expr) *VariantObj {
	if call, ok := ungroupOwnership(e).(*syntax.CallExpr); ok {
		e = call.Fun
	}
	if path := bodyPath(e); path != nil {
		v, _ := info.Uses[path.Segs[len(path.Segs)-1]].(*VariantObj)
		return v
	}
	return nil
}

func (c *ownershipChecker) binary(e *syntax.BinaryExpr) {
	if e.Op == "&&" || e.Op == "||" {
		if full, chained := c.shortChain(e); chained {
			if c.state == nil || full == nil {
				return
			}
			skip := c.state
			c.state = full
			c.chainRight(e, skip)
			return
		}
	}
	c.expr(e.X, ownershipRead)
	if c.state == nil {
		return
	}
	if e.Op != "&&" && e.Op != "||" {
		c.expr(e.Y, ownershipRead)
		return
	}
	if value, known := knownBool(c.info, e.X); known {
		if value == (e.Op == "&&") {
			c.expr(e.Y, ownershipRead)
			return
		}
		// G9, G10: an operand the literal does not select is checked as
		// unselected code; the state after the left operand goes on.
		live := maps.Clone(c.state)
		c.conditional++
		c.shadowArm(true, func() { c.expr(e.Y, ownershipRead) })
		c.conditional--
		c.state = live
		return
	}
	c.chainRight(e, maps.Clone(c.state))
}

// chainRight evaluates the right operand of a short-circuit operator in
// the state where the left one has run, joins it with skip, the state
// where it does not run, and returns the state where it has run.
func (c *ownershipChecker) chainRight(e *syntax.BinaryExpr, skip ownershipState) ownershipState {
	depth := len(c.fullTemps)
	c.conditional++
	c.expr(e.Y, ownershipRead)
	c.conditional--
	if c.state == nil {
		c.fullTemps = c.fullTemps[:depth]
	}
	full := maps.Clone(c.state)
	c.state = c.join(e.Sp, bodySpan(e.X), bodySpan(e.Y), skip, c.state)
	return full
}

// shortChain evaluates a left operand that is itself a short-circuit of
// the same operator, `a && b && c`: the last operand runs only where every
// earlier one ran, so it starts from that state (I2; Q36, T161 s04b). It
// returns false, evaluating nothing, for any other left operand.
func (c *ownershipChecker) shortChain(e *syntax.BinaryExpr) (ownershipState, bool) {
	x, ok := ungroupOwnership(e.X).(*syntax.BinaryExpr)
	if !ok || x.Op != e.Op || !c.typed(x) {
		return nil, false
	}
	if _, known := knownBool(c.info, x.X); known {
		return nil, false
	}
	if _, known := knownBool(c.info, x); known {
		return nil, false
	}
	full, nested := c.shortChain(x)
	if !nested {
		c.expr(x.X, ownershipRead)
		if c.state == nil {
			return nil, true
		}
		full = c.chainRight(x, maps.Clone(c.state))
	}
	return full, true
}

// O8–O10, O35: use the parameter's recorded mode. A read argument may
// borrow a temporary through the call (milestone scope gap 13).
func (c *ownershipChecker) argument(a *syntax.Arg, mode syntax.Mode) {
	if c.state == nil || !c.typed(a.X) {
		c.rejectedBorrow(a.X)
		return
	}
	if a.Write {
		c.noteStore(c.rootObject(a.X), a) // E32 (T162)
	}
	if a.Write != (mode == syntax.Write) {
		message := "a write parameter requires a write argument"
		if a.Write {
			message = "a write argument requires a write parameter"
		}
		c.report("LOAN.0003", a.Sp, message)
		c.expr(a.X, ownershipRead)
		return
	}
	switch mode {
	case syntax.Write:
		if !c.mutable(a.X) {
			c.report("LOAN.0002", a.Sp, "a write argument requires mutable storage")
		}
		c.expr(a.X, ownershipRead)
	case syntax.Read:
		c.expr(a.X, ownershipRead)
	case syntax.NoMode:
		c.expr(a.X, ownershipTake)
	}
	if c.state != nil && (mode == syntax.NoMode || mode == syntax.Read && (!c.matchBorrows(a.X) || c.mixed(a.X) != nil)) {
		c.holdTemporary(a.X)
	}
}

func ungroupOwnership(e syntax.Expr) syntax.Expr {
	for {
		p, ok := e.(*syntax.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

func (c *ownershipChecker) placeObject(e syntax.Expr) Object {
	if path := bodyPath(e); path != nil {
		return c.info.Uses[path.Segs[len(path.Segs)-1]]
	}
	return nil
}

func (c *ownershipChecker) rootObject(e syntax.Expr) Object {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.IndexExpr:
		return c.rootObject(e.X)
	case *syntax.SelectExpr:
		return c.rootObject(e.X)
	default:
		return c.placeObject(e)
	}
}

func (c *ownershipChecker) named(e syntax.Expr) bool {
	switch c.placeObject(e).(type) {
	case *Local, *Param, *Const:
		return true
	}
	return false
}

func (c *ownershipChecker) matchBorrows(e syntax.Expr) bool {
	if !c.typed(e) || c.info.Types[e] == bodyNever {
		return false
	}
	if arms, ok := selectedArms(c.info, c.excluded, e); ok {
		return slices.ContainsFunc(arms, c.matchBorrows)
	}
	switch e := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		return c.named(e)
	case *syntax.IndexExpr:
		return e.Index != nil
	case *syntax.SelectExpr:
		return true
	}
	return false
}

func (c *ownershipChecker) borrowedPlace(e syntax.Expr) bool {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.IndexExpr:
		switch c.info.Types[e.X].(type) {
		case *types.View, *types.Slice:
			return true
		}
		return c.borrowedPlace(e.X)
	case *syntax.SelectExpr:
		return c.borrowedPlace(e.X)
	default:
		return c.borrowed[c.placeObject(e)]
	}
}

func (c *ownershipChecker) mutable(e syntax.Expr) bool {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.IndexExpr:
		// O18, O35: an element place, or the whole-array place a[..], of
		// mutable storage; a view never lends writable storage.
		_, view := c.info.Types[e.X].(*types.View)
		return !view && c.mutable(e.X)
	case *syntax.SelectExpr:
		return c.mutable(e.X)
	default:
		switch obj := c.placeObject(e).(type) {
		case *Local:
			return obj.Var || obj.Split
		case *Param:
			return obj.Mode == syntax.Write
		}
	}
	return false
}

// O1, O4, O5, O8: a transfer cannot take borrowed storage or part of an
// aggregate. Only a successful explicit move of a whole binding changes
// its initialization state.
func (c *ownershipChecker) place(e syntax.Expr, use ownershipUse) {
	if !c.readPlace(e) || use == ownershipRead ||
		use == ownershipTake && bodyCopies(c.info.Types[e]) {
		return
	}
	_, indexed := e.(*syntax.IndexExpr)
	_, field := e.(*syntax.SelectExpr)
	switch {
	case c.borrowedPlace(e):
		c.report("OWN.0008", bodySpan(e), "cannot take ownership from borrowed storage")
	case indexed || field:
		c.report("OWN.0004", bodySpan(e), "cannot move a field or element out of its aggregate")
	case c.named(e):
		obj := c.placeObject(e)
		if use != ownershipMove {
			c.report("OWN.0001", bodySpan(e), "a named value of a moving type requires an explicit move")
			// D6: the intended transfer takes the obligation with it,
			// so the owner's exit does not report it a second time.
			c.setResult(obj, noArgumentResult)
		} else if _, tracked := c.state[obj]; tracked {
			c.state[obj] = ownershipStatus{flags: ownershipMoved}
		}
	}
}

func (c *ownershipChecker) readPlace(e syntax.Expr) bool {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		return c.readObject(c.placeObject(e), e.Sp)
	case *syntax.IndexExpr:
		after := c.endProjectedBefore(e, e.X)
		ready := c.readPlace(e.X)
		c.endProjectedAfter(e.X, after)
		c.expr(e.Index, ownershipRead)
		return ready && c.state != nil
	case *syntax.SelectExpr:
		after := c.endProjectedBefore(e, e.X)
		ready := c.readPlace(e.X)
		c.endProjectedAfter(e.X, after)
		return ready
	default:
		c.expr(e, ownershipRead)
		return c.state != nil
	}
}

func (c *ownershipChecker) readObject(obj Object, span source.Span) bool {
	switch c.state[obj].flags & (ownershipInitialized | ownershipMoved) {
	case ownershipMoved:
		c.report("OWN.0002", span, obj.Name()+" was moved and has not been reinitialized")
		return false
	case ownershipInitialized | ownershipMoved:
		c.report("OWN.0003", span, obj.Name()+" is not initialized on every reaching path")
		return false
	}
	return true
}

// endProjectedBefore tracks the temporary a projection reads (O36, E4).
// Track a move or mixed conditional after evaluation, when the move has
// its obligation or the conditional has yielded its owner. With propagation,
// only the success path creates the Ok owner (E2, O22).
func (c *ownershipChecker) endProjectedBefore(projection, base syntax.Expr) bool {
	if _, moved := ungroupOwnership(base).(*syntax.MoveExpr); moved && onChain(c.matched, projection) {
		// E5, E30 (T161): a match subject handles the part it projects
		// out of a moved value; only the rest can abandon an obligation
		// where it ends. A fresh temporary's stays whole (oracle r12
		// c24/p12).
		if c.projectedAway == nil {
			c.projectedAway = make(map[syntax.Expr]syntax.Expr)
		}
		c.projectedAway[base] = c.matched
	}
	switch ungroupOwnership(base).(type) {
	case *syntax.MoveExpr, *syntax.TryExpr:
		return true
	}
	if c.allowMixed(base) {
		return true
	}
	c.endProjectedTemporary(base)
	return false
}

func (c *ownershipChecker) endProjectedAfter(base syntax.Expr, after bool) {
	if after && c.state != nil {
		c.endProjectedTemporary(base)
	}
}

// tempResult is the obligation a temporary abandons where it ends: a moved
// value with a part projected out of it abandons only what its other
// parts can hold (E4, E30, E31; T161).
func (c *ownershipChecker) tempResult(temp syntax.Expr) argumentResult {
	if p := c.projectedAway[temp]; p != nil && !c.restOwnsResult(p) {
		return noArgumentResult
	}
	return c.argumentResult(temp)
}

// onChain reports whether projection is matched or a base it projects
// from.
func onChain(matched, projection syntax.Expr) bool {
	for p := matched; p != nil; {
		if p == projection {
			return true
		}
		switch x := ungroupOwnership(p).(type) {
		case *syntax.SelectExpr:
			p = x.X
		case *syntax.IndexExpr:
			p = x.X
		default:
			return false
		}
	}
	return false
}

// restOwnsResult reports whether, at some level of the projection chain
// from matched to its moved base, a part other than the projected one can
// hold a Result: another field, or another element of an array of more
// than one.
func (c *ownershipChecker) restOwnsResult(matched syntax.Expr) bool {
	for p := matched; ; {
		switch x := ungroupOwnership(p).(type) {
		case *syntax.SelectExpr:
			n, ok := c.info.Types[x.X].(*types.Named)
			if !ok {
				return true
			}
			for _, f := range n.Obj.Fields {
				if f.Name != x.Name.Name && ownsResult(f.Type) {
					return true
				}
			}
			p = x.X
		case *syntax.IndexExpr:
			a, ok := c.info.Types[x.X].(*types.Array)
			if !ok || a.Len > 1 && ownsResult(a.Elem) {
				return true
			}
			p = x.X
		case *syntax.MoveExpr:
			return false
		default:
			return true
		}
	}
}

// rejectedBorrow evaluates the operand of a rejected whole-array borrow
// (TYPE.0009): its temporaries still end and can abandon an obligation,
// an independent error under D6 (E4, E31; T162, VOTE10 probe 1).
func (c *ownershipChecker) rejectedBorrow(e syntax.Expr) {
	if x, ok := ungroupOwnership(e).(*syntax.IndexExpr); ok && x.Index == nil && c.state != nil && c.typed(x.X) {
		c.expr(x.X, ownershipRead)
	}
}
