package check

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

// Bodies type-checks every function body and const initializer of prog
// after Collect, Resolve and DeclTypes, for a target whose isize/usize
// width is ptrBits (64 on aarch64-apple-darwin). It records the type of
// every expression in prog.Info.Types and reports in module order then
// offset order.
func Bodies(prog *Program, ptrBits int) []diag.Occurrence {
	c := bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: ptrBits, target: prog.declarationTarget}
	// T36: declaration elaboration may have typed enum discriminants.
	if c.info.Types == nil {
		c.info.Types = make(map[syntax.Expr]types.Type)
	}
	c.info.ConstantBools = make(map[syntax.Expr]bool)
	c.info.ConstantKeys = make(map[syntax.Expr]string)
	c.info.atomicSites, c.info.atomicTargetSites = nil, nil
	c.info.noallocConversions = nil
	c.info.deferredCompletion = nil
	var diagnostics []diag.Occurrence
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			c.mod = mod
			for _, decl := range mod.File.Decls {
				c.bodyDecl(decl)
			}
			c.requiredLengths()
			local := c.diagnostics[mod]
			sort.SliceStable(local, func(i, j int) bool {
				return local[i].Span.(diag.Span).Start < local[j].Span.(diag.Span).Start
			})
			diagnostics = append(diagnostics, local...)
		}
	}
	// Named parameters of function type annotations are resolved objects too.
	for syntaxType, typ := range c.info.TypeOf {
		if t, ok := syntaxType.(*syntax.FnType); ok {
			if f, ok := typ.(*types.Func); ok {
				for i, p := range t.Params {
					if obj, ok := c.info.Defs[p.Name].(*Param); ok {
						obj.Type = f.Params[i].Type
					}
				}
			}
		}
	}
	return diagnostics
}

type bodyChecker struct {
	*typeChecker
	ptrBits int
	// trackedHalves holds split halves whose uses the loan walker tracks
	// (splitViewsTracked, T142).
	trackedHalves  map[Object]bool
	checkedLengths map[*syntax.ArrayType]bool
	result         types.Type
	loops          int
	target         targetfile.Descriptor // G10, I19: zero until a target pins the constants
	// targetControl records that the body being checked has a control
	// expression that depends on the target (G31).
	targetControl bool
	trusted       bool // the body being checked is @trusted (A11)
	inTest        bool // the body being checked is a @test function (X1)
	declConstant  bool // a declaration-level constant expression is typed (T34)
	decl          bool // evaluating a declaration constant (declConst)
}

var (
	bodyUnit  = types.Typ[types.Unit]
	bodyNever = types.Typ[types.Never]
	bodyBool  = types.Typ[types.Bool]
	bodySize  = types.Typ[types.Usize]
)

func (c *bodyChecker) bodyDecl(decl syntax.Decl) {
	switch d := decl.(type) {
	case *syntax.FnDecl:
		f, _ := c.info.Defs[d.Name].(*Func)
		if f == nil || f.Type == nil {
			return
		}
		c.setParams(d.Params, f.Type)
		c.result = f.Type.Result
		c.trusted = hasAttr(d.Attrs, "trusted")
		c.inTest = hasAttr(d.Attrs, "test")
		if d.Body == nil {
			return
		}
		start := len(c.diagnostics[c.mod])
		c.targetControl = false
		ends := c.block(d.Body)
		if !ends && c.result != bodyUnit && c.result != invalid && !c.bodyUnsupportedSince(start) {
			sp := d.Body.Sp
			sp.Start = sp.End - 1
			if c.targetControl {
				// G31: each declared target decides (TargetFindings).
				c.info.deferredCompletion = append(c.info.deferredCompletion, deferredCompletion{fn: d, mod: c.mod, at: sp})
			} else {
				c.report("FLOW.0001", sp, "non-unit function has a path without a return")
			}
		}
		c.finishBodyTypes(d.Body)
	case *syntax.ExternDecl:
		if f, ok := c.info.Defs[d.Name].(*Func); ok && f.Type != nil {
			c.setParams(d.Params, f.Type)
		}
	case *syntax.ConstDecl:
		c.result = nil
		c.trusted, c.inTest = false, false
		c.declConstant = true
		defer func() { c.declConstant = false }()
		if k, ok := c.info.Defs[d.Name].(*Const); ok {
			start := len(c.diagnostics[c.mod])
			c.expect(d.Value, k.Type, "TYPE.0001")
			c.finishBodyTypes(d.Value)
			if len(c.diagnostics[c.mod]) == start {
				c.constValue(k)
			}
		}
	}
}

