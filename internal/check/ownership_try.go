package check

import (
	"slices"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// E2, O4, O36: propagation owns its operand, and only Ok continues.
// I5, O22: an Err exit abandons evaluated argument temporaries and releases
// the remaining initialized owners.
func (c *ownershipChecker) tryExpr(e *syntax.TryExpr) {
	before := len(c.diagnostics)
	c.expr(e.X, ownershipTake)
	if c.state == nil || len(c.diagnostics) != before {
		return
	}
	constructor := resultConstructor(c.info, e.X)
	if constructor != "Ok" {
		c.checkTasks(0, e.Sp)
		c.releaseExit(e, e.Sp, 0)
		unknownResult, pendingLocal := false, false
		for _, temp := range c.arguments {
			switch temp.obligation {
			case pendingArgumentResult:
				c.report("RESULT.0001", bodySpan(temp.value), "propagation abandons this evaluated value with a pending Result")
			case unknownArgumentResult:
				unknownResult = true
			}
		}
		for obj, state := range c.state {
			if state.flags&ownershipInitialized == 0 || c.borrowed[obj] {
				continue
			}
			pendingLocal = pendingLocal || state.flags&ownershipPendingResult != 0
			unknownResult = unknownResult || state.flags&ownershipUnknownResult != 0
		}
		if pendingLocal {
			c.report("RESULT.0001", e.Sp, "propagation abandons a live value with a pending Result")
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
		c.clearResultParts(obj)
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
	if bodyPath(subject) != nil {
		c.setResult(obj, status)
		return
	}
	// A field whose obligation is known is discharged on its own; its
	// siblings keep theirs.
	if part, n, ok := c.fieldPart(subject); ok {
		if _, known := c.state[part]; known {
			c.updateResultPart(part, n, status)
			return
		}
	}
	c.setResult(obj, unknownArgumentResult)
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
				if key != "" {
					break // S16: only the first matching arm is selected.
				}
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
			// E4, F4: fold the obligations of every payload.
			var result argumentResult
			for _, arg := range e.Args {
				result = max(result, c.argumentResult(arg.X))
			}
			return result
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

// resultPart keys the Result obligation of one field of a tracked struct
// owner. The owner's own status stays the obligation of the whole value;
// a part, while present, refines it for that field. Any change to the
// whole value through setResult removes its parts, and a join keeps a
// part only where both edges know it.
type resultPart struct {
	root  Object
	field string
}

func (p resultPart) Name() string      { return p.root.Name() + "." + p.field }
func (p resultPart) Span() source.Span { return p.root.Span() }

func (c *ownershipChecker) clearResultParts(root Object) {
	for key := range c.state {
		if part, ok := key.(resultPart); ok && part.root == root {
			delete(c.state, key)
		}
	}
}

func setPartResult(state ownershipState, part resultPart, status argumentResult) {
	var flags ownershipFlags
	switch status {
	case pendingArgumentResult:
		flags = ownershipPendingResult
	case unknownArgumentResult:
		flags = ownershipUnknownResult
	}
	state[part] = ownershipStatus{flags: flags}
}

// fieldPart returns the part a field destination of a tracked owned
// struct selects, as `p.a` selects field a of p.
func (c *ownershipChecker) fieldPart(e syntax.Expr) (resultPart, *types.Named, bool) {
	sel, ok := ungroupOwnership(e).(*syntax.SelectExpr)
	if !ok {
		return resultPart{}, nil, false
	}
	if _, ok := ungroupOwnership(sel.X).(*syntax.PathExpr); !ok {
		return resultPart{}, nil, false
	}
	root := c.placeObject(sel.X)
	n, ok := c.info.Types[sel.X].(*types.Named)
	if root == nil || c.borrowed[root] || !ok || n.Obj.Kind != types.StructType {
		return resultPart{}, nil, false
	}
	return resultPart{root: root, field: sel.Name.Name}, n, true
}

// E4, E5: a struct construction records the obligation of each field
// it initializes.
func (c *ownershipChecker) initResultParts(root Object, value syntax.Expr) {
	call, ok := ungroupOwnership(value).(*syntax.CallExpr)
	if _, tracked := c.state[root]; !ok || !tracked || len(call.Fields) == 0 {
		return
	}
	if _, ok := c.placeObject(call.Fun).(*TypeObj); !ok {
		return
	}
	for _, init := range call.Fields {
		setPartResult(c.state, resultPart{root: root, field: init.Name.Name}, c.argumentResult(init.Value))
	}
}

// E4, E5: storing into a field replaces that field's obligation. The
// whole value's obligation is the largest of its fields' when every
// field that can hold a Result is known, and otherwise unknown.
func (c *ownershipChecker) storeResultPart(target, value syntax.Expr) bool {
	part, n, ok := c.fieldPart(target)
	if !ok {
		return false
	}
	c.updateResultPart(part, n, c.argumentResult(value))
	return true
}

// updateResultPart gives one field of a struct owner a new obligation and
// recomputes the obligation of the whole value from its fields.
func (c *ownershipChecker) updateResultPart(part resultPart, n *types.Named, status argumentResult) {
	parts := make(map[resultPart]argumentResult)
	for key, state := range c.state {
		if p, ok := key.(resultPart); ok && p.root == part.root {
			parts[p] = resultFromState(state)
		}
	}
	parts[part] = status
	whole := noArgumentResult
	for _, f := range n.Obj.Fields {
		status, known := parts[resultPart{root: part.root, field: f.Name}]
		if !known && ownsResult(f.Type) {
			status = unknownArgumentResult
		}
		whole = max(whole, status)
	}
	c.setResult(part.root, whole)
	for p, status := range parts {
		setPartResult(c.state, p, status)
	}
}
