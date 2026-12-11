package check

import (
	"slices"

	"pert/internal/syntax"
	"pert/internal/types"
)

// E2, O4, O36: propagation owns its operand, and only Ok continues.
// I5, O22: an Err exit abandons evaluated argument temporaries and releases
// the remaining initialized owners. Stage 0 cannot emit implicit releases.
func (c *ownershipChecker) tryExpr(e *syntax.TryExpr) {
	before := len(c.diagnostics)
	c.expr(e.X, ownershipTake)
	if c.state == nil || len(c.diagnostics) != before {
		return
	}
	constructor := resultConstructor(c.info, e.X)
	if constructor != "Ok" {
		c.checkTasks(0, e.Sp)
		needsCleanup, unknownResult, pendingLocal := false, false, false
		for _, temp := range c.arguments {
			switch temp.obligation {
			case pendingArgumentResult:
				c.report("RESULT.0001", bodySpan(temp.value), "propagation abandons this evaluated value with a pending Result")
			case unknownArgumentResult:
				unknownResult = true
			}
			needsCleanup = needsCleanup || ownershipContains(c.info.Types[temp.value], ownershipCleanupType, make(map[*types.TypeName]bool))
		}
		for obj, state := range c.state {
			if state.flags&ownershipInitialized == 0 || c.borrowed[obj] {
				continue
			}
			pendingLocal = pendingLocal || state.flags&ownershipPendingResult != 0
			unknownResult = unknownResult || state.flags&ownershipUnknownResult != 0
			var t types.Type
			switch o := obj.(type) {
			case *Local:
				t = o.Type
			case *Param:
				t = o.Type
			}
			needsCleanup = needsCleanup || ownershipContains(t, ownershipCleanupType, make(map[*types.TypeName]bool))
		}
		if pendingLocal {
			c.report("RESULT.0001", e.Sp, "propagation abandons a live value with a pending Result")
		}
		if needsCleanup {
			c.report(UnsupportedCode, e.Sp, "propagation requiring implicit cleanup not supported in stage 0")
		}
		if unknownResult && !pendingLocal {
			c.report(UnsupportedCode, e.Sp, "propagation past a value with unresolved Result obligations not supported in stage 0")
		}
	}
	if constructor == "Err" {
		c.state = nil
	}
}

type argumentResult uint8

const (
	noArgumentResult argumentResult = iota
	unknownArgumentResult
	pendingArgumentResult
)

type ownershipTemporary struct {
	value      syntax.Expr
	obligation argumentResult
}

func (c *ownershipChecker) holdTemporary(e syntax.Expr) {
	if c.state != nil && c.typed(e) {
		c.arguments = append(c.arguments, ownershipTemporary{value: e, obligation: c.argumentResult(e)})
	}
}

func (c *ownershipChecker) setResult(obj Object, status argumentResult) {
	state, tracked := c.state[obj]
	if tracked {
		state.flags &^= ownershipPendingResult | ownershipUnknownResult
		switch status {
		case pendingArgumentResult:
			state.flags |= ownershipPendingResult
		case unknownArgumentResult:
			state.flags |= ownershipUnknownResult
		}
		c.state[obj] = state
	}
}

func resultFromState(state ownershipStatus) argumentResult {
	if state.flags&ownershipPendingResult != 0 {
		return pendingArgumentResult
	}
	if state.flags&ownershipUnknownResult != 0 {
		return unknownArgumentResult
	}
	return noArgumentResult
}

func receivedResult(t types.Type) argumentResult {
	if alwaysContainsResult(t, make(map[*types.TypeName]bool)) {
		return pendingArgumentResult
	}
	if ownershipContains(t, ownershipResultType, make(map[*types.TypeName]bool)) {
		return unknownArgumentResult
	}
	return noArgumentResult
}

