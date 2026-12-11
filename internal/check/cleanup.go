package check

import (
	"fmt"
	"slices"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Cleanup is one source-origin release of an owned value (O22–O26, I5).
// Binding identifies a declared owner and Value an evaluated expression.
// Task identifies a thread reservation or join. Otherwise, a site without a
// binding or value releases a pattern's ignored payload.
type Cleanup struct {
	Span     source.Span
	Type     types.Type
	Binding  *syntax.Ident
	Value    syntax.Expr
	Variant  int
	Position int
	Task     *syntax.SpawnStmt
	Explicit bool
}

// CleanupPlan keeps release order within each AST edge. Sites keeps the
// deterministic discovery order for queries and static costs (O26, C11).
type CleanupPlan struct {
	Edges map[any][]Cleanup
	Sites []Cleanup
	// Mixed gives, for a conditional whose selected arms are a place on
	// some paths and an owned value on others, the owned arms: a cleanup
	// of the conditional releases its value only after one of them made it
	// (T142, O36, F1, O37). Keys and arms are ungrouped.
	Mixed map[syntax.Expr][]syntax.Expr
	// Conditional holds the temporaries read in place in a conditional
	// operand, including mixed conditionals. Each is released at its full
	// expression's end only on a path that made it (O36, O37, I2).
	Conditional map[syntax.Expr]bool
}

func FunctionCleanup(prog *Program, target string, fn *syntax.FnDecl) CleanupPlan {
	return analyzeOwnership(prog, target, fn).cleanup
}

func analyzeOwnership(prog *Program, target string, fn *syntax.FnDecl) *ownershipChecker {
	c := &ownershipChecker{
		info:         prog.Info,
		state:        make(ownershipState),
		borrowed:     make(map[Object]bool),
		movedResults: make(map[*syntax.MoveExpr]argumentResult),
		abandoned:    make(map[syntax.Expr]bool),
		excluded:     prog.excludedArms[target].nodes,
	}
	for _, p := range fn.Params {
		if obj, ok := c.info.Defs[p.Name].(*Param); ok && obj.Type != nil && obj.Type != invalid {
			c.state[obj] = ownershipStatus{flags: ownershipInitialized}
			c.borrowed[obj] = p.Mode != syntax.NoMode
			if !c.borrowed[obj] {
				c.setResult(obj, receivedResult(obj.Type))
				c.addOwner(p.Name, obj.Type)
			}
		}
	}
	c.block(fn.Body)
	c.releaseOwners(fn.Body, scopeEnd(fn.Body.Sp), 0)
	return c
}

// HasCleanup implements O34 for the intrinsic Buffer and by-value aggregates.
func HasCleanup(t types.Type) bool {
	return ownershipContains(t, IsBuffer, make(map[*types.TypeName]bool))
}

// ownsResult reports whether a by-value component of t may be a Result.
func ownsResult(t types.Type) bool {
	return ownershipContains(t, ownershipResultType, make(map[*types.TypeName]bool))
}

func IsBuffer(t types.Type) bool {
	n, ok := t.(*types.Named)
	return ok && n.Obj.Decl == nil && n.Obj.Name == "Buffer"
}

// IsAllocator identifies the opaque A27 allocation grant.
func IsAllocator(t types.Type) bool { return t == nominalType("Allocator") }

type cleanupOwner struct {
	id   *syntax.Ident
	obj  Object
	typ  types.Type
	task *syntax.SpawnStmt
	// value is an unnamed owner: the array temporary a for statement
	// traverses (S14), initialized until the statement ends; its elements
	// are only lent, so it is never moved.
	value syntax.Expr
}

// E4, E5: an owner is tracked to its scope exit when it needs O34
// cleanup or may hold a Result obligation; only the former is cleaned up.
func (c *ownershipChecker) addOwner(id *syntax.Ident, t types.Type) {
	obj := c.info.Defs[id]
	if obj != nil && !c.borrowed[obj] && (HasCleanup(t) || ownsResult(t)) {
		c.owners = append(c.owners, cleanupOwner{id: id, obj: obj, typ: t})
	}
}

func scopeEnd(span source.Span) source.Span {
	span.Start = span.End - 1
	return span
}

func (c *ownershipChecker) recordCleanup(node any, site Cleanup) {
	if c.solvingLoop || site.Task == nil && !HasCleanup(site.Type) {
		return
	}
	if c.cleanup.Edges == nil {
		c.cleanup.Edges = make(map[any][]Cleanup)
	}
	c.cleanup.Edges[node] = append(c.cleanup.Edges[node], site)
	c.cleanup.Sites = append(c.cleanup.Sites, site)
}

// O22: declarations are in lexical order, including arm payloads and
// parameters, and a whole move removes the binding from a normal exit.
func (c *ownershipChecker) releaseOwners(node any, at source.Span, depth int) {
	if c.state == nil {
		return
	}
	for _, owner := range slices.Backward(c.owners[depth:]) {
		if owner.value != nil {
			// O22, O23, E4, E5: the whole temporary, elements in reverse
			// index order; a pending Result in it is abandoned.
			if _, propagation := node.(*syntax.TryExpr); !propagation {
				c.checkCleanupResult(c.argumentResult(owner.value), at)
			}
			c.recordCleanup(node, Cleanup{Span: at, Type: owner.typ, Value: owner.value})
			continue
		}
		status := c.state[owner.obj]
		if owner.task != nil {
			if owner.obj == nil || status.flags&ownershipInitialized != 0 {
				c.recordCleanup(node, Cleanup{Span: at, Type: owner.typ, Task: owner.task, Binding: owner.id})
			}
			continue
		}
		if status.flags&ownershipInitialized != 0 {
			if _, propagation := node.(*syntax.TryExpr); !propagation {
				c.checkCleanupResult(resultFromState(status), at)
			}
			c.recordCleanup(node, Cleanup{Span: at, Type: owner.typ, Binding: owner.id})
		}
	}
}

// I1, I5, E4, E5, O22: an exit out of a later operand (return, break,
// continue or `?`) ends every evaluated operand still awaiting its
// enclosing operation, then the initialized owners. Propagation reports
// unresolved obligations once, together with its owners (tryExpr).
func (c *ownershipChecker) releaseExit(node any, at source.Span, depth int) {
	if c.state == nil {
		return
	}
	_, propagation := node.(*syntax.TryExpr)
	for _, temp := range slices.Backward(c.arguments) {
		// One value is abandoned once, whichever exits leave past it.
		first := !c.abandoned[temp.value]
		if !c.solvingLoop {
			c.abandoned[temp.value] = true
		}
		switch {
		case !first:
		case temp.obligation == pendingArgumentResult:
			c.report("RESULT.0001", bodySpan(temp.value), "an exit abandons this evaluated value with a pending Result")
		case temp.obligation == unknownArgumentResult && !propagation:
			// E31: a possibly present Result is pending.
			c.report("RESULT.0001", bodySpan(temp.value), "an exit abandons this evaluated value with a possibly pending Result")
		}
		c.recordCleanup(node, Cleanup{Span: at, Type: c.info.Types[temp.value], Value: temp.value})
	}
	// O37: an exit inside a full expression ends its pending temporaries.
	for _, temp := range slices.Backward(c.fullTemps) {
		if !propagation || c.mixed(temp) != nil {
			c.checkFullTempResult(temp, at)
		}
		c.recordCleanup(node, Cleanup{Span: at, Type: c.info.Types[temp], Value: temp})
	}
	c.releaseOwners(node, at, depth)
}

// E4, O37: a mixed temporary can reach cleanup on several paths. Report
// its obligation once at its source, including on propagation.
func (c *ownershipChecker) checkFullTempResult(temp syntax.Expr, at source.Span) {
	status := c.tempResult(temp)
	if c.mixed(temp) != nil {
		if status == noArgumentResult || c.solvingLoop || c.abandoned[temp] {
			return
		}
		c.abandoned[temp] = true
		at = bodySpan(temp)
	}
	c.checkCleanupResult(status, at)
}

// E4, E5, F2, E31: ending ownership cannot silently discharge a Result
// inside the value, also one that is only possibly present.
func (c *ownershipChecker) checkCleanupResult(status argumentResult, at source.Span) {
	switch status {
	case pendingArgumentResult:
		c.report("RESULT.0001", at, "cleanup would abandon a pending Result")
	case unknownArgumentResult:
		c.report("RESULT.0001", at, "cleanup would abandon a possibly pending Result")
	}
}

// E5, O34: replacing a value checks its Result obligations whether or
// not it needs cleanup.
func (c *ownershipChecker) replace(s *syntax.AssignStmt) {
	if c.state != nil && s.Op == "=" && (HasCleanup(c.info.Types[s.Target]) || ownsResult(c.info.Types[s.Target])) {
		if ownsResult(c.info.Types[s.Target]) {
			status := resultFromState(c.state[c.rootObject(s.Target)])
			if part, known := c.replacedResult(s.Target); known {
				// The replaced part's own obligation, when it is known.
				status = part
			} else if array, indexed := c.rangeStore(s); indexed {
				status = array.result(c.state, rangeCurrent)
			}
			if c.borrowed[c.rootObject(s.Target)] {
				status = receivedResult(c.info.Types[s.Target])
			}
			c.checkCleanupResult(status, s.Sp)
		}
		c.recordCleanup(s, Cleanup{Span: s.Sp, Type: c.info.Types[s.Target], Value: s.Target})
	}
}

type ignoredMatchCleanup struct{ pattern syntax.Pattern }

// F1, O23: an ignored payload in an owned match still has an owner. The
// chosen variant edge releases it before entering the arm.
func (c *ownershipChecker) ignoredCleanup(subject syntax.Expr, pats []syntax.Pattern) {
	key := matchKey(c.info, subject)
	for _, pat := range pats {
		if key != "" && !matchPatternKey(pat, key) {
			continue
		}
		node := ignoredMatchCleanup{pat}
		switch pat := pat.(type) {
		case *syntax.WildPat:
			c.recordCleanup(node, Cleanup{Span: pat.Sp, Type: c.info.Types[subject], Variant: -1})
		case *syntax.VariantPat:
			v, ok := c.info.Uses[pat.Head.Segs[len(pat.Head.Segs)-1]].(*VariantObj)
			if !ok || len(pat.Bindings) != variantArity(v) {
				continue
			}
			payload, same := variantPayload(v, c.info.Types[subject])
			if !same {
				continue
			}
			for j, id := range slices.Backward(pat.Bindings) {
				if id.Name != "_" {
					continue
				}
				if !genericVariant(v) {
					payload = v.Variant.Payloads[j]
				}
				c.recordCleanup(node, Cleanup{Span: id.Sp, Type: payload, Variant: v.Variant.Index, Position: j})
			}
		}
	}
}

func (p CleanupPlan) IgnoredPattern(pat syntax.Pattern) []Cleanup {
	return p.Edges[ignoredMatchCleanup{pat}]
}

// O7: only reaching edges participate, and only O34 types require
// uniform initialization at the join.
func (c *ownershipChecker) join(at, leftAt, rightAt source.Span, a, b ownershipState) ownershipState {
	if !c.solvingLoop && a != nil && b != nil {
		for _, owner := range c.owners {
			if owner.task != nil || owner.value != nil || !HasCleanup(owner.typ) {
				continue
			}
			left, right := a[owner.obj].flags, b[owner.obj].flags
			const mask = ownershipInitialized | ownershipMoved
			if left&mask == ownershipInitialized && right&mask == ownershipMoved ||
				left&mask == ownershipMoved && right&mask == ownershipInitialized {
				initialized, moved := leftAt, rightAt
				if left&mask == ownershipMoved {
					initialized, moved = moved, initialized
				}
				c.mixedOwner(owner, at, initialized, moved)
			}
		}
	}
	return joinOwnership(a, b)
}

func (c *ownershipChecker) mixedOwner(owner cleanupOwner, at, initialized, moved source.Span) {
	d := diag.At("OWN.0005", diag.Error, at, fmt.Sprintf("%s is initialized on one incoming edge and moved on another", owner.id.Name))
	d.Related = []diag.Related{
		{Role: "initialized_edge", Span: diag.FromSource(initialized)},
		{Role: "uninitialized_edge", Span: diag.FromSource(moved)},
	}
	c.diagnostics = append(c.diagnostics, d)
}

// The fixed point carries differences from the first entry and a back
// edge even if the final reporting walk cannot read the mixed binding.
func (c *ownershipChecker) checkLoopHead(at, body source.Span, entry, head ownershipState) {
	if c.solvingLoop {
		return
	}
	for _, owner := range c.owners {
		const mask = ownershipInitialized | ownershipMoved
		if owner.task != nil || owner.value != nil || !HasCleanup(owner.typ) {
			continue
		}
		if start := entry[owner.obj].flags & mask; start != mask && head[owner.obj].flags&mask == mask {
			first, back := at, body
			if start == ownershipMoved {
				first, back = back, first
			}
			c.mixedOwner(owner, at, first, back)
		}
	}
}

// O36, F1, O37: a conditional read in place whose arms are a place on some
// paths and an owned value on others. Where allowMixed establishes its
// cleanup edge, its owned value is released only on the paths that made
// it (CleanupPlan.Mixed).
func (c *ownershipChecker) checkCleanupArms(e syntax.Expr, at source.Span) {
	e = ungroupOwnership(e)
	owned := c.mixedOwned(e)
	if owned == nil {
		return
	}
	if !c.mixedOK[e] {
		c.report(UnsupportedCode, at, "borrowing an arm result that can be a place or an owned value not supported in stage 0")
		return
	}
	if c.mixedInner[e] {
		return // the outermost conditional carries the flag
	}
	if c.cleanup.Mixed == nil {
		c.cleanup.Mixed = make(map[syntax.Expr][]syntax.Expr)
	}
	c.cleanup.Mixed[e] = owned
}

// mixedLeaves lists the value-producing leaves of a conditional's selected
// arms, through nested conditionals.
func (c *ownershipChecker) mixedLeaves(e syntax.Expr) []syntax.Expr {
	arms, ok := selectedArms(c.info, c.excluded, e)
	if !ok {
		return []syntax.Expr{ungroupOwnership(e)}
	}
	var leaves []syntax.Expr
	for _, arm := range arms {
		if !c.typed(arm) || c.info.Types[arm] == bodyNever {
			continue
		}
		leaves = append(leaves, c.mixedLeaves(arm)...)
	}
	return leaves
}

// mixedOwned returns the owned leaves of a conditional with cleanup whose
// leaves are both places and owned values, nil for any other expression.
func (c *ownershipChecker) mixedOwned(e syntax.Expr) []syntax.Expr {
	if !HasCleanup(c.info.Types[e]) {
		return nil
	}
	return c.placeOrOwned(e)
}

// placeOrOwned returns the owned leaves of a conditional whose leaves are
// both places and owned values, whatever its type: the owned path's
// storage ends where the conditional's value ends, with or without
// cleanup (O37, S14; T156). Nil for any other expression.
func (c *ownershipChecker) placeOrOwned(e syntax.Expr) []syntax.Expr {
	if _, ok := selectedArms(c.info, c.excluded, e); !ok {
		return nil
	}
	var owned []syntax.Expr
	borrows := false
	for _, leaf := range c.mixedLeaves(e) {
		if c.matchBorrows(leaf) {
			borrows = true
		} else {
			owned = append(owned, leaf)
		}
	}
	if !borrows || len(owned) == 0 {
		return nil
	}
	return owned
}

// allowMixed establishes a cleanup edge for a conditional read where its
// value ends. It reports whether the selected paths can yield either an
// owned value or a place (O36, O37).
func (c *ownershipChecker) allowMixed(e syntax.Expr) bool {
	if !HasCleanup(c.info.Types[e]) {
		return false
	}
	c.allowMixedArms(e, false)
	return c.mixedOwned(ungroupOwnership(e)) != nil
}

// G30: nested value arms share the cleanup edge during checking, including
// arms the controlling value skips. Only selected leaves feed the cleanup plan.
func (c *ownershipChecker) allowMixedArms(e syntax.Expr, nested bool) {
	e = ungroupOwnership(e)
	switch e := e.(type) {
	case *syntax.IfExpr:
		c.allowMixedArms(e.Then, true)
		c.allowMixedArms(e.Else, true)
	case *syntax.MatchExpr:
		for _, arm := range e.Arms {
			c.allowMixedArms(arm.Value, true)
		}
	default:
		return
	}
	if c.mixedOK == nil {
		c.mixedOK, c.mixedInner = make(map[syntax.Expr]bool), make(map[syntax.Expr]bool)
	}
	c.mixedOK[e], c.mixedInner[e] = true, nested
}

// mixed returns the owned arms of a mixed conditional admitted at v.
func (c *ownershipChecker) mixed(v syntax.Expr) []syntax.Expr {
	return c.cleanup.Mixed[ungroupOwnership(v)]
}

// E4, E5, O36, O37: a value read where it ends (a discard, or a read
// argument at call return) abandons the obligations of its owned arms; a
// place arm contributes none of its own. A mixed cleanup arm is reported
// by checkCleanupArms, and only an owned value is cleaned up here.
func (c *ownershipChecker) endValue(node any, v syntax.Expr, at source.Span, checkResult bool) {
	if owned := c.mixed(v); owned != nil {
		// T142, E4, O37: only the owned arms' values end here, each on
		// the path that made it.
		if checkResult {
			for _, arm := range owned {
				c.checkCleanupResult(c.argumentResult(arm), at)
			}
		}
		c.recordCleanup(node, Cleanup{Span: at, Type: c.info.Types[v], Value: v})
		return
	}
	borrows := c.matchBorrows(v)
	if checkResult && (!borrows || !HasCleanup(c.info.Types[v])) {
		c.checkCleanupResult(c.argumentResult(v), at)
	}
	if !borrows {
		c.recordCleanup(node, Cleanup{Span: at, Type: c.info.Types[v], Value: v})
	}
}

// E4, E5, O36: projecting a component of a fresh temporary reads that
// component in place; the whole temporary, every other component
// included, ends with the full expression.
func (c *ownershipChecker) endProjectedTemporary(base syntax.Expr) {
	if c.mixed(base) != nil {
		// O36, O37: address lowering evaluates the ungrouped conditional.
		base = ungroupOwnership(base)
	} else if c.matchBorrows(base) {
		return
	}
	if HasCleanup(c.info.Types[base]) {
		switch ungroupOwnership(base).(type) {
		case *syntax.SelectExpr, *syntax.IndexExpr:
			return // the temporary this projects is the one that ends
		}
		if c.conditional > 0 {
			// O36, O37, I2: the full expression can finish on a path
			// that never made this temporary (CleanupPlan.Conditional).
			if c.cleanup.Conditional == nil {
				c.cleanup.Conditional = make(map[syntax.Expr]bool)
			}
			c.cleanup.Conditional[base] = true
		}
		if !slices.Contains(c.fullTemps, base) {
			c.fullTemps = append(c.fullTemps, base)
		}
		return
	}
	c.checkCleanupResult(c.tempResult(base), bodySpan(base))
}

// MatchEnd keys the edge after a match statement's arms, where the owned
// value of a mixed subject ends (O36, O37, T153).
type MatchEnd struct{ Subject syntax.Expr }

// SpawnArguments stands for a spawn's argument list, evaluated only after
// a successful reservation; FullExpression{SpawnArguments{s}} keys the edge
// after dispatch on that path (H2, O37, T153).
type SpawnArguments struct{ Spawn *syntax.SpawnStmt }

// FullExpression keys the cleanup edge at the end of a full expression:
// a statement's expression, or a statement's condition or subject.
type FullExpression struct{ Node any }

// endFull ends, in reverse creation order, the temporaries read in place
// since depth: the whole of each is released, its obligations checked
// (O22, O37, E4, E5).
func (c *ownershipChecker) endFull(node any, depth int) {
	if depth > len(c.fullTemps) {
		depth = len(c.fullTemps)
	}
	for i := len(c.fullTemps) - 1; i >= depth; i-- {
		temp := c.fullTemps[i]
		if c.state != nil {
			c.checkFullTempResult(temp, bodySpan(temp))
			c.recordCleanup(FullExpression{node}, Cleanup{Span: bodySpan(temp), Type: c.info.Types[temp], Value: temp})
		}
	}
	c.fullTemps = c.fullTemps[:depth]
}
