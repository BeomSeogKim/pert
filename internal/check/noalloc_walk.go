package check

import (
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// C3: the stage-0 subset uses resolved syntax before typed IR is available.
type noallocWalk struct {
	node        *noallocNode
	info        *Info
	byFunc      map[*Func]*noallocNode
	excluded    map[any]bool // G10, C3: arms excluded from the target's checking
	flow        *completionWalk
	dead        bool // C3, G30: check C6 even where execution cannot reach
	callbacks   *noallocCallbacks
	conversions *[]*noallocConversion
	bound       map[*Local]noallocBinding
}

type noallocBinding struct {
	fn         *Func
	conversion *noallocConversion
}

// binding resolves an immutable local initialized by a free function name,
// through grouping parentheses at the use (C32).
func (w *noallocWalk) binding(e syntax.Expr) noallocBinding {
	p, ok := ungroupOwnership(e).(*syntax.PathExpr)
	if !ok {
		return noallocBinding{}
	}
	local, ok := w.path(p.Path).(*Local)
	if !ok {
		return noallocBinding{}
	}
	return w.bound[local]
}

// noallocConversion is one conversion of a function value to a @noalloc
// type: where, in which function, and the functions it forms.
type noallocConversion struct {
	span       source.Span
	from       *noallocNode
	funcs      []*noallocNode
	formed     []*noallocNode // candidates reached at run time (C3, C48)
	group      *noallocCallbackType
	namedCalls []noallocCall // C32 uses of a binding initialized by this conversion
	// opaque marks a source with a value leaf that is not a function name:
	// a binding, parameter, field, call result or element, whose functions
	// are not tracked, so it carries no C6 evidence (T148, R13-delta 1).
	opaque bool
}

// namedLeaves reports whether every value leaf of e, through parentheses
// and the selected arms of conditionals, names a function (C6, T148).
func (w *noallocWalk) namedLeaves(e syntax.Expr) bool {
	if t := w.info.Types[e]; t == bodyNever {
		return true // a diverging arm supplies no value
	}
	if arms, ok := selectedArms(w.info, w.excluded, e); ok {
		for _, arm := range arms {
			if !w.namedLeaves(arm) {
				return false
			}
		}
		return true
	}
	p, ok := ungroupOwnership(e).(*syntax.PathExpr)
	if !ok {
		return false
	}
	_, named := w.path(p.Path).(*Func)
	return named || w.binding(p).fn != nil
}

func (w *noallocWalk) body() {
	if ext, ok := w.node.fn.Decl.(*syntax.ExternDecl); ok {
		// C8, C52: the foreign declaration is the source of its guarantee.
		if text, ok := basis(ext.Attrs, "assume_noalloc"); ok && text != "" {
			w.assumedSite(ext.Sp, text)
		} else {
			w.site(ext.Sp, noallocUnknown)
		}
		return
	}
	fn := w.node.fn.Fn
	w.block(fn.Body)
}

func (w *noallocWalk) site(span source.Span, status noallocStatus) {
	if !w.dead {
		w.node.sites = append(w.node.sites, noallocSite{span: span, status: status})
	}
}

func (w *noallocWalk) assumedSite(span source.Span, basis string) {
	w.node.sites = append(w.node.sites, noallocSite{span: span, status: noallocTrustDependent, basis: basis})
}

func (w *noallocWalk) path(p *syntax.Path) Object {
	return w.info.Uses[p.Segs[len(p.Segs)-1]]
}

// C4, C7, B8 and chapter 09: use resolved call targets and intrinsic summaries.
func (w *noallocWalk) call(obj Object, span source.Span) {
	if w.dead {
		return
	}
	switch obj := obj.(type) {
	case *Func:
		if callee := w.byFunc[obj]; callee != nil {
			callee.callers = append(callee.callers, noallocCall{from: w.node, span: span})
			return
		}
	case *VariantObj, *TypeObj:
		return // value construction, with field and payload expressions checked separately
	case *Builtin:
		if obj.Kind == BuiltinFunc {
			status := intrinsicNoalloc(obj.Name())
			switch status {
			case noallocTrustDependent:
				// A11, C52: the primitive call relies on its enclosing obligation.
				text, _ := basis(w.node.fn.Fn.Attrs, "trusted")
				w.assumedSite(span, text)
			case noallocVerified:
			default:
				w.site(span, status)
			}
			return
		}
	}
	w.site(span, noallocUnknown)
}

// Trapping operations are allocation-free. C1 counts trap reporting before
// termination, and E11 and E12 fix what a trap does: it makes its kind and
// span available and ends the process without unwinding or cleanup. The
// backend lowers every trap site to its one helper, pert.trap in internal/llvm.
// The record is build-linked, with bounded stack-only operand rendering for
// assert_eq (X6). The helper writes the record to file descriptor 2, then
// aborts. Trap reporting requests no dynamic storage (C27), and E13 observes
// the record and the termination. Checked arithmetic, shifts, negation and
// indexing contribute no site, like the scalar built-ins of B8.
func intrinsicNoalloc(name string) noallocStatus {
	if _, ok := trustedIntrinsics[name]; ok {
		return noallocTrustDependent
	}
	switch name {
	case "convert", "checked_int", "low_bits", "to_float", "trunc_int", "checked_enum",
		"wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub", "saturating_mul",
		"checked_add", "checked_sub", "checked_mul", "wrapping_neg", "saturating_neg", "checked_neg",
		"checked_div", "checked_rem", "rotate_left", "rotate_right", "swap_bytes", "count_ones",
		"leading_zeros", "trailing_zeros", "len", "checked_slice", "validate_utf8", "equal_elements",
		"equal_text", "fill", "copy", "sizeof", "alignof", "offsetof", "load_le", "load_be", "store_le",
		"store_be", "atomic_u32", "atomic_load", "atomic_store", "atomic_fetch_add", "split_write":
		return noallocVerified
	case "assert", "assert_eq", "unreachable":
		// E10, X6: comparison and trap reporting do not allocate.
		return noallocVerified
	case "drop", "thread::join":
		// H18: the native join adapter's allocation cost is unproven.
		// Buffer-only drop is handled separately in bufferCall.
		return noallocUnknown
	case "thread::spawn": // H18: reserving a thread may allocate.
		return noallocMayAllocate
	default:
		return noallocUnknown
	}
}

func (w *noallocWalk) callee(expr syntax.Expr, span source.Span) {
	expr = ungroupOwnership(expr)
	if w.dead {
		if _, path := expr.(*syntax.PathExpr); !path {
			w.expr(expr) // C6 still checks a computed callee's component expressions.
		}
		return
	}
	if p, ok := expr.(*syntax.PathExpr); ok {
		// D6: this selected callee use already has a failed import root.
		if w.info.failedImports[p.Path] != nil {
			w.site(span, noallocFailedPremise)
			return
		}
		switch w.path(p.Path).(type) {
		case *Func, *Builtin, *VariantObj, *TypeObj:
			w.call(w.path(p.Path), span)
			return
		}
		if binding := w.binding(p); binding.fn != nil {
			// C32, C48: only the named callee supplies evidence. If the
			// binding needs a C6 conversion, a rejected conversion already
			// accounts for the failed premise (D6).
			if conv := binding.conversion; conv != nil {
				conv.namedCalls = append(conv.namedCalls, noallocCall{from: w.node, span: span})
			} else {
				w.call(binding.fn, span)
			}
			return
		}
	}
	if f, ok := w.info.Types[expr].(*types.Func); ok && f.Noalloc && !f.C {
		w.callbacks.matching(f).invoke(w.node, span) // C48, C50, C51
	} else {
		w.site(span, noallocUnknown)
	}
	if _, path := expr.(*syntax.PathExpr); !path {
		w.expr(expr)
	}
}

func (w *noallocWalk) block(block *syntax.Block) {
	if block != nil {
		entry := w.dead
		for _, stmt := range block.Stmts {
			w.stmt(stmt)
			// Bodies creates ConstantBools even when no condition folds.
			// A resolve-only walk has no typed completion evidence (C3).
			if w.info.ConstantBools != nil {
				w.dead = w.dead || w.flow.stmt(stmt)
			}
		}
		w.dead = entry
	}
}

func (w *noallocWalk) known(e syntax.Expr) (value, known bool) {
	if w.info.Types[e] != bodyBool {
		return false, false
	}
	return w.flow.known(e)
}

func (w *noallocWalk) matchUnselected(subject syntax.Expr, i int, pats func(int) []syntax.Pattern) bool {
	return w.info.Types[subject] != nil && ArmUnselected(w.info, subject, i, pats)
}

// C3, G30: visit a proven unselected part for C6 checks without adding
// execution evidence. G10-excluded arms never reach this helper.
func (w *noallocWalk) branch(dead bool, visit func()) {
	entry := w.dead
	w.dead = entry || dead
	visit()
	w.dead = entry
}

func (w *noallocWalk) stmt(stmt syntax.Stmt) {
	switch s := stmt.(type) {
	case *syntax.Block:
		w.block(s)
	case *syntax.LetStmt:
		conv := w.expr(s.Value)
		if v, ok := ungroupOwnership(s.Value).(*syntax.PathExpr); ok && !s.Var {
			local, isLocal := w.info.Defs[s.Name].(*Local)
			if fn, isFunc := w.path(v.Path).(*Func); isLocal && isFunc {
				if w.bound == nil {
					w.bound = make(map[*Local]noallocBinding)
				}
				w.bound[local] = noallocBinding{fn: fn, conversion: conv} // C32, C6
			}
		}
	case *syntax.ReturnStmt:
		w.expr(s.Value)
	case *syntax.IfStmt:
		w.expr(s.Cond)
		value, known := w.known(s.Cond)
		ends := w.flow.expr(s.Cond)
		if !w.excluded[s.Then] {
			w.branch(ends || known && !value, func() { w.block(s.Then) })
		}
		if s.Else != nil && !w.excluded[s.Else] {
			w.branch(ends || known && value, func() { w.stmt(s.Else) })
		}
	case *syntax.WhileStmt:
		w.expr(s.Cond)
		value, known := w.known(s.Cond)
		w.branch(w.flow.expr(s.Cond) || known && !value, func() { w.block(s.Body) })
	case *syntax.ForStmt:
		w.expr(s.Iter)
		w.expr(s.End)
		w.block(s.Body)
	case *syntax.MatchStmt:
		w.expr(s.Subject)
		ends := w.flow.expr(s.Subject)
		pats := func(i int) []syntax.Pattern { return s.Arms[i].Pats }
		for i, arm := range s.Arms {
			if !w.excluded[arm] {
				w.branch(ends || w.matchUnselected(s.Subject, i, pats), func() { w.block(arm.Body) })
			}
		}
	case *syntax.SplitStmt:
		w.expr(s.Place)
		w.expr(s.Index)
		w.block(s.Body)
		w.block(s.Else)
	case *syntax.SpawnStmt:
		w.site(s.Sp, intrinsicNoalloc("thread::spawn"))
		w.expr(s.Scope)
		w.args(s.Args)
		w.block(s.Body)
		w.block(s.Else)
	case *syntax.DiscardStmt:
		w.expr(s.Value)
	case *syntax.ExprStmt:
		w.expr(s.X)
	case *syntax.AssignStmt:
		// I4: a compound assignment applies the checked operator, whose
		// trap is allocation-free (see intrinsicNoalloc).
		w.expr(s.Target)
		w.expr(s.Value)
	}
}

func (w *noallocWalk) args(args []*syntax.Arg) {
	for _, arg := range args {
		w.expr(arg.X)
	}
}

func (w *noallocWalk) expr(expr syntax.Expr) *noallocConversion {
	return w.value(expr, nil)
}

// value passes a conversion only to expressions that supply its value (C6).
func (w *noallocWalk) value(expr syntax.Expr, conv *noallocConversion) *noallocConversion {
	if f, ok := w.info.Types[expr].(*types.Func); ok && conv == nil && w.info.noallocConversions[bodySpan(expr)] {
		contracted := *f
		contracted.Noalloc = true // C6 changes only this obligation.
		conv = &noallocConversion{span: bodySpan(expr), from: w.node, opaque: !w.namedLeaves(expr), group: w.callbacks.matching(&contracted)}
		*w.conversions = append(*w.conversions, conv)
	}
	switch e := expr.(type) {
	case *syntax.PathExpr:
		switch obj := w.path(e.Path).(type) {
		case *Builtin:
			if obj.Kind == BuiltinFunc {
				w.site(e.Path.Sp, noallocUnknown)
			}
		case *Func:
			callee := w.byFunc[obj]
			if callee == nil {
				break
			}
			if conv != nil {
				conv.funcs = append(conv.funcs, callee)
				if !w.dead {
					conv.formed = append(conv.formed, callee)
				}
			} else if f, ok := w.info.Types[e].(*types.Func); !w.dead && ok && f.Noalloc && !f.C {
				w.callbacks.matching(f).form(callee) // C48, C50
			}
		case *Local:
			// C32, C6 (T162): a conversion of the binding carries the
			// evidence of the declaration it names.
			if conv != nil {
				if callee := w.byFunc[w.binding(e).fn]; callee != nil {
					conv.funcs = append(conv.funcs, callee)
					if !w.dead {
						conv.formed = append(conv.formed, callee)
					}
				}
			}
		}
	case *syntax.BinaryExpr:
		// B8: checked arithmetic and shifts; their traps are allocation-free
		// (see intrinsicNoalloc).
		w.expr(e.X)
		dead := w.flow.expr(e.X)
		if e.Op == "&&" || e.Op == "||" {
			value, known := w.known(e.X)
			dead = dead || known && value != (e.Op == "&&") // I2
		}
		w.branch(dead, func() { w.expr(e.Y) })
	case *syntax.UnaryExpr:
		// B8: checked negation; its trap is allocation-free (see intrinsicNoalloc).
		w.expr(e.X)
	case *syntax.CallExpr:
		if e.Fields == nil {
			if !w.bufferCall(e) {
				w.callee(e.Fun, e.Sp)
			}
		} else {
			w.expr(e.Fun)
		}
		w.args(e.Args)
		for _, field := range e.Fields {
			w.expr(field.Value)
		}
	case *syntax.IndexExpr:
		// B8: the bounds check's trap is allocation-free (see intrinsicNoalloc).
		w.expr(e.X)
		w.expr(e.Index)
	case *syntax.SelectExpr:
		w.expr(e.X)
	case *syntax.TryExpr:
		// E7: propagation adds no allocation beyond the operand's work.
		w.expr(e.X)
	case *syntax.ParenExpr:
		return w.value(e.X, conv)
	case *syntax.ArrayExpr:
		for _, elem := range e.Elems {
			w.expr(elem)
		}
		w.expr(e.Repeat)
	case *syntax.TypedCallExpr:
		w.call(w.info.Uses[e.Head], e.Sp)
		w.args(e.Args)
	case *syntax.MoveExpr:
		w.expr(e.Place)
	case *syntax.IfExpr:
		w.expr(e.Cond)
		value, known := w.known(e.Cond)
		ends := w.flow.expr(e.Cond)
		if !w.excluded[e.Then] {
			w.branch(ends || known && !value, func() { w.value(e.Then, conv) })
		}
		if e.Else != nil && !w.excluded[e.Else] {
			w.branch(ends || known && value, func() { w.value(e.Else, conv) })
		}
	case *syntax.MatchExpr:
		w.expr(e.Subject)
		ends := w.flow.expr(e.Subject)
		pats := func(i int) []syntax.Pattern { return e.Arms[i].Pats }
		for i, arm := range e.Arms {
			if !w.excluded[arm] {
				w.branch(ends || w.matchUnselected(e.Subject, i, pats), func() { w.value(arm.Value, conv) })
			}
		}
	case *syntax.ArmReturn:
		w.expr(e.Value)
	}
	return conv
}

// C2, C27, K10: zero-length requests and the system's infallible
// release are allocation-free. A possibly positive request may allocate.
func (w *noallocWalk) bufferCall(e *syntax.CallExpr) bool {
	p := bodyPath(e.Fun)
	if p == nil {
		return false
	}
	fn, ok := w.path(p).(*Builtin)
	if !ok {
		return false
	}
	switch fn.Name() {
	case "alloc_bytes":
		if len(e.Args) != 3 {
			return false
		}
		if length, ok := ungroupOwnership(e.Args[1].X).(*syntax.Lit); ok && length.Kind == "int" {
			if n, err := lit.Int(length.Text); err == "" && n.Sign() == 0 {
				return true
			}
		}
		w.site(e.Sp, noallocMayAllocate)
	case "copy_bytes":
		if len(e.Args) != 2 {
			return false
		}
		src := ungroupOwnership(e.Args[1].X)
		if whole, ok := src.(*syntax.IndexExpr); ok && whole.Index == nil {
			if array, ok := w.info.Types[whole.X].(*types.Array); ok && array.Len == 0 {
				return true
			}
		}
		w.site(e.Sp, noallocMayAllocate)
	case "drop":
		return len(e.Args) == 1 && calledTask(w.info, e) == nil && HasCleanup(w.info.Types[e.Args[0].X])
	default:
		return false
	}
	return true
}
