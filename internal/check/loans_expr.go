package check

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

func (c *loanWalk) take(e syntax.Expr) loanSlot {
	v := c.expr(e, false)
	if v != 0 && !bodyCopies(c.info.Types[e]) {
		c.emit(loanEvent{at: bodySpan(e), uses: []loanSlot{v}, escape: v})
	}
	return v
}

// I1, I5, E27, O12: evaluate operands left to right. Every slot an
// earlier operand holds (its value and the loan it acquired) is used by
// each event of the later operands, so it stays live on an edge that
// leaves a later operand by return, break, continue or `?`, and that
// exit ends it (finishTasks), as a reservation or an iteration loan is
// held. Each operand returns the slots it holds.
func (c *loanWalk) operands(n int, operand func(int) []loanSlot) {
	depth := len(c.tasks)
	for i := range n {
		for _, slot := range operand(i) {
			if slot != 0 {
				c.tasks = append(c.tasks, slot)
			}
		}
	}
	c.tasks = c.tasks[:depth]
}

// I1, I2, O36: emit expression events in evaluation order and retain
// the places of value-producing arms. placeOnly defers the final access
// to the enclosing projection or call argument.
func (c *loanWalk) expr(e syntax.Expr, placeOnly bool) loanSlot {
	if len(c.tails) == 0 || !c.typed(e) {
		return 0
	}
	at, out := bodySpan(e), c.slot()
	switch e := e.(type) {
	case *syntax.ParenExpr:
		return c.expr(e.X, placeOnly)
	case *syntax.PathExpr:
		c.path(e, out, placeOnly)
	case *syntax.Lit:
		if e.Kind == "text" {
			c.define(out, at, nil, func(loanState) loanRefs {
				return loanRefs{{root: loanStatic, kind: loanView}: {}}
			})
		} else {
			c.temporary(out, at)
		}
	case *syntax.UnitExpr:
		c.temporary(out, at)
	case *syntax.IndexExpr:
		c.index(e, out, placeOnly)
	case *syntax.SelectExpr:
		c.field(e, out, placeOnly)
	case *syntax.MoveExpr:
		c.move(e, out)
	case *syntax.TryExpr:
		c.tryExpr(e, out)
	case *syntax.UnaryExpr:
		c.expr(e.X, false)
		c.temporary(out, at)
	case *syntax.BinaryExpr:
		c.binary(e)
		c.temporary(out, at)
	case *syntax.ArrayExpr:
		c.array(e, out)
	case *syntax.CallExpr:
		if task := calledTask(c.info, e); task != nil {
			slot, result := c.objectSlot(task), c.info.Types[e]
			if result == bodyNever {
				// T24, H3, H9: the loan stays live through the join,
				// and no successor receives a result or released loan.
				c.joinTask(slot, e.Sp, 0, nil)
				c.tails = nil
				return 0
			}
			c.joinTask(slot, e.Sp, out, result)
			break
		}
		if _, ok := c.object(e.Fun).(*TypeObj); ok {
			c.construct(e, out)
			break
		}
		fun := c.expr(e.Fun, false)
		f, _ := c.info.Types[e.Fun].(*types.Func)
		values := c.call(e.Sp, e.Args, f, c.object(e.Fun), fun, c.info.Types[e], out)
		if b, ok := c.object(e.Fun).(*Builtin); ok && b.Name() == "fill" && len(values) == 2 {
			c.fillViews(e, values[1])
		}
	case *syntax.TypedCallExpr:
		if b, ok := c.info.Uses[e.Head].(*Builtin); ok {
			params := make([]types.Param, len(e.Args))
			for i := range params {
				params[i].Mode = typedIntrinsicMode(b.Name(), i)
			}
			c.call(e.Sp, e.Args, &types.Func{Params: params}, b, 0, c.info.Types[e], out)
		}
	case *syntax.IfExpr:
		c.branch(e.Cond, false, func() {
			if !c.armExcluded(e.Then) {
				c.copyExpr(out, e.Then, placeOnly)
			}
		}, func() {
			if e.Else == nil || !c.armExcluded(e.Else) {
				c.copyExpr(out, e.Else, placeOnly)
			}
		})
	case *syntax.MatchExpr:
		c.match(e.Subject, false, len(e.Arms), func(i int) []syntax.Pattern { return e.Arms[i].Pats }, func(i int, pats []syntax.Pattern, subject loanSlot) {
			arm := e.Arms[i]
			if c.armExcluded(arm) {
				return
			}
			c.arm(pats, subject, arm.Sp, func() { c.copyExpr(out, arm.Value, placeOnly) })
		})
	case *syntax.ArmReturn:
		c.returnValue(e.Value, e.Sp)
	case *syntax.ArmBreak:
		c.loopExit(e.Sp, false)
	case *syntax.ArmContinue:
		c.loopExit(e.Sp, true)
	}
	return out
}