// T9, T29, S12, S16, G9: an array length in a type is a constant
// expression, typed and checked for coverage as a constant initializer
// is. DeclTypes evaluated the selected arms only; check every arm of a
// length that evaluated, so that a failed one is reported once. Enum
// discriminants are checked separately during declaration elaboration.
func (c *bodyChecker) requiredLengths() {
	var lengths []*syntax.ArrayType
	for t, typ := range c.info.TypeOf {
		if a, ok := t.(*syntax.ArrayType); ok && a.Sp.File == c.mod.Src && a.Len != nil {
			if _, evaluated := typ.(*types.Array); evaluated {
				lengths = append(lengths, a)
			}
		}
	}
	for a := range c.info.failedLengths {
		if a.Sp.File == c.mod.Src {
			lengths = append(lengths, a)
		}
	}
	slices.SortFunc(lengths, func(a, b *syntax.ArrayType) int { return a.Sp.Start - b.Sp.Start })
	c.result, c.trusted = nil, false
	c.declConstant = true
	defer func() { c.declConstant = false }()
	for _, a := range lengths {
		c.checkRequiredLength(a)
	}
}

// D6: type each length once and report an evaluation failure only when
// typing supplied no diagnostic for it.
func (c *bodyChecker) checkRequiredLength(a *syntax.ArrayType) {
	if c.checkedLengths[a] {
		return
	}
	if c.checkedLengths == nil {
		c.checkedLengths = make(map[*syntax.ArrayType]bool)
	}
	c.checkedLengths[a] = true
	start := len(c.diagnostics[c.mod])
	c.expect(a.Len, bodySize, "TYPE.0001")
	c.finishBodyTypes(a.Len)
	if fail := c.info.failedLengths[a]; fail != nil && len(c.diagnostics[c.mod]) == start {
		c.reportDeclConst(fail, a.Len, "cannot evaluate required array length as a constant usize")
	}
}

func (c *bodyChecker) bodyUnsupportedSince(start int) bool {
	for _, d := range c.diagnostics[c.mod][start:] {
		if d.Code == UnsupportedCode {
			return true
		}
	}
	return false
}

// T25: the declarations and the body use the same parameter types.
func (c *bodyChecker) setParams(params []*syntax.Param, f *types.Func) {
	for i, p := range params {
		if obj, ok := c.info.Defs[p.Name].(*Param); ok {
			obj.Type = f.Params[i].Type
		}
	}
}

// O12, O19, O31: a view stored into caller storage through a write
// parameter would need an origin that outlives the call, and chapter 04
// gives a parameter's views no such origin; stage 0 does not accept a write
// parameter that can hold a view.
func writeHoldsView(t types.Type) bool {
	if s, ok := t.(*types.Slice); ok {
		t = s.Elem
	}
	return loanContainsView(t)
}

// MaxRepeatElements bounds the operands of one MakeArray in lowering
// (T133). A longer repeat is a large array (LargeArray), which lowering
// fills in place instead, so this bound is only a lowering guard.
const MaxRepeatElements = 1 << 16

// LargeElements is the most scalar elements an array value may hold and
// still be passed as one value in lowering: beyond it, LLVM's handling of
// aggregate values makes -O2 builds grow superlinearly (T133, T135).
const LargeElements = 1 << 13

