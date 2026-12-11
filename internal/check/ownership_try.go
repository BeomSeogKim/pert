package check

import (
	"fmt"
	"strconv"
	"strings"

	"pert/internal/lit"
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
			unknownResult = unknownResult || temp.obligation == unknownArgumentResult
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
			// E31: a possibly present Result is pending.
			c.report("RESULT.0001", e.Sp, "propagation abandons a live value with a possibly pending Result")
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
	if root, levels, ok := c.fieldPart(subject); ok && len(levels) > 1 {
		if _, known := c.partState(root, levels[len(levels)-1].path); known {
			c.updateResultPart(root, levels, status)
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
	case *syntax.IfExpr, *syntax.MatchExpr:
		arms, _ := selectedArms(c.info, c.excluded, e)
		var result argumentResult
		for _, arm := range arms {
			result = max(result, c.argumentResult(arm))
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

// resultPart keys the Result obligation of one part of a tracked owner:
// a field or a constant-indexed element, at any depth, as `.h.a` or
// `[0]` selects it. `[*]` stands for every element of an array that no
// `[i]` part lists, so that the work of the analysis follows the elements
// a program names, never an array's length (T146, B-8). The owner's own status stays the obligation of the
// whole value; a part, while present, refines it for that part. Any
// change to the whole value through setResult removes its parts, and a
// join keeps a part only where both edges know it.
type resultPart struct {
	root Object
	path string
}

func (p resultPart) Name() string      { return p.root.Name() + p.path }
func (p resultPart) Span() source.Span { return p.root.Span() }

func (c *ownershipChecker) clearResultParts(root Object) {
	for key := range c.state {
		if part, ok := key.(resultPart); ok && part.root == root {
			delete(c.state, key)
		}
	}
}

func setPartResult(state ownershipState, part resultPart, status argumentResult) {
	state[part] = resultStatus(status)
}

func resultStatus(status argumentResult) ownershipStatus {
	switch status {
	case pendingArgumentResult:
		return ownershipStatus{flags: ownershipPendingResult}
	case unknownArgumentResult:
		return ownershipStatus{flags: ownershipUnknownResult}
	}
	return ownershipStatus{}
}

// resultLevel is one part on the way from an owner to a destination,
// with its type: the owner itself has the empty path.
type resultLevel struct {
	path string
	typ  types.Type
}

// fieldPart returns the levels from a tracked owner to the part that a
// destination selects through fields of structs and constant indices of
// arrays, as `p.h.a` or `p[0]`; the last level is the destination.
func (c *ownershipChecker) fieldPart(e syntax.Expr) (Object, []resultLevel, bool) {
	switch x := ungroupOwnership(e).(type) {
	case *syntax.PathExpr:
		root := c.placeObject(x)
		if _, tracked := c.state[root]; !tracked || root == nil || c.borrowed[root] {
			return nil, nil, false
		}
		return root, []resultLevel{{typ: c.info.Types[x]}}, true
	case *syntax.SelectExpr:
		n, ok := c.info.Types[x.X].(*types.Named)
		if !ok || n.Obj.Kind != types.StructType {
			return nil, nil, false
		}
		root, levels, ok := c.fieldPart(x.X)
		if !ok {
			return nil, nil, false
		}
		return root, append(levels, resultLevel{levels[len(levels)-1].path + "." + x.Name.Name, c.info.Types[x]}), true
	case *syntax.IndexExpr:
		a, ok := c.info.Types[x.X].(*types.Array)
		i, known := constantIndex(x.Index)
		if !ok || !known || i >= a.Len {
			return nil, nil, false
		}
		root, levels, ok := c.fieldPart(x.X)
		if !ok {
			return nil, nil, false
		}
		return root, append(levels, resultLevel{fmt.Sprintf("%s[%d]", levels[len(levels)-1].path, i), a.Elem}), true
	}
	return nil, nil, false
}

// constantIndex returns the value of an integer literal index.
func constantIndex(e syntax.Expr) (uint64, bool) {
	l, ok := ungroupOwnership(e).(*syntax.Lit)
	if !ok || l.Kind != "int" {
		return 0, false
	}
	n, _ := lit.Int(l.Text)
	return n.Uint64(), n.IsUint64()
}

// resultChildren returns the parts directly inside a value of type t at
// path: the fields of a struct, and for an array the one part `[*]` that
// stands for its elements (T146).
func resultChildren(path string, t types.Type) []resultLevel {
	var children []resultLevel
	switch t := t.(type) {
	case *types.Named:
		if t.Obj.Kind == types.StructType {
			for _, f := range t.Obj.Fields {
				children = append(children, resultLevel{path + "." + f.Name, f.Type})
			}
		}
	case *types.Array:
		if t.Len != 0 {
			children = append(children, resultLevel{path + "[*]", t.Elem})
		}
	}
	return children
}

// elementIndex reports whether path is a direct element `prefix[i]` of
// the array whose path is prefix.
func elementIndex(path, prefix string) (uint64, bool) {
	rest, ok := strings.CutPrefix(path, prefix+"[")
	if !ok {
		return 0, false
	}
	digits, ok := strings.CutSuffix(rest, "]")
	if !ok || digits == "" || strings.ContainsAny(digits, "[].*") {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	return n, err == nil
}

// wholeResult is the obligation of the value at level from its parts:
// the largest part's, or unknown where a part that can hold a Result is
// not known. An array joins its listed elements with `[*]`, which stands
// for the rest (T146).
func wholeResult(parts map[string]argumentResult, level resultLevel) argumentResult {
	whole := noArgumentResult
	part := func(path string, t types.Type) {
		status, known := parts[path]
		if !known && ownsResult(t) {
			status = unknownArgumentResult
		}
		whole = max(whole, status)
	}
	if a, ok := level.typ.(*types.Array); ok {
		var listed uint64
		for path, status := range parts {
			if i, ok := elementIndex(path, level.path); ok && i < a.Len {
				listed++
				whole = max(whole, status)
			}
		}
		if listed < a.Len {
			part(level.path+"[*]", a.Elem)
		}
		return whole
	}
	for _, child := range resultChildren(level.path, level.typ) {
		part(child.path, child.typ)
	}
	return whole
}

// listElement makes the element `prefix[i]` explicit before a part of it
// changes: it and its own parts take what `prefix[*]` gives every element
// that no part lists (T146).
func listElement(parts map[string]argumentResult, prefix, element string) {
	if _, listed := parts[element]; listed {
		return
	}
	rest := prefix + "[*]"
	for path, status := range parts {
		if suffix, ok := strings.CutPrefix(path, rest); ok && (suffix == "" || suffix[0] == '.' || suffix[0] == '[') {
			if _, known := parts[element+suffix]; !known {
				parts[element+suffix] = status
			}
		}
	}
}

// E4, E5: a construction records the obligation of each field and
// element it initializes, at every depth.
func (c *ownershipChecker) initResultParts(root Object, value syntax.Expr) {
	if _, tracked := c.state[root]; tracked {
		c.initResultPath(root, "", value)
	}
}

func (c *ownershipChecker) initResultPath(root Object, path string, value syntax.Expr) {
	c.partWork++
	switch v := ungroupOwnership(value).(type) {
	case *syntax.CallExpr:
		if _, ok := c.placeObject(v.Fun).(*TypeObj); !ok {
			return
		}
		for _, init := range v.Fields {
			part := path + "." + init.Name.Name
			setPartResult(c.state, resultPart{root: root, path: part}, c.argumentResult(init.Value))
			c.initResultPath(root, part, init.Value)
		}
	case *syntax.ArrayExpr:
		if v.Repeat != nil && len(v.Elems) == 1 {
			// T9 (T146): every element of a repeat is the one value.
			part := path + "[*]"
			setPartResult(c.state, resultPart{root: root, path: part}, c.argumentResult(v.Elems[0]))
			c.initResultPath(root, part, v.Elems[0])
			return
		}
		for i, elem := range v.Elems {
			part := fmt.Sprintf("%s[%d]", path, i)
			setPartResult(c.state, resultPart{root: root, path: part}, c.argumentResult(elem))
			c.initResultPath(root, part, elem)
		}
	}
}

// E4, E5: storing into a part replaces that part's obligation. Each
// enclosing value's obligation is the largest of its parts' when every
// part that can hold a Result is known, and otherwise unknown.
func (c *ownershipChecker) storeResultPart(target, value syntax.Expr) bool {
	root, levels, ok := c.fieldPart(target)
	if !ok || len(levels) < 2 {
		return false
	}
	c.updateResultPart(root, levels, c.argumentResult(value))
	return true
}

// dynamicResultBase is the part before the first computed index.
func dynamicResultBase(target syntax.Expr) syntax.Expr {
	var prefix syntax.Expr
	for cur := target; ; {
		switch x := ungroupOwnership(cur).(type) {
		case *syntax.IndexExpr:
			if _, known := constantIndex(x.Index); !known {
				prefix = x.X
			}
			cur = x.X
			continue
		case *syntax.SelectExpr:
			cur = x.X
			continue
		}
		break
	}
	return prefix
}

// storeDynamicPart records a store through an index that is not a
// constant: the value goes into some element of the part before that
// index, so the part holds what it held or the value (E30, E31, S14;
// T161). It reports false where that part is not tracked.
func (c *ownershipChecker) storeDynamicPart(target, value syntax.Expr) bool {
	root, levels, ok := c.fieldPart(dynamicResultBase(target))
	if !ok {
		return false
	}
	old := resultFromState(c.state[root])
	if len(levels) > 1 {
		state, known := c.partState(root, levels[len(levels)-1].path)
		if !known {
			return false
		}
		old = resultFromState(state)
	}
	joined := unknownArgumentResult
	switch written := c.argumentResult(value); {
	case written == pendingArgumentResult:
		joined = pendingArgumentResult
	case written == noArgumentResult && old == noArgumentResult:
		joined = noArgumentResult
	}
	if len(levels) == 1 {
		c.setResult(root, joined)
	} else {
		c.updateResultPart(root, levels, joined)
	}
	return true
}

// replacedResult returns the known obligation of the part a destination
// selects.
func (c *ownershipChecker) replacedResult(target syntax.Expr) (argumentResult, bool) {
	root, levels, ok := c.fieldPart(target)
	if !ok {
		return 0, false
	}
	for i := len(levels) - 1; i >= 1; i-- {
		state, known := c.partState(root, levels[i].path)
		if !known {
			continue
		}
		if status := resultFromState(state); status == noArgumentResult || i == len(levels)-1 {
			// A part without a Result holds none in its own parts.
			return status, true
		}
		return 0, false
	}
	return 0, false
}

// updateResultPart gives one part of an owner a new obligation, drops
// what was known of the parts inside it and recomputes the obligation of
// every enclosing value from its parts.
func (c *ownershipChecker) updateResultPart(root Object, levels []resultLevel, status argumentResult) {
	parts := make(map[string]argumentResult)
	for key, state := range c.state {
		if p, ok := key.(resultPart); ok && p.root == root {
			parts[p.path] = resultFromState(state)
		}
	}
	parts[""] = resultFromState(c.state[root])
	for i, level := range levels[:len(levels)-1] {
		// T146: an element on the way is listed, with what `[*]` gives it.
		if _, array := level.typ.(*types.Array); array {
			listElement(parts, level.path, levels[i+1].path)
		}
		// A part of a value known to hold no Result holds none either.
		if status, known := parts[level.path]; known && status == noArgumentResult {
			for _, child := range resultChildren(level.path, level.typ) {
				if _, known := parts[child.path]; !known {
					parts[child.path] = noArgumentResult
				}
			}
		}
	}
	target := levels[len(levels)-1].path
	for path := range parts {
		if strings.HasPrefix(path, target+".") || strings.HasPrefix(path, target+"[") {
			delete(parts, path)
		}
	}
	parts[target] = status
	c.partWork += len(parts)
	for i := len(levels) - 2; i >= 0; i-- {
		parts[levels[i].path] = wholeResult(parts, levels[i])
	}
	whole := parts[""]
	delete(parts, "")
	c.setResult(root, whole)
	for path, status := range parts {
		setPartResult(c.state, resultPart{root: root, path: path}, status)
	}
}

// partState is the state of a part of root, where an element that no part
// lists takes its array's `[*]` part (T146).
func (c *ownershipChecker) partState(root Object, path string) (ownershipStatus, bool) {
	if state, known := c.state[resultPart{root: root, path: path}]; known {
		return state, true
	}
	for start := 0; start < len(path); start++ {
		if path[start] != '[' {
			continue
		}
		end := strings.IndexByte(path[start:], ']')
		if end < 0 {
			break
		}
		end += start + 1
		if _, err := strconv.ParseUint(path[start+1:end-1], 10, 64); err != nil {
			continue
		}
		if _, listed := c.state[resultPart{root: root, path: path[:end]}]; listed {
			continue
		}
		return c.partState(root, path[:start]+"[*]"+path[end:])
	}
	return ownershipStatus{}, false
}