// E2, O19, O22: the Err edge returns the original error and leaves the
// function. Only views in the active payload flow down either edge.
func (c *loanWalk) tryExpr(e *syntax.TryExpr, out loanSlot) {
	value := c.take(e.X)
	entry := c.tails
	constructor := resultConstructor(c.info, e.X)
	if constructor != "Ok" {
		err := c.slot()
		c.define(err, e.Sp, []loanSlot{value}, func(in loanState) loanRefs { return loanProject(in[value], "Err") })
		c.emit(loanEvent{at: e.Sp, uses: []loanSlot{err}, result: err})
		c.finishTasks(0, e.Sp)
		c.dropLocals(0, e.Sp)
	}
	if constructor == "Err" || c.info.Types[e] == bodyNever {
		c.tails = nil
		return
	}
	c.tails = entry
	c.define(out, e.Sp, []loanSlot{value}, func(in loanState) loanRefs {
		refs := loanProject(in[value], "Ok")
		if _, view := c.info.Types[e].(*types.View); !view {
			refs[loanRef{kind: loanTemporary}] = struct{}{}
		}
		return refs
	})
}

func (c *loanWalk) temporary(out loanSlot, at source.Span) {
	c.define(out, at, nil, func(loanState) loanRefs { return loanRefs{{kind: loanTemporary}: {}} })
}

func matchKey(info *Info, e syntax.Expr) string {
	if value, known := knownBool(info, e); known {
		return strconv.FormatBool(value)
	}
	if v := matchKnownVariant(info, e); v != nil {
		return v.Name()
	}
	if key, known := info.ConstantKeys[ungroupOwnership(e)]; known {
		return key // G30, I19: a subject established by constant evaluation
	}
	switch e := ungroupOwnership(e).(type) {
	case *syntax.UnitExpr:
		return "()" // S16: the unit pattern
	case *syntax.Lit:
		if e.Kind == "char" {
			return matchLiteralKey(e, false)
		}
	}
	return matchIntegerKey(e)
}

func matchIntegerKey(e syntax.Expr) string {
	neg := false
	if u, ok := ungroupOwnership(e).(*syntax.UnaryExpr); ok && u.Op == "-" {
		e, neg = u.X, true
	}
	if l, ok := ungroupOwnership(e).(*syntax.Lit); ok && l.Kind == "int" {
		return matchLiteralKey(l, neg)
	}
	return ""
}

// matchLiteralKey is the one key of a literal pattern or subject, by its
// value (S16, Y24): an integer's value whatever its base, separators and
// suffix; a char's scalar value whatever its escape; a Boolean's value.
// Selection (matchKey, matchShadowed, ArmUnselected) and coverage share it.
func matchLiteralKey(l *syntax.Lit, neg bool) string {
	switch l.Kind {
	case "int":
		n, _ := lit.Int(l.Text)
		if n == nil {
			return ""
		}
		if neg {
			n.Neg(n)
		}
		return n.String()
	case "char":
		return fmt.Sprintf("'%d", lit.Char(l.Text))
	case "bool":
		return strconv.FormatBool(l.Text == "true")
	}
	return ""
}

func matchPatternKey(p syntax.Pattern, key string) bool {
	switch p := p.(type) {
	case *syntax.WildPat:
		return true
	case *syntax.LitPat:
		return matchLiteralKey(p.Lit, p.Neg) == key
	case *syntax.VariantPat:
		return p.Head.Segs[len(p.Head.Segs)-1].Name == key
	case *syntax.UnitPat:
		return key == "()"
	}
	return false
}

func (c *loanWalk) copyExpr(out loanSlot, e syntax.Expr, placeOnly bool) {
	slot := c.expr(e, placeOnly)
	c.define(out, bodySpan(e), []loanSlot{slot}, func(in loanState) loanRefs { return in[slot] })
}

