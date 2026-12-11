package check

import (
	"pert/internal/source"
	"pert/internal/syntax"
)

// C3: the stage-0 subset uses resolved syntax before typed IR is available.
type noallocWalk struct {
	node     *noallocNode
	info     *Info
	byFunc   map[*Func]*noallocNode
	excluded map[any]bool // G10, C3: arms excluded from the target's checking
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
	for _, param := range fn.Params {
		w.typ(param.Type)
	}
	w.typ(fn.Result)
	w.block(fn.Body)
}

func (w *noallocWalk) site(span source.Span, status noallocStatus) {
	w.node.sites = append(w.node.sites, noallocSite{span: span, status: status})
}

func (w *noallocWalk) path(p *syntax.Path) Object {
	return w.info.Uses[p.Segs[len(p.Segs)-1]]
}

func (w *noallocWalk) typ(t syntax.Type) {
	if span, ok := w.typeSite(t, map[syntax.Decl]bool{}); ok {
		w.site(span, noallocUnknown)
	}
}

// Find source evidence of a Buffer or function value, including a field of
// an aggregate. A named aggregate's use is the source origin in this body.
func (w *noallocWalk) typeSite(t syntax.Type, seen map[syntax.Decl]bool) (source.Span, bool) {
	switch t := t.(type) {
	case *syntax.NamedType:
		switch obj := w.path(t.Path).(type) {
		case *Builtin:
			if obj.Kind == BuiltinType && obj.Name() == "Buffer" {
				return t.Path.Sp, true
			}
		case *TypeObj:
			if w.aggregateNeedsProof(obj.Named.Obj.Decl, seen) {
				return t.Path.Sp, true
			}
		}
		for _, arg := range t.Args {
			if span, ok := w.typeSite(arg, seen); ok {
				return span, true
			}
		}
	case *syntax.ArrayType:
		return w.typeSite(t.Elem, seen)
	case *syntax.FnType:
		return t.Sp, true
	}
	return source.Span{}, false
}

func (w *noallocWalk) aggregateNeedsProof(decl syntax.Decl, seen map[syntax.Decl]bool) bool {
	if seen[decl] {
		return false
	}
	seen[decl] = true
	switch d := decl.(type) {
	case *syntax.StructDecl:
		for _, field := range d.Fields {
			if _, ok := w.typeSite(field.Type, seen); ok {
				return true
			}
		}
	case *syntax.EnumDecl:
		for _, variant := range d.Variants {
			for _, payload := range variant.Payload {
				if _, ok := w.typeSite(payload, seen); ok {
					return true
				}
			}
		}
	}
	return false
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
// backend lowers every trap site to a call of its one helper, pert.trap in
// internal/llvm, with a pointer to a constant record linked into the build;
// the helper performs one write of that record to file descriptor 2 and then
// abort, so no path through a trap requests fresh dynamic storage (C27), and
// E13 observes only that record and the termination. The checks compare
// scalars, so checked arithmetic, shifts, negation and indexing contribute no
// site, like the scalar built-ins of B8, and assert, assert_eq and
// unreachable (E10) are verified.
func intrinsicNoalloc(name string) noallocStatus {
	if trustedIntrinsics[name] {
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
		// E10: they only compare and trap; see the note above.
		return noallocVerified
	case "drop", "thread::join": // proof: implementation unavailable
		return noallocUnknown
	case "alloc_bytes", "copy_bytes", "thread::spawn": // alloc: outside the stage-0 subset
		return noallocUnknown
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
		obj := w.path(p.Path)
		// Resolve records built-in module paths at their head (B3).
		if segs := p.Path.Segs; obj == nil && len(segs) == 2 && segs[1].Name == "join" {
			if mod, ok := w.info.Uses[segs[0]].(*ModuleObj); ok && mod.Builtin == "thread" {
				obj = w.node.fn.Module.Scope.Lookup("thread::join")
			}
		}
		w.call(obj, span)
		return
	}
	w.site(span, noallocUnknown)
	w.expr(expr)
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
		w.typ(s.Type)
		w.expr(s.Value)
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
	switch e := expr.(type) {
	case *syntax.PathExpr:
		switch obj := w.path(e.Path).(type) {
		case *Func:
			w.site(e.Path.Sp, noallocUnknown)
		case *Builtin:
			if obj.Kind == BuiltinFunc || obj.Name() == "Buffer" {
				w.site(e.Path.Sp, noallocUnknown)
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
			w.callee(e.Fun, e.Sp)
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
		for _, arg := range e.TArgs {
			w.typ(arg)
		}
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
