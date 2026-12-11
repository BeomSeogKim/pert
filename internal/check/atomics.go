package check

import (
	"slices"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

// atomicType is the H14 cell.
func atomicType() *types.Named { return nominalType("AtomicU32") }

// IsAtomic identifies the H14 cell, whose u32 representation is accessed
// only through the atomic operations (K17).
func IsAtomic(t types.Type) bool { return t == types.Type(atomicType()) }

// HoldsAtomic reports a type whose storage holds a live H14 cell: the cell
// itself, or an array, struct field, Option or Result payload or variant
// payload holding one. Such storage is never duplicated (O2) and is lent by
// address (K17), so every atomic operation reaches the one representation.
func HoldsAtomic(t types.Type) bool {
	return holdsAtomic(t, make(map[*types.TypeName]bool))
}

func holdsAtomic(t types.Type, active map[*types.TypeName]bool) bool {
	switch t := t.(type) {
	case *types.Array:
		return holdsAtomic(t.Elem, active)
	case *types.Option:
		return holdsAtomic(t.Elem, active)
	case *types.Result:
		return holdsAtomic(t.Ok, active) || holdsAtomic(t.Err, active)
	case *types.Named:
		if IsAtomic(t) {
			return true
		}
		if active[t.Obj] {
			return false
		}
		active[t.Obj] = true
		defer delete(active, t.Obj)
		for _, f := range t.Obj.Fields {
			if holdsAtomic(f.Type, active) {
				return true
			}
		}
		for _, v := range t.Obj.Variants {
			if slices.ContainsFunc(v.Payloads, func(p types.Type) bool { return holdsAtomic(p, active) }) {
				return true
			}
		}
	}
	return false
}

// atomicOrders gives the H15 and K16 orderings each operation permits.
var atomicOrders = map[string][]string{
	"atomic_load":      {"Relaxed", "Acquire", "SeqCst"},
	"atomic_store":     {"Relaxed", "Release", "SeqCst"},
	"atomic_fetch_add": {"Relaxed", "Acquire", "Release", "AcqRel", "SeqCst"},
}

// atomicSite is one ordering argument: the operation it orders, the module
// it is evaluated in, and its target-neutral value ("" when target data
// decides it, G8).
type atomicSite struct {
	op    string
	mod   *Module
	order string
}

// atomicOrder checks an ordering argument (H15, K16): it must evaluate
// under I19 to a variant the operation permits, else THREAD.0007. A value
// that depends on target data is checked for each declared target
// (atomicTargetFindings).
func (c *bodyChecker) atomicOrder(op string, e syntax.Expr) {
	if c.info.atomicSites == nil {
		c.info.atomicSites = make(map[syntax.Expr]atomicSite)
	}
	site := atomicSite{op: op, mod: c.mod}
	if c.target.ID == "" && c.targetDependent(e, make(map[*Const]bool)) {
		c.info.atomicSites[e] = site
		c.info.atomicTargetSites = append(c.info.atomicTargetSites, e)
		return
	}
	order, ok := c.evalAtomicOrder(op, e)
	if !ok {
		c.report("THREAD.0007", bodySpan(e), atomicOrderMessage(op))
		return
	}
	site.order = order
	c.info.atomicSites[e] = site
}

func (c *bodyChecker) evalAtomicOrder(op string, e syntax.Expr) (string, bool) {
	t := c.info.Types[e]
	v, fail := c.evalLength(e, t, make(map[*Const]bool))
	if fail != nil || v.variant == nil || !types.Identical(v.typ, t) || !slices.Contains(atomicOrders[op], v.variant.Name()) {
		return "", false
	}
	return v.variant.Name(), true
}

func atomicOrderMessage(op string) string {
	return op + " requires a constant AtomicOrdering from its permitted set"
}

// atomicTargetFindings checks, for one declared target, each ordering that
// target data decides (G8, H15, K16).
func (prog *Program) atomicTargetFindings(c *bodyChecker, report func(string, source.Span, string)) {
	for _, e := range prog.Info.atomicTargetSites {
		site := prog.Info.atomicSites[e]
		c.mod = site.mod
		if _, ok := c.evalAtomicOrder(site.op, e); !ok {
			report("THREAD.0007", bodySpan(e), atomicOrderMessage(site.op))
		}
	}
}

// AtomicOrder is the H16 ordering an atomic operation's ordering argument
// e has on target d, as checked by Bodies or for that target.
func (prog *Program) AtomicOrder(e syntax.Expr, d targetfile.Descriptor) string {
	site, ok := prog.Info.atomicSites[e]
	if !ok || site.order != "" {
		return site.order
	}
	c := &bodyChecker{typeChecker: newTypeChecker(prog), ptrBits: d.PointerBits, target: d}
	c.mod = site.mod
	order, _ := c.evalAtomicOrder(site.op, e)
	return order
}

// atomicBypass reports THREAD.0008 for an access that writes the storage
// of a live cell other than through the atomic operations: an assignment
// or a writable loan (H14, H16, K17).
func (c *bodyChecker) atomicBypass(t types.Type, at source.Span, what string) {
	switch s := t.(type) {
	case *types.Slice:
		t = s.Elem // a writable slice lends its elements' storage
	case *types.View:
		t = s.Seq
		if s, ok := t.(*types.Slice); ok {
			t = s.Elem
		}
	}
	if t != nil && HoldsAtomic(t) {
		c.report("THREAD.0008", at, what+" bypasses the atomic operations of an AtomicU32")
	}
}