func (c *loanWalk) path(e *syntax.PathExpr, out loanSlot, placeOnly bool) {
	obj := c.object(e)
	switch obj := obj.(type) {
	case *Func:
		c.temporary(out, e.Sp) // T25, Q-R: a named function value may be lent for the call.
	case *Const:
		c.define(out, e.Sp, nil, func(loanState) loanRefs {
			refs := loanTypedRefs(obj.Type, loanStatic)
			if refs == nil {
				refs = make(loanRefs)
			}
			refs[loanRef{root: loanStatic}] = struct{}{}
			return refs
		})
	case *Local, *Param:
		slot := c.objectSlot(obj)
		uses := []loanSlot{slot}
		var rootSlot loanSlot = -1
		source := c.splitSources[obj]
		if source.root != nil {
			// O15, O20: a half used whole carries the array's current
			// element views, at indices relative to the half.
			rootSlot = c.objectSlot(source.root)
			uses = append(uses, rootSlot)
		}
		places := func(in loanState) loanRefs {
			if borrowed := loanPlace(in[slot]); len(borrowed) != 0 {
				return borrowed
			}
			kind := loanStorage
			if param, ok := obj.(*Param); ok && param.Mode != syntax.NoMode {
				kind = loanBorrowed
			}
			return loanRefs{{root: obj, kind: kind}: {}}
		}
		event := loanEvent{
			at: e.Sp, uses: uses, def: out, access: loanShared,
			value: func(in loanState) loanRefs {
				refs := loanComponents(in[slot])
				maps.Copy(refs, places(in))
				if rootSlot >= 0 {
					maps.Copy(refs, loanWrap(source.sequenceViews(in[rootSlot]), "@"))
				}
				return refs
			},
		}
		if !placeOnly {
			event.places = places
		}
		c.emit(event)
	}
}

func (c *loanWalk) index(e *syntax.IndexExpr, out loanSlot, placeOnly bool) {
	if e.Index == nil {
		c.wholeSequence(e.X, e.Sp, out, loanView, placeOnly)
		return
	}
	base := c.expr(e.X, true)
	c.expr(e.Index, false)
	places := func(in loanState) loanRefs { return loanBacking(in[base]) }
	event := loanEvent{at: e.Sp, uses: []loanSlot{base}, def: out, access: loanShared}
	if !placeOnly {
		event.places = places
	}
	part := loanIndexPart(e.Index)
	var rootSlot loanSlot = -1
	source := c.splitSource(e.X)
	if source.root != nil {
		rootSlot = c.objectSlot(source.root)
		event.uses = append(event.uses, rootSlot)
	}
	event.value = func(in loanState) loanRefs {
		refs := loanProject(in[base], part)
		if rootSlot >= 0 {
			index, _ := source.indexPart(part)
			maps.Copy(refs, loanProject(source.arrayViews(in[rootSlot]), index))
		}
		if _, view := c.info.Types[e.X].(*types.View); view {
			refs = loanViewElement(in[base], part, c.info.Types[e])
		}
		for ref := range places(in) {
			if ref.kind == loanView {
				ref.kind = loanViewPlace
			}
			refs[ref] = struct{}{}
		}
		if _, temp := in[base][loanRef{kind: loanTemporary}]; temp {
			refs[loanRef{kind: loanTemporary}] = struct{}{}
		}
		return refs
	}
	c.emit(event)
}

// O18, S14: a whole-sequence view and a direct traversal both track
// the sequence's backing place and the views its elements contain.
func (c *loanWalk) wholeSequence(x syntax.Expr, at source.Span, out loanSlot, kind loanKind, placeOnly bool) {
	base := c.expr(x, true)
	places := func(in loanState) loanRefs { return loanBacking(in[base]) }
	event := loanEvent{at: at, uses: []loanSlot{base}, def: out, access: loanShared}
	if !placeOnly {
		event.places = places
	}
	event.value = func(in loanState) loanRefs {
		refs := make(loanRefs)
		for ref := range places(in) {
			backing := kind
			if kind == loanTraversal {
				// O12, O13, O21: traversing through a loan keeps that
				// loan alive; an explicit view retains its own trigger.
				switch ref.kind {
				case loanView, loanViewPlace:
					backing = loanView
				case loanBorrowed, loanBinder, loanSplit:
					backing = loanTraversalReborrow
				}
			}
			ref.kind = backing
			refs[ref] = struct{}{}
		}
		maps.Copy(refs, loanWrap(c.sequenceContents(x, in[base]), "@"))
		return refs
	}
	c.emit(event)
}

