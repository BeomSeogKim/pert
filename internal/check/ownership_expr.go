package check

import (
	"maps"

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

// I1, I2, O36: visit operands in evaluation order and apply the use of a
// conditional value to each value-producing arm.
func (c *ownershipChecker) expr(e syntax.Expr, use ownershipUse) {
	if c.state == nil || !c.typed(e) {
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
				c.argument(e.Args[i], p.Mode)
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
		c.branch(e.Cond, func() {
			if !c.armExcluded(e.Then) {
				c.expr(e.Then, use)
			}
		}, func() {
			if e.Else == nil || !c.armExcluded(e.Else) {
				c.expr(e.Else, use)
			}
		})
	case *syntax.MatchExpr:
		c.match(e.Subject, len(e.Arms), func(i int, borrowed bool) {
			arm := e.Arms[i]
			if c.armExcluded(arm) {
				return
			}
			c.matchArm(e.Subject, arm.Pats, borrowed, func() { c.expr(arm.Value, use) })
		})
	case *syntax.ArmReturn:
		c.expr(e.Value, ownershipTake)
		c.finishTasks(0, e.Sp)
		c.state = nil
	case *syntax.ArmBreak:
		c.transfer(true, e.Sp)
	case *syntax.ArmContinue:
		c.transfer(false, e.Sp)
	}
	if c.info.Types[e] == bodyNever {
		c.state = nil
	}
}

func resultConstructor(info *Info, e syntax.Expr) string {
	if branch, ok := ungroupOwnership(e).(*syntax.IfExpr); ok {
		if value, known := ownershipBool(branch.Cond); known {
			if value {
				return resultConstructor(info, branch.Then)
			}
			return resultConstructor(info, branch.Else)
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
	c.expr(e.X, ownershipRead)
	if c.state == nil {
		return
	}
	if e.Op != "&&" && e.Op != "||" {
		c.expr(e.Y, ownershipRead)
		return
	}
	if value, known := ownershipBool(e.X); known {
		if value == (e.Op == "&&") {
			c.expr(e.Y, ownershipRead)
		}
		return
	}
	skip := maps.Clone(c.state)
	c.expr(e.Y, ownershipRead)
	c.state = joinOwnership(skip, c.state)
}

// O8–O10, O35: use the parameter's recorded mode. A read argument may
// borrow a temporary through the call (milestone scope gap 13).
func (c *ownershipChecker) argument(a *syntax.Arg, mode syntax.Mode) {
	if c.state == nil || !c.typed(a.X) {
		return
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
	if c.state != nil && (mode == syntax.NoMode || mode == syntax.Read && !c.matchBorrows(a.X)) {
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
	switch e := ungroupOwnership(e).(type) {
	case *syntax.IfExpr:
		if value, known := ownershipBool(e.Cond); known {
			if value {
				return c.matchBorrows(e.Then)
			}
			return c.matchBorrows(e.Else)
		}
		return c.matchBorrows(e.Then) || c.matchBorrows(e.Else)
	case *syntax.MatchExpr:
		for _, arm := range e.Arms {
			if c.matchBorrows(arm.Value) {
				return true
			}
		}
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
		} else if _, tracked := c.state[obj]; tracked {
			c.state[obj] = ownershipStatus{flags: ownershipMoved}
		}
	}
}

func (c *ownershipChecker) readPlace(e syntax.Expr) bool {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		obj := c.placeObject(e)
		switch c.state[obj].flags & (ownershipInitialized | ownershipMoved) {
		case ownershipMoved:
			c.report("OWN.0002", e.Sp, obj.Name()+" was moved and has not been reinitialized")
			return false
		case ownershipInitialized | ownershipMoved:
			c.report("OWN.0003", e.Sp, obj.Name()+" is not initialized on every reaching path")
			return false
		}
		return true
	case *syntax.IndexExpr:
		ready := c.readPlace(e.X)
		c.expr(e.Index, ownershipRead)
		return ready && c.state != nil
	case *syntax.SelectExpr:
		return c.readPlace(e.X)
	default:
		c.expr(e, ownershipRead)
		return c.state != nil
	}
}