// E30: selecting an arm discharges the named owner's outer Result. A
// possible nested obligation stays with that owner under F1.
func (c *ownershipChecker) dischargeResult(subject syntax.Expr, pats []syntax.Pattern) {
	r, ok := c.info.Types[subject].(*types.Result)
	if !ok || c.borrowedPlace(subject) {
		return
	}
	obj := c.rootObject(subject)
	if resultFromState(c.state[obj]) == noArgumentResult {
		return
	}
	status := noArgumentResult
	if bodyPath(subject) == nil {
		status = unknownArgumentResult
	} else {
		for _, p := range pats {
			if pat, ok := p.(*syntax.VariantPat); ok {
				v, ok := c.info.Uses[pat.Head.Segs[len(pat.Head.Segs)-1]].(*VariantObj)
				if ok {
					payload, same := variantPayload(v, r)
					if same && ownershipContains(payload, ownershipResultType, make(map[*types.TypeName]bool)) {
						status = unknownArgumentResult
					}
				}
			}
		}
	}
	c.setResult(obj, status)
}

// E4, E30, I5: a freshly received or constructed Result is pending. A
// moved value can already have discharged an obligation through a match.
func (c *ownershipChecker) argumentResult(e syntax.Expr) argumentResult {
	if !ownershipContains(c.info.Types[e], ownershipResultType, make(map[*types.TypeName]bool)) {
		return noArgumentResult
	}
	switch e := ungroupOwnership(e).(type) {
	case *syntax.MoveExpr:
		return c.movedResults[e]
	case *syntax.IfExpr:
		if value, known := ownershipBool(e.Cond); known {
			if value {
				return c.argumentResult(e.Then)
			}
			return c.argumentResult(e.Else)
		}
		return max(c.argumentResult(e.Then), c.argumentResult(e.Else))
	case *syntax.MatchExpr:
		var result argumentResult
		key := matchKey(c.info, e.Subject)
		for _, arm := range e.Arms {
			if !c.excluded[arm] && (key == "" || slices.ContainsFunc(arm.Pats, func(pat syntax.Pattern) bool { return matchPatternKey(pat, key) })) {
				result = max(result, c.argumentResult(arm.Value))
			}
		}
		return result
	case *syntax.ArrayExpr:
		var result argumentResult
		for _, elem := range e.Elems {
			result = max(result, c.argumentResult(elem))
		}
		return result
	case *syntax.CallExpr:
		switch c.placeObject(e.Fun).(type) {
		case *VariantObj:
			if _, outer := c.info.Types[e].(*types.Result); outer {
				return pendingArgumentResult
			}
			if len(e.Args) != 0 {
				return c.argumentResult(e.Args[0].X)
			}
			return noArgumentResult
		case *TypeObj:
			var result argumentResult
			for _, field := range e.Fields {
				result = max(result, c.argumentResult(field.Value))
			}
			return result
		}
		return receivedResult(c.info.Types[e])
	case *syntax.TryExpr:
		if call, ok := ungroupOwnership(e.X).(*syntax.CallExpr); ok && resultConstructor(c.info, call) == "Ok" {
			return c.argumentResult(call.Args[0].X)
		}
		return unknownArgumentResult
	case *syntax.TypedCallExpr:
		return receivedResult(c.info.Types[e])
	}
	return noArgumentResult
}

func ownershipCleanupType(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj.Decl == nil && n.Obj.Name == "Buffer"
}

func ownershipResultType(t types.Type) bool {
	_, ok := t.(*types.Result)
	return ok
}

// O34, E4: possible owners and obligations are recursive through by-value
// components, but not through borrowed storage or raw pointers.
func ownershipContains(t types.Type, test func(types.Type) bool, active map[*types.TypeName]bool) bool {
	if test(t) {
		return true
	}
	switch t := t.(type) {
	case *types.Result:
		return ownershipContains(t.Ok, test, active) || ownershipContains(t.Err, test, active)
	case *types.Option:
		return ownershipContains(t.Elem, test, active)
	case *types.Array:
		return t.Len != 0 && ownershipContains(t.Elem, test, active)
	case *types.Named:
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, field := range t.Obj.Fields {
			if ownershipContains(field.Type, test, active) {
				return true
			}
		}
		for _, variant := range t.Obj.Variants {
			for _, payload := range variant.Payloads {
				if ownershipContains(payload, test, active) {
					return true
				}
			}
		}
	}
	return false
}