// loanIndexPart is the path component an index selects: a literal
// element, or any element.
func loanIndexPart(index syntax.Expr) string {
	if index, ok := ungroupOwnership(index).(*syntax.Lit); ok && index.Kind == "int" {
		if n, _ := lit.Int(index.Text); n != nil {
			return n.String()
		}
	}
	return "*"
}

// O13, O14: a field place is the part of its root's storage that the
// field selects; its value carries the views held in that field.
func (c *loanWalk) field(e *syntax.SelectExpr, out loanSlot, placeOnly bool) {
	base := c.expr(e.X, true)
	name := e.Name.Name
	places := func(in loanState) loanRefs {
		refs := make(loanRefs)
		for ref := range loanPlace(in[base]) {
			if ref.field == "" {
				ref.field = name
			} else {
				ref.field += "." + name
			}
			refs[ref] = struct{}{}
		}
		return refs
	}
	event := loanEvent{at: e.Sp, uses: []loanSlot{base}, def: out, access: loanShared}
	if !placeOnly {
		event.places = places
	}
	event.value = func(in loanState) loanRefs {
		refs := loanProject(in[base], name)
		maps.Copy(refs, places(in))
		if _, temp := in[base][loanRef{kind: loanTemporary}]; temp {
			refs[loanRef{kind: loanTemporary}] = struct{}{}
		}
		return refs
	}
	c.emit(event)
}

// O21: an explicit transfer invalidates the old storage place, even
// when the pointers or views in the transferred value keep their origins.
func (c *loanWalk) move(e *syntax.MoveExpr, out loanSlot) {
	slot := c.expr(e.Place, true)
	obj := c.object(e.Place)
	event := loanEvent{
		at: e.Sp, uses: []loanSlot{slot}, def: out,
		value: func(in loanState) loanRefs {
			refs := loanComponents(in[slot])
			refs[loanRef{kind: loanTemporary}] = struct{}{}
			return refs
		},
	}
	if !bodyCopies(c.info.Types[e]) {
		event.escape = slot
	}
	switch obj := obj.(type) {
	case *Local:
		event.kill = obj
	case *Param:
		if obj.Mode == syntax.NoMode {
			event.kill = obj
		}
	}
	c.emit(event)
}

// E25, O1: a fieldless enum copies implicitly and compares as a scalar,
// so its left operand is sampled before the right one is evaluated, as
// equality lowering compares it.
func fieldlessEnum(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok || n.Obj.Kind != types.EnumType {
		return false
	}
	for _, v := range n.Obj.Variants {
		if len(v.Payloads) != 0 {
			return false
		}
	}
	return true
}

func (c *loanWalk) binary(e *syntax.BinaryExpr) {
	if (e.Op == "==" || e.Op == "!=") && !fieldlessEnum(c.info.Types[e.X]) {
		switch c.info.Types[e.X].(type) {
		case *types.Array, *types.Named, *types.Option, *types.Result:
			// E27, O8, O12, I1: borrow the left place before evaluating the
			// right operand, and retain both loans until the comparison.
			sides := []syntax.Expr{e.X, e.Y}
			loans := make([]loanSlot, 2)
			c.operands(2, func(i int) []loanSlot {
				v := c.expr(sides[i], true)
				loans[i] = c.borrow(sides[i], bodySpan(sides[i]), v, loanShared)
				return []loanSlot{v, loans[i]}
			})
			c.emit(loanEvent{at: e.Sp, uses: loans})
			return
		}
	}
	if e.Op != "&&" && e.Op != "||" {
		sides := []syntax.Expr{e.X, e.Y}
		c.operands(2, func(i int) []loanSlot { return []loanSlot{c.expr(sides[i], false)} })
		return
	}
	c.expr(e.X, false)
	if value, known := knownBool(c.info, e.X); known {
		if value == (e.Op == "&&") {
			c.expr(e.Y, false)
			return
		}
		// G9, G10: an operand the literal does not select is checked as
		// unselected code.
		c.unselectedArm(c.tails, func() { c.expr(e.Y, false) })
		return
	}
	skip := c.tails
	c.expr(e.Y, false)
	c.tails = append(c.tails, skip...)
}