// LargeArray reports whether t holds an array and more than LargeElements
// scalar leaves. Variants count all payload fields in their storage (T20).
func LargeArray(t types.Type) bool {
	return holdsArrayType(t) && scalarElements(t) > LargeElements
}

func holdsArrayType(t types.Type) bool {
	return holdsArrayIn(t, make(map[*types.TypeName]bool))
}

// holdsArrayIn skips a named type already on the walk: a by-value
// recursion cycle has no layout (T32), and storage on the cycle is found
// from its first visit, so the walk terminates and keeps its answer.
func holdsArrayIn(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Array:
		return true
	case *types.Option:
		return holdsArrayIn(t.Elem, active)
	case *types.Result:
		return holdsArrayIn(t.Ok, active) || holdsArrayIn(t.Err, active)
	case *types.Named:
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if holdsArrayIn(f.Type, active) {
				return true
			}
		}
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				if holdsArrayIn(p, active) {
					return true
				}
			}
		}
	}
	return false
}

// scalarElements counts a type's scalar leaves, saturating above
// LargeElements.
func scalarElements(t types.Type) uint64 {
	return scalarElementsIn(t, make(map[*types.TypeName]bool))
}

// scalarElementsIn counts nothing for a named type already on the walk: a
// by-value recursion cycle has no finite layout (T32), and counting none
// keeps the reported cycles on the by-value path, where emission reports
// the layout. Only the path is tracked, so a type shared by several
// fields counts once per field.
func scalarElementsIn(t types.Type, active map[*types.TypeName]bool) uint64 {
	const limit = LargeElements + 1
	switch t := t.(type) {
	case *types.Array:
		n := scalarElementsIn(t.Elem, active)
		if n != 0 && t.Len > limit/n {
			return limit
		}
		return n * t.Len
	case *types.Option:
		return min(limit, 1+scalarElementsIn(t.Elem, active))
	case *types.Result:
		return min(limit, 1+scalarElementsIn(t.Ok, active)+scalarElementsIn(t.Err, active))
	case *types.Named:
		if active[t.Obj] {
			return 0
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		if t.Obj.Kind == types.StructType {
			var n uint64
			for _, f := range t.Obj.Fields {
				n += scalarElementsIn(f.Type, active)
				if n >= limit {
					return limit
				}
			}
			return n
		}
		n := uint64(1)
		for _, v := range t.Obj.Variants {
			for _, p := range v.Payloads {
				n += scalarElementsIn(p, active)
				if n >= limit {
					return limit
				}
			}
		}
		return n
	}
	return 1
}

// UnsupportedCode reports a construct that the specification defines and
// stage 0 does not support (V4, X14).
const UnsupportedCode = "TOOL.0015"

func (c *bodyChecker) unsupported(sp source.Span, what string) types.Type {
	c.report(UnsupportedCode, sp, what+" not supported in stage 0")
	return invalid
}

func (c *bodyChecker) use(path *syntax.Path) Object {
	return c.info.Uses[path.Segs[len(path.Segs)-1]]
}

func (c *bodyChecker) setLocal(id *syntax.Ident, t types.Type) {
	if obj, ok := c.info.Defs[id].(*Local); ok {
		obj.Type = t
	}
}

// S11, S12: keep checking statements after a diverging one.
func (c *bodyChecker) block(b *syntax.Block) bool {
	ends := false
	for _, s := range b.Stmts {
		if c.stmt(s) {
			ends = true
		}
	}
	return ends
}

func (c *bodyChecker) stmt(s syntax.Stmt) bool {
	switch s := s.(type) {
	case nil:
	case *syntax.Block:
		return c.block(s)
	case *syntax.LetStmt:
		var want types.Type
		if s.Type != nil {
			want = c.annotation(s.Type)
		}
		got := c.expect(s.Value, want, "TYPE.0001")
		c.setLocal(s.Name, bodyBindingType(got, want))
		return got == bodyNever
	case *syntax.ReturnStmt:
		c.returnValue(s.Value, s.Sp)
		return true
	case *syntax.DiscardStmt:
		t := c.exprInContext(s.Value, nil, true) // S28, S40, O40
		if _, ok := t.(*types.Result); ok {
			c.report("RESULT.0001", bodySpan(s.Value), "a Result cannot be discarded")
		}
		return t == bodyNever
	case *syntax.ExprStmt:
		return c.expect(s.X, bodyUnit, "FLOW.0005") == bodyNever
	case *syntax.IfStmt:
		cond := c.expect(s.Cond, bodyBool, "TYPE.0001")
		c.noteConstantBool(s.Cond)
		then, otherwise := c.block(s.Then), c.stmt(s.Else)
		if value, known := c.constantBool(s.Cond); known {
			// S11, I2, G30: only the selected branch, or the missing else,
			// is a path that can complete normally.
			if value {
				return cond == bodyNever || then
			}
			return cond == bodyNever || s.Else != nil && otherwise
		}
		return cond == bodyNever || then && otherwise
	case *syntax.MatchStmt:
		return c.matchStmt(s)
	case *syntax.ForStmt:
		return c.forStmt(s)
	case *syntax.AssignStmt:
		return c.assign(s)
	case *syntax.BreakStmt:
		c.loopTransfer(s.Sp)
		return true
	case *syntax.ContinueStmt:
		c.loopTransfer(s.Sp)
		return true
	case *syntax.WhileStmt:
		// S13, S15: the body may run zero times, so the loop completes
		// normally unless its condition diverges.
		cond := c.expect(s.Cond, bodyBool, "TYPE.0001")
		c.noteConstantBool(s.Cond)
		c.loops++
		c.block(s.Body)
		c.loops--
		// S11, S15, I2, G30: a loop whose condition is established true
		// completes normally only through a break that targets it.
		if value, known := c.constantBool(s.Cond); known && value && !loopBreaks(s.Body) {
			return true
		}
		return cond == bodyNever
	case *syntax.SplitStmt:
		return c.split(s)
	case *syntax.SpawnStmt:
		return c.spawn(s)
	}
	return false
}

// S15
func (c *bodyChecker) loopTransfer(sp source.Span) {
	if c.loops == 0 {
		c.report("FLOW.0002", sp, "control transfer requires an enclosing loop")
	}
}

// S8, S18, I4, Y13, Y23: the destination is a place, a binding followed by
// fields and element indices, and the ownership pass checks that it is
// mutable storage (O35, LOAN.0002); a compound assignment applies its
// integer operator (E16-E21) or its float operator (E23).
func (c *bodyChecker) assign(s *syntax.AssignStmt) bool {
	op := strings.TrimSuffix(s.Op, "=")
	if op != "" && !compoundOps[op] {
		c.unsupported(s.Sp, "assignment form")
		return false
	}
	t := c.expr(s.Target, nil)
	c.atomicBypass(t, bodySpan(s.Target), "an assignment") // H14, K17
	if v, ok := t.(*types.View); ok && wholeArrayPlace(s.Target) {
		t = v.Seq // O18, Y23: the place a[..] has the slice type
	}
	if _, slice := t.(*types.Slice); slice {
		// S38: a destination of slice type, Bytes included, is not
		// assignable; fill and copy_bytes write elements. The value is
		// still checked, and the walkers skip the rejected statement (D6).
		c.report("TYPE.0028", bodySpan(s.Target), "cannot assign to a place of slice type "+t.String())
		c.expr(s.Value, nil)
		c.info.Types[s.Target] = invalid
		return false
	}
	if op == "" {
		return c.expect(s.Value, t, "TYPE.0001") == bodyNever
	}
	if t == invalid || t == bodyNever {
		c.expr(s.Value, nil)
		return false
	}
	if binaryResult(op, t) == invalid {
		c.expr(s.Value, t)
		c.report("TYPE.0004", s.Sp, fmt.Sprintf("operator %s is undefined on %s", s.Op, t))
		return false
	}
	return c.expect(s.Value, t, "TYPE.0001") == bodyNever
}

// S18: the compound assignment operators, by their binary operator.
var compoundOps = map[string]bool{
	"+": true, "-": true, "*": true, "/": true, "%": true,
	"<<": true, ">>": true, "&": true, "^": true, "|": true,
}

// S14: iteration traverses an array, a slice or a view of either, and the
// half-open range of two bounds of one integer type.
func (c *bodyChecker) forStmt(s *syntax.ForStmt) bool {
	if s.End != nil {
		return c.rangeFor(s)
	}
	iter := c.expr(s.Iter, nil)
	var elem types.Type = invalid
	switch t := iter.(type) {
	case *types.View:
		elem = indexElem(t.Seq)
		if elem == nil {
			elem = invalid
			c.report("TYPE.0022", bodySpan(s.Iter), "iteration requires an array, a slice or a view of one")
		}
	case *types.Slice:
		elem = t.Elem
	case *types.Array:
		// S14, Y23: a bare array place is traversed under a shared loan of
		// its storage, as `a[..]` would lend it; a temporary is spilled and
		// traversed in place, its elements lent to the loop variable, and
		// released when the statement ends (the ownership walker's owner).
		elem = t.Elem
		// O37, S14 (T135): a temporary the traversed projection is part of
		// is an owner of the for statement (the ownership walker).
	default:
		if iter != invalid && iter != bodyNever {
			c.report("TYPE.0022", bodySpan(s.Iter), "iteration requires an array, a slice or a view of one")
		}
	}
	c.setLocal(s.Binding, elem)
	c.loops++
	c.block(s.Body)
	c.loops--
	return iter == bodyNever
}

// IterBorrows reports whether the source of a `for` loop is a bare array
// place whose storage the loop lends whole (S14, O18, Y23): a binding or a
// constant, or a field or an element reached from a binding through any
// chain of projections, also through a write parameter. Any other bare
// array source is a temporary.
func IterBorrows(info *Info, e syntax.Expr) bool {
	if _, ok := info.Types[e].(*types.Array); !ok {
		return false
	}
	if path, ok := ungroupOwnership(e).(*syntax.PathExpr); ok {
		_, constant := info.Uses[path.Path.Segs[len(path.Path.Segs)-1]].(*Const)
		return constant || iterBinding(info, path)
	}
	return iterBinding(info, e)
}

// iterBinding reports a binding or a constant, or a field or an element
// projected from one, that has storage to lend (a constant's is static).
func iterBinding(info *Info, e syntax.Expr) bool {
	switch e := e.(type) {
	case *syntax.PathExpr:
		switch info.Uses[e.Path.Segs[len(e.Path.Segs)-1]].(type) {
		case *Local, *Param, *Const:
			// B1, T35: a constant lends its static storage.
			return true
		}
	case *syntax.ParenExpr:
		return iterBinding(info, e.X)
	case *syntax.IndexExpr:
		return e.Index != nil && iterBinding(info, e.X)
	case *syntax.SelectExpr:
		return iterBinding(info, e.X)
	}
	return false
}

// CopiesImplicitly reports whether a value of t is copied by a read
// (O1); otherwise S14 lends a traversed element instead of copying it.
func CopiesImplicitly(t types.Type) bool {
	return bodyCopies(t)
}

// iterable reports whether t is a source type S14 traverses.
func iterable(t types.Type) bool {
	switch t.(type) {
	case *types.View, *types.Array, *types.Slice:
		return true
	}
	return false
}

// S14, T2: an unsuffixed bound takes the type of the other bound, and the
// loop variable has the bounds' integer type.
func (c *bodyChecker) rangeFor(s *syntax.ForStmt) bool {
	lo, hi := c.operands(s.Iter, s.End, nil, true)
	var elem types.Type = invalid
	switch {
	case lo == invalid || hi == invalid:
	case lo != bodyNever && !types.IsInteger(lo):
		c.report("TYPE.0022", bodySpan(s.Iter), fmt.Sprintf("range bound requires an integer type, found %s", lo))
	case hi != bodyNever && !types.IsInteger(hi):
		c.report("TYPE.0022", bodySpan(s.End), fmt.Sprintf("range bound requires an integer type, found %s", hi))
	case lo != bodyNever && hi != bodyNever && !types.Identical(lo, hi):
		c.report("TYPE.0022", bodySpan(s.End), fmt.Sprintf("range bounds require one integer type, found %s and %s", lo, hi))
	case lo != bodyNever:
		elem = lo
	case hi != bodyNever:
		elem = hi
	}
	c.setLocal(s.Binding, elem)
	c.loops++
	c.block(s.Body)
	c.loops--
	return lo == bodyNever || hi == bodyNever
}

// S11, S33
func (c *bodyChecker) returnValue(e syntax.Expr, sp source.Span) {
	if c.result == nil {
		// T29: return is not a form of a constant expression.
		c.report("CONST.0002", sp, "return is not permitted in a constant expression")
		return
	}
	if e != nil {
		c.expect(e, c.result, "TYPE.0001")
	} else {
		c.require(c.result, bodyUnit, sp, "TYPE.0001")
	}
}

func (c *bodyChecker) expect(e syntax.Expr, want types.Type, code string) types.Type {
	return c.expectInContext(e, want, code, true)
}

func (c *bodyChecker) expectInContext(e syntax.Expr, want types.Type, code string, valueRequired bool) types.Type {
	got := c.exprInContext(e, want, valueRequired)
	if !c.require(want, got, bodySpan(e), code) {
		return invalid
	}
	return got
}

func (c *bodyChecker) require(want, got types.Type, sp source.Span, code string) bool {
	if want == nil || want == invalid || got == invalid || got == bodyNever || bodyCompatible(want, got) {
		return true
	}
	if code == "TYPE.0001" {
		wantC, wantOther := pointerConvention(want)
		gotC, gotOther := pointerConvention(got)
		w, wantFunc := want.(*types.Func)
		g, gotFunc := got.(*types.Func)
		switch {
		case wantC && gotOther || gotC && wantOther:
			code = "ABI.0002" // A19, A23, Y11
		case wantOther && gotOther && wantFunc && gotFunc:
			if noallocContract(w, g) {
				// C6 (T143): the conversion needs evidence, which the
				// noalloc analysis decides (COST.0003).
				if c.info.noallocConversions == nil {
					c.info.noallocConversions = make(map[source.Span]bool)
				}
				c.info.noallocConversions[sp] = true
				return true
			}
			code = "TYPE.0021" // T25
			if w.Unsafe != g.Unsafe {
				// A12, T25, Q2, Q3 (T162, VOTE10 4): TYPE.0021 names
				// modes, result and origin; a disagreement only in the
				// caller obligation is the generic row.
				stripped := *g
				stripped.Unsafe = w.Unsafe
				if bodyCompatible(want, &stripped) {
					code = "TYPE.0001"
				}
			}
		}
	}
	c.report(code, sp, fmt.Sprintf("expected %s, found %s", want, got))
	return false
}

// pointerConvention tells a C callback pointer type (c) from the two
// conventions A19 keeps distinct from it: a Pert function value and a
// data pointer (other).
func pointerConvention(t types.Type) (c, other bool) {
	switch t := t.(type) {
	case *types.Func:
		return t.C, !t.C
	case *types.RawPtr:
		return false, true
	}
	return false, false
}

// T12, T25: check the view shape here. Storage provenance is enforced by
// the loan pass. Function types still include their mode and origin contract.
func bodyCompatible(want, got types.Type) bool {
	// D6: a component left invalid by a failed premise is unknown, and a
	// mismatch whose only evidence is that premise is not reported.
	if want == invalid || got == invalid || want == (inferredTryOK{}) {
		return true
	}
	switch w := want.(type) {
	case *types.View:
		g, ok := got.(*types.View)
		return ok && bodyCompatible(w.Seq, g.Seq)
	case *types.Array:
		g, ok := got.(*types.Array)
		return ok && w.Len == g.Len && bodyCompatible(w.Elem, g.Elem)
	case *types.Slice: // T12, T31, O20: element provenance belongs to the loans.
		g, ok := got.(*types.Slice)
		return ok && bodyCompatible(w.Elem, g.Elem)
	case *types.Option:
		g, ok := got.(*types.Option)
		return ok && bodyCompatible(w.Elem, g.Elem)
	case *types.Result:
		g, ok := got.(*types.Result)
		return ok && bodyCompatible(w.Ok, g.Ok) && bodyCompatible(w.Err, g.Err)
	case *types.Func:
		if g, ok := got.(*types.Func); ok && !w.Noalloc && g.Noalloc {
			// C6: a function value may forget its declared guarantee.
			without := *g
			without.Noalloc = false
			return types.Identical(w, &without)
		}
	}
	return types.Identical(want, got)
}

func bodyBindingType(got, want types.Type) types.Type {
	if want != nil && (got == invalid || got == bodyNever) {
		return want
	}
	if _, ok := want.(*types.Func); ok && (bodyCompatible(want, got) || noallocContract(want, got)) {
		return want
	}
	return got
}

// noallocContract reports the C6 conversion of an ordinary function type
// to its @noalloc form (T143).
func noallocContract(want, got types.Type) bool {
	w, wantFunc := want.(*types.Func)
	g, gotFunc := got.(*types.Func)
	if !wantFunc || !gotFunc || !w.Noalloc || g.Noalloc || w.C || g.C {
		return false
	}
	without := *w
	without.Noalloc = false
	return types.Identical(&without, g)
}

func bodyPath(e syntax.Expr) *syntax.Path {
	switch e := e.(type) {
	case *syntax.PathExpr:
		return e.Path
	case *syntax.ParenExpr:
		return bodyPath(e.X)
	}
	return nil
}

// ExprSpan is the source span of an expression.
func ExprSpan(e syntax.Expr) source.Span { return bodySpan(e) }

func bodySpan(e syntax.Expr) source.Span {
	switch e := e.(type) {
	case *syntax.PathExpr:
		return e.Sp
	case *syntax.Lit:
		return e.Sp
	case *syntax.UnaryExpr:
		return e.Sp
	case *syntax.BinaryExpr:
		return e.Sp
	case *syntax.CallExpr:
		return e.Sp
	case *syntax.TypedCallExpr:
		return e.Sp
	case *syntax.IndexExpr:
		return e.Sp
	case *syntax.ParenExpr:
		return e.Sp
	case *syntax.UnitExpr:
		return e.Sp
	case *syntax.ArrayExpr:
		return e.Sp
	case *syntax.IfExpr:
		return e.Sp
	case *syntax.MatchExpr:
		return e.Sp
	case *syntax.ArmReturn:
		return e.Sp
	case *syntax.ArmBreak:
		return e.Sp
	case *syntax.ArmContinue:
		return e.Sp
	case *syntax.SelectExpr:
		return e.Sp
	case *syntax.TryExpr:
		return e.Sp
	case *syntax.LayoutExpr:
		return e.Sp
	case *syntax.MoveExpr:
		return e.Sp
	}
	return source.Span{}
}

// projectedTemporary reports a field or element projection of a value that
// is not a place: the traversed array is part of a larger temporary.
func projectedTemporary(info *Info, e syntax.Expr) bool {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.SelectExpr, *syntax.IndexExpr:
		return !IterBorrows(info, e)
	}
	return false
}
