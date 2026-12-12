package check

import (
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// C3: the stage-0 subset uses resolved syntax before typed IR is available.
type noallocWalk struct {
	node     *noallocNode
	info     *Info
	byFunc   map[*Func]*noallocNode
	excluded map[any]bool // G10, C3: arms excluded from the target's checking
	// indirect stands for every call through a @noalloc function type; its
	// callees are the functions formed as values of such types (C4, T143).
	indirect *noallocNode
	// converting is the conversion to a @noalloc type being walked, and
	// conversions collects the functions each one forms (C6).
	converting  *noallocConversion
	conversions *[]*noallocConversion
	// bound maps an immutable local initialized by a free function name
	// to that function (C32, T162).
	bound map[*Local]*Func
}

// boundFunc returns the function an immutable local initialized by a free
// function name stands for, through grouping parentheses (C32).
func (w *noallocWalk) boundFunc(e syntax.Expr) *Func {
	p, ok := ungroupOwnership(e).(*syntax.PathExpr)
	if !ok {
		return nil
	}
	local, ok := w.path(p.Path).(*Local)
	if !ok {
		return nil
	}
	return w.bound[local]
}

// noallocConversion is one conversion of a function value to a @noalloc
// type: where, in which function, and the functions it forms.
type noallocConversion struct {
	span  source.Span
	from  *noallocNode
	funcs []*noallocNode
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
	return named || w.boundFunc(p) != nil
}

func (w *noallocWalk) body() {
	if ext, ok := w.node.fn.Decl.(*syntax.ExternDecl); ok {
		// C8: the foreign declaration is the source of its guarantee.
		status := noallocUnknown
		if text, ok := basis(ext.Attrs, "assume_noalloc"); ok && text != "" {
			status = noallocTrustDependent
		}
		w.site(ext.Sp, status)
		return
	}
	fn := w.node.fn.Fn
	w.block(fn.Body)
}

func (w *noallocWalk) site(span source.Span, status noallocStatus) {
	w.node.sites = append(w.node.sites, noallocSite{span: span, status: status})
}

func (w *noallocWalk) path(p *syntax.Path) Object {
	return w.info.Uses[p.Segs[len(p.Segs)-1]]
}

// C4, C7, B8 and chapter 09: use resolved call targets and intrinsic summaries.
func (w *noallocWalk) call(obj Object, span source.Span) {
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
			if status := intrinsicNoalloc(obj.Name()); status != noallocVerified {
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
	for {
		p, ok := expr.(*syntax.ParenExpr)
		if !ok {
			break
		}
		expr = p.X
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
		f, typed := w.info.Types[p].(*types.Func)
		if fn := w.boundFunc(p); fn != nil && (!typed || !f.Noalloc) {
			// C32, C3 (T162): a call through the binding is a direct call
			// to the declaration it names. At a @noalloc type the call
			// reaches it through the conversion's evidence (C4, C6), and a
			// failed conversion is reported once there (D6).
			w.call(fn, span)
			return
		}
	}
	if f, ok := w.info.Types[expr].(*types.Func); ok && f.Noalloc && w.indirect != nil {
		// C4 (T143): the type carries @noalloc; the call reaches the
		// functions formed at such types.
		w.indirect.callers = append(w.indirect.callers, noallocCall{from: w.node, span: span})
	} else {
		w.site(span, noallocUnknown)
	}
	if _, path := expr.(*syntax.PathExpr); !path {
		w.expr(expr)
	}
}

func (w *noallocWalk) block(block *syntax.Block) {
	if block != nil {
		for _, stmt := range block.Stmts {
			w.stmt(stmt)
		}
	}
}

func (w *noallocWalk) stmt(stmt syntax.Stmt) {
	switch s := stmt.(type) {
	case *syntax.Block:
		w.block(s)
	case *syntax.LetStmt:
		w.expr(s.Value)
		if v, ok := ungroupOwnership(s.Value).(*syntax.PathExpr); ok && !s.Var {
			local, isLocal := w.info.Defs[s.Name].(*Local)
			if fn, isFunc := w.path(v.Path).(*Func); isLocal && isFunc {
				if w.bound == nil {
					w.bound = make(map[*Local]*Func)
				}
				w.bound[local] = fn // C32 (T162)
			}
		}
	case *syntax.ReturnStmt:
		w.expr(s.Value)
	case *syntax.IfStmt:
		w.expr(s.Cond)
		if !w.excluded[s.Then] {
			w.block(s.Then)
		}
		if s.Else == nil || !w.excluded[s.Else] {
			w.stmt(s.Else)
		}
	case *syntax.WhileStmt:
		w.expr(s.Cond)
		w.block(s.Body)
	case *syntax.ForStmt:
		w.expr(s.Iter)
		w.expr(s.End)
		w.block(s.Body)
	case *syntax.MatchStmt:
		w.expr(s.Subject)
		for _, arm := range s.Arms {
			if !w.excluded[arm] {
				w.block(arm.Body)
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

func (w *noallocWalk) expr(expr syntax.Expr) {
	if expr != nil && w.conversions != nil && w.converting == nil && w.info.noallocConversions[bodySpan(expr)] {
		// C6 (T143): the functions this expression forms need evidence.
		w.converting = &noallocConversion{span: bodySpan(expr), from: w.node, opaque: !w.namedLeaves(expr)}
		*w.conversions = append(*w.conversions, w.converting)
		defer func() { w.converting = nil }()
	}
	switch e := expr.(type) {
	case *syntax.PathExpr:
		switch obj := w.path(e.Path).(type) {
		case *Builtin:
			if obj.Kind == BuiltinFunc {
				w.site(e.Path.Sp, noallocUnknown)
			}
		case *Func:
			// C4, C6 (T143): a function formed at a @noalloc type is a
			// callee of every call through such a type.
			callee := w.byFunc[obj]
			if callee == nil || w.indirect == nil {
				break
			}
			if w.converting != nil {
				w.converting.funcs = append(w.converting.funcs, callee)
			} else if f, ok := w.info.Types[e].(*types.Func); ok && f.Noalloc {
				callee.callers = append(callee.callers, noallocCall{from: w.indirect, span: e.Sp})
			}
		case *Local:
			// C32, C6 (T162): a conversion of the binding carries the
			// evidence of the declaration it names.
			if fn := w.boundFunc(e); fn != nil && w.converting != nil {
				if callee := w.byFunc[fn]; callee != nil && w.indirect != nil {
					w.converting.funcs = append(w.converting.funcs, callee)
				}
			}
		}
	case *syntax.BinaryExpr:
		// B8: checked arithmetic and shifts; their traps are allocation-free
		// (see intrinsicNoalloc).
		w.expr(e.X)
		w.expr(e.Y)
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
		w.expr(e.X)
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
		if !w.excluded[e.Then] {
			w.expr(e.Then)
		}
		if e.Else == nil || !w.excluded[e.Else] {
			w.expr(e.Else)
		}
	case *syntax.MatchExpr:
		w.expr(e.Subject)
		for _, arm := range e.Arms {
			if !w.excluded[arm] {
				w.expr(arm.Value)
			}
		}
	case *syntax.ArmReturn:
		w.expr(e.Value)
	}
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