func (c *loanWalk) array(e *syntax.ArrayExpr, out loanSlot) {
	elems := make([]loanSlot, len(e.Elems))
	c.operands(len(e.Elems), func(i int) []loanSlot {
		elems[i] = c.take(e.Elems[i])
		return elems[i : i+1]
	})
	c.define(out, e.Sp, elems, func(in loanState) loanRefs {
		refs := loanRefs{{kind: loanTemporary}: {}}
		if e.Repeat != nil {
			if a, ok := c.info.Types[e].(*types.Array); ok && a.Len != 0 {
				maps.Copy(refs, loanWrap(in[elems[0]], (loanIndices{end: a.Len}).part()))
			}
			return refs
		}
		for i, v := range elems {
			maps.Copy(refs, loanWrap(in[v], strconv.Itoa(i)))
		}
		return refs
	})
}

// I1, O12, O20: struct field initializers are taken in written order, and
// the struct holds the views of each initializer under its field.
func (c *loanWalk) construct(e *syntax.CallExpr, out loanSlot) {
	fields := make([]loanSlot, len(e.Fields))
	c.operands(len(e.Fields), func(i int) []loanSlot {
		fields[i] = c.take(e.Fields[i].Value)
		return fields[i : i+1]
	})
	c.define(out, e.Sp, fields, func(in loanState) loanRefs {
		refs := loanRefs{{kind: loanTemporary}: {}}
		for i, v := range fields {
			maps.Copy(refs, loanWrap(in[v], e.Fields[i].Name.Name))
		}
		return refs
	})
}

// I5, O8, O17: acquire each argument's loan before evaluating the next
// argument. The call itself uses every argument and every acquired loan.
// O37: a read loan of a temporary argument ends at the end of the call,
// except in the call whose value is returned: the function ends there, and
// a returned view of a temporary is reported once, as LOAN.0006 (D6).
func (c *loanWalk) call(at source.Span, args []*syntax.Arg, f *types.Func, target Object, fun loanSlot, result types.Type, out loanSlot) []loanSlot {
	if f == nil || len(f.Params) != len(args) {
		return nil
	}
	values := make([]loanSlot, len(args))
	uses := []loanSlot{fun}
	var shared []syntax.Expr
	c.operands(len(args), func(i int) []loanSlot {
		arg, mode, held := args[i], f.Params[i].Mode, len(uses)
		switch {
		case mode == syntax.NoMode && !arg.Write:
			values[i] = c.take(arg.X)
		case mode == syntax.Read && !arg.Write:
			values[i] = c.expr(arg.X, true)
			uses = append(uses, c.borrow(arg.X, arg.Sp, values[i], loanShared))
			shared = append(shared, arg.X)
		case mode == syntax.Write && arg.Write:
			owner := ownershipChecker{info: c.info}
			place := arg.X
			if wholeArrayPlace(place) {
				// O18: write a[..] borrows the array place itself, not a view of it.
				place = ungroupOwnership(place).(*syntax.IndexExpr).X
			}
			values[i] = c.expr(place, true)
			if owner.mutable(arg.X) {
				uses = append(uses, c.borrow(arg.X, arg.Sp, values[i], loanExclusive))
			}
		default:
			values[i] = c.expr(arg.X, false)
		}
		uses = append(uses, values[i])
		return uses[held:]
	})
	event := loanEvent{at: at, uses: uses, def: out}
	switch target := target.(type) {
	case *VariantObj:
		// T20, Y21: each payload is wrapped under its own position.
		event.value = func(in loanState) loanRefs {
			refs := make(loanRefs)
			for j, v := range values {
				maps.Copy(refs, loanWrap(in[v], loanPayloadKey(target.Name(), j, len(values))))
			}
			return refs
		}
	case *Builtin:
		event = c.intrinsic(event, target.Name(), args, values)
	default:
		contract := c.byFn[f]
		if base := c.info.obligationBase[f]; base != nil {
			contract = c.byFn[base] // A12, O19 (T143): the declared contract
		}
		if contract.valid {
			event.value = func(in loanState) loanRefs {
				if contract.static {
					return loanTypedRefs(result, loanStatic)
				}
				refs := make(loanRefs)
				i := contract.param
				// O14: a view derived from a field place covers that field only.
				for place := range loanResultOrigins(in[values[i]], args[i].X, f.Params[i]) {
					for ref := range loanTypedRefs(result, place.root) {
						ref.field = place.field
						ref.inlinePayload = place.inlinePayload
						refs[ref] = struct{}{}
					}
				}
				return refs
			}
		}
	}
	if _, view := result.(*types.View); !view {
		value := event.value
		event.value = func(in loanState) loanRefs {
			refs := loanRefs{{kind: loanTemporary}: {}}
			if value != nil {
				maps.Copy(refs, value(in))
			}
			return refs
		}
	}
	c.emit(event)
	if at == c.returned {
		return values
	}
	for i := len(shared) - 1; i >= 0; i-- {
		c.emit(loanEvent{at: loanEnd(at), kill: shared[i]})
	}
	return values
}

func loanArgumentBacking(refs loanRefs, expr syntax.Expr) loanRefs {
	backing := loanBacking(refs)
	// Q-R: a read parameter can lend a temporary on any reaching arm.
	if _, temp := refs[loanRef{kind: loanTemporary}]; temp {
		backing[loanRef{root: expr}] = struct{}{}
	}
	return backing
}

// O19: borrowing an aggregate permits a result to derive from its
// storage, or from a view already held in the incoming value. A plain
// parameter contributes the latter only.
func loanResultOrigins(refs loanRefs, expr syntax.Expr, param types.Param) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		switch {
		case ref.kind == loanView && !loanViewContents(ref.path):
			out[ref] = struct{}{}
		case ref.kind == loanView && param.Mode != syntax.NoMode && loanContainsSequence(param.Type, make(map[*types.TypeName]bool)):
			// O19 (T142): a view held in a lent sequence derives from
			// that parameter too; the result keeps its referent alive.
			out[loanRef{root: ref.root, kind: loanView, field: ref.field, inlinePayload: ref.inlinePayload}] = struct{}{}
		}
	}
	if _, view := param.Type.(*types.View); !view && param.Mode != syntax.NoMode &&
		(!loanContainsView(param.Type) || loanContainsSequence(param.Type, make(map[*types.TypeName]bool))) {
		maps.Copy(out, loanArgumentBacking(refs, expr))
	}
	return out
}

func loanContainsSequence(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Array, *types.Slice:
		return true
	case *types.Option:
		return loanContainsSequence(t.Elem, active)
	case *types.Result:
		return loanContainsSequence(t.Ok, active) || loanContainsSequence(t.Err, active)
	case *types.Named:
		if !active[t.Obj] {
			active[t.Obj] = true
			defer delete(active, t.Obj)
			for _, v := range t.Obj.Variants {
				for _, p := range v.Payloads {
					if loanContainsSequence(p, active) {
						return true
					}
				}
			}
		}
	}
	return t == types.Typ[types.Text]
}

func loanViewElement(refs loanRefs, part string, t types.Type) loanRefs {
	if contents := loanProject(refs, "@"); len(contents) != 0 {
		return loanProject(contents, part)
	}
	out := make(loanRefs)
	for ref := range loanBacking(refs) {
		maps.Copy(out, loanTypedRefs(t, ref.root))
	}
	return out
}

func (c *loanWalk) borrow(expr syntax.Expr, at source.Span, v loanSlot, mode loanKind) loanSlot {
	out := c.slot()
	places := func(in loanState) loanRefs { return loanArgumentBacking(in[v], expr) }
	c.emit(loanEvent{
		at: at, uses: []loanSlot{v}, def: out, places: places, access: mode,
		value: func(in loanState) loanRefs { return loanRetag(places(in), mode) },
	})
	return out
}

func (c *loanWalk) intrinsic(e loanEvent, name string, args []*syntax.Arg, values []loanSlot) loanEvent {
	switch name {
	case "checked_slice":
		// B7, K6, O36, O37, I5: the argument borrow ends at the
		// call, but a fresh source supplies the derived view's storage
		// through the enclosing full expression.
		temp := loanSliceTemp{args[0].X}
		c.sliceTemps = append(c.sliceTemps, temp)
		e.value = func(in loanState) loanRefs {
			backing := loanBacking(in[values[0]])
			if _, fresh := in[values[0]][loanRef{kind: loanTemporary}]; fresh {
				backing[loanRef{root: temp}] = struct{}{}
			}
			refs := loanRetag(backing, loanView)
			contents := c.sequenceContents(args[0].X, in[values[0]])
			for ref := range contents {
				// A checked slice can shift the logical index.
				if _, rest, ok := strings.Cut(ref.path, "/"); ok {
					ref.path = "@/*/" + rest
					refs[ref] = struct{}{}
				}
			}
			return loanWrap(refs, "Some")
		}
	case "validate_utf8":
		// T14, K7: the text view keeps the storage of the validated bytes.
		e.value = func(in loanState) loanRefs {
			return loanWrap(loanRetag(loanArgumentBacking(in[values[0]], args[0].X), loanView), "Some")
		}
	case "copy":
		// O2, O3: a copy holds the views of its source, which keeps the
		// loans of those views live through the copy's uses.
		e.value = func(in loanState) loanRefs { return maps.Clone(in[values[0]]) }
	case "raw_data":
		// A30: keep origin metadata in the pointer without keeping the
		// source view live through the pointer's uses. A payload bound
		// from a named place is lowered at that place (T152).
		e.rawData = values[0]
		e.value = func(in loanState) loanRefs {
			return loanRetag(loanBacking(in[values[0]]), loanPointer)
		}
	case "raw_read_bytes":
		// A29: an unproven pointer grants a view limited to this
		// invocation. In-language pointer provenance survives copies.
		e.value = func(in loanState) loanRefs {
			refs := loanPointerOrigins(in[values[0]])
			if len(refs) == 0 {
				return loanRefs{{root: loanInvocation, kind: loanView}: {}}
			}
			return loanRetag(refs, loanView)
		}
	case "raw_store":
		e.access = loanExclusive
		e.places = func(in loanState) loanRefs { return loanPointerOrigins(in[values[0]]) }
	}
	return e
}

func loanPointerOrigins(refs loanRefs) loanRefs {
	out := make(loanRefs)
	for ref := range refs {
		if ref.path == "" && ref.kind == loanPointer {
			out[ref] = struct{}{}
		}
	}
	return out
}

// O15, O20: a split name carries the array's projected component path.
func (c *loanWalk) splitSource(e syntax.Expr) splitSource {
	return c.splitSources[c.object(e)]
}

// B7, S14: arrays carry elements directly. Views and tracked halves
// describe borrowed storage and keep the element views under @.
func (c *loanWalk) sequenceContents(e syntax.Expr, refs loanRefs) loanRefs {
	if _, view := c.info.Types[e].(*types.View); view || c.splitSource(e).root != nil {
		return loanProject(refs, "@")
	}
	return refs
}

// fillViews records, for fill(write place, value) over elements that hold
// views, the value's views as every element of the place's root, at any
// depth (K9, O20): a weak update through fieldPath, as an element store.
func (c *loanWalk) fillViews(e *syntax.CallExpr, value loanSlot) {
	place := e.Args[0].X
	if source := c.splitSource(place); source.root != nil {
		// O15, O20 (T142): filling a split half stores into its range
		// of the original array.
		if s, ok := c.info.Types[place].(*types.Slice); ok && loanContainsView(s.Elem) {
			c.storeViews(e.Sp, source.root, strings.Join(source.elementPath(source.indices.part(), nil), "/"), value)
		}
		return
	}
	if !wholeArrayPlace(place) {
		return
	}
	place = ungroupOwnership(place).(*syntax.IndexExpr).X
	array, ok := c.info.Types[place].(*types.Array)
	if !ok || !loanContainsView(array.Elem) {
		return
	}
	var root Object
	var parts []string
	if path, ok := ungroupOwnership(place).(*syntax.PathExpr); ok {
		root = c.object(path)
	} else {
		root, parts, _ = c.fieldPath(place)
	}
	if root == nil {
		return
	}
	c.storeViews(e.Sp, root, strings.Join(append(parts, (loanIndices{end: array.Len}).part()), "/"), value)
}

// storeViews adds value's views to root's at the path prefix (K9, O20).
func (c *loanWalk) storeViews(at source.Span, root Object, prefix string, value loanSlot) {
	slot := c.objectSlot(root)
	c.emit(loanEvent{at: at, uses: []loanSlot{slot, value}, def: slot, value: func(in loanState) loanRefs {
		refs := maps.Clone(in[slot])
		if refs == nil {
			refs = make(loanRefs)
		}
		maps.Copy(refs, loanWrap(in[value], prefix))
		return refs
	}})
}
