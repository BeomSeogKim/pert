// Package lower builds the milestone typed IR from checked Pert syntax.
package lower

import (
	"fmt"
	"strings"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

var (
	unit    = types.Typ[types.Unit]
	size    = types.Typ[types.Usize]
	boolean = types.Typ[types.Bool]
)

// Module lowers the functions of m for target after Collect, Resolve,
// DeclTypes and Bodies have succeeded. It skips @test functions and
// reports constructs outside the milestone subset.
func Module(prog *check.Program, m *check.Module, target string) (*ir.Module, error) {
	return module(prog, m, target, nil)
}

// TestModule lowers m as Module does, and also those of its @test
// functions that tests holds, which only the test plan compiles (X1, X29).
func TestModule(prog *check.Program, m *check.Module, target string, tests map[*syntax.FnDecl]bool) (*ir.Module, error) {
	return module(prog, m, target, tests)
}

func module(prog *check.Program, m *check.Module, target string, tests map[*syntax.FnDecl]bool) (*ir.Module, error) {
	out := &ir.Module{Path: m.Path, Target: target}
	descriptor := prog.TargetDescriptor(target)
	descriptor.ID = target
	for _, decl := range m.File.Decls {
		var name *syntax.Ident
		var params []*syntax.Param
		var span source.Span
		var body *syntax.Block
		var exported, externSymbol string
		extern, cabi := false, false
		switch d := decl.(type) {
		case *syntax.FnDecl:
			if !tests[d] && attr(d.Attrs, "test") != nil {
				continue
			}
			name, params, span, body = d.Name, d.Params, d.Sp, d.Body
			if a := attr(d.Attrs, "export"); a != nil {
				cabi = true
				if len(a.Args) != 1 || a.Args[0].Key != nil {
					return nil, fmt.Errorf("%s: @export requires a symbol", a.Sp.At())
				}
				symbol, ok := a.Args[0].Value.(*syntax.Lit)
				if !ok || symbol.Kind != "text" {
					return nil, fmt.Errorf("%s: @export requires a text symbol", a.Sp.At())
				}
				exported = lit.Text(symbol.Text)
				if exported == "" || strings.ContainsRune(exported, 0) {
					return nil, fmt.Errorf("%s: @export requires a nonempty, NUL-free symbol", a.Sp.At())
				}
			}
		case *syntax.ExternDecl:
			name, params, span = d.Name, d.Params, d.Sp
			extern, cabi = true, true
			// A13, I17: keep the C symbol separate from the Pert declaration ID.
			externSymbol = lit.Text(d.Lib.Text)
			if externSymbol == "" || strings.ContainsRune(externSymbol, 0) {
				return nil, fmt.Errorf("%s: extern(C) requires a nonempty, NUL-free symbol", d.Lib.Sp.At())
			}
		default:
			continue
		}

		obj := prog.Info.Defs[name].(*check.Func)
		fn := &ir.Func{
			Name: declID(obj), Span: span, Result: obj.Type.Result,
			Extern: extern, ExternSymbol: externSymbol, Exported: exported, CABI: cabi,
		}
		b := builder{
			program: prog, info: prog.Info, fn: fn, target: descriptor,
			addressed: make(map[check.Object]bool),
			bindings:  make(map[check.Object]binding),
			test:      tests[declOf(decl)],
		}
		var lent []*ir.Slot
		for i, p := range params {
			t := obj.Type.Params[i].Type
			if p.Mode == syntax.Write {
				// O8, O10: the callee receives the caller's place: a
				// {ptr, len} view for a slice, otherwise a pointer that
				// backs the parameter's slot.
				if _, slice := t.(*types.Slice); slice {
					fn.Params = append(fn.Params, b.value(t))
					lent = append(lent, nil)
					continue
				}
				ptr := b.value(&types.RawPtr{Elem: t})
				fn.Params = append(fn.Params, ptr)
				slot := &ir.Slot{ID: len(fn.Slots), Name: p.Name.Name, Type: t, Ref: ptr}
				fn.Slots = append(fn.Slots, slot)
				lent = append(lent, slot)
				continue
			}
			if lentRead(obj.Type, i) {
				if cabi {
					// I7, T12: the C ABI passes the array by value.
					return nil, fmt.Errorf("%s: %s: unsupported returned view of a by-value parameter holding an array", fn.Name, p.Sp.At())
				}
				// I7, O19: the returned view's origin is the caller's
				// storage, reached through a pointer as for a write
				// parameter; the callee never writes it.
				ptr := b.value(&types.RawPtr{Elem: t})
				fn.Params = append(fn.Params, ptr)
				slot := &ir.Slot{ID: len(fn.Slots), Name: p.Name.Name, Type: t, Ref: ptr}
				fn.Slots = append(fn.Slots, slot)
				lent = append(lent, slot)
				continue
			}
			lent = append(lent, nil)
			fn.Params = append(fn.Params, b.value(t))
		}
		if body != nil {
			b.cleanup = check.FunctionCleanup(prog, target, obj.Fn)
			b.temporaries = make(map[syntax.Expr]*ir.Value)
			for _, site := range b.cleanup.Sites {
				if site.Value != nil {
					b.temporaries[site.Value] = nil
					b.temporaries[ungroup(site.Value)] = nil // T153: a parenthesized conditional
				}
			}
			b.scan(body)
			if b.err != nil {
				return nil, fmt.Errorf("%s: %w", fn.Name, b.err)
			}
			b.current = b.block()
			b.current.Params = fn.Params
			b.conditionalFlags()
			for i, p := range params {
				if lent[i] != nil {
					if p.Name.Name != "_" {
						b.bindings[b.info.Defs[p.Name]] = binding{slot: lent[i]}
					}
					continue
				}
				b.bind(p.Name, fn.Params[i], p.Sp)
			}
			b.stmts(body)
			if b.live() {
				if result := obj.Type.Result; result == nil || result == unit {
					b.end(&ir.Return{})
				} else {
					// S11, G30, G31: check proved for this target that no
					// path completes normally; a path that lowering kept,
					// such as an arm selected by a target constant, never
					// runs, so it ends in the unreachable trap.
					end := body.Sp
					end.Start = end.End - 1
					b.end(&ir.Trap{Kind: "unreachable_executed", Site: end})
				}
			}
		}
		if b.err != nil {
			return nil, fmt.Errorf("%s: %w", fn.Name, b.err)
		}
		out.Funcs = append(out.Funcs, fn)
	}
	return out, nil
}

func declOf(decl syntax.Decl) *syntax.FnDecl {
	fn, _ := decl.(*syntax.FnDecl)
	return fn
}

// TestClosure adds to tests every @test function that a test in it names,
// directly or through another test, so that the test plan compiles the
// callee with its caller (X1).
func TestClosure(info *check.Info, tests map[*syntax.FnDecl]bool) {
	var all []*syntax.FnDecl
	for _, obj := range info.Defs {
		if fn, ok := obj.(*check.Func); ok && fn.Fn != nil && attr(fn.Fn.Attrs, "test") != nil {
			all = append(all, fn.Fn)
		}
	}
	for changed := true; changed; {
		changed = false
		for id, obj := range info.Uses {
			callee, ok := obj.(*check.Func)
			if !ok || callee.Fn == nil || tests[callee.Fn] || attr(callee.Fn.Attrs, "test") == nil {
				continue
			}
			for _, caller := range all {
				if tests[caller] && caller.Sp.File == id.Sp.File && caller.Sp.Start <= id.Sp.Start && id.Sp.End <= caller.Sp.End {
					tests[callee.Fn] = true
					changed = true
					break
				}
			}
		}
	}
}

func attr(attrs []*syntax.Attr, name string) *syntax.Attr {
	for _, a := range attrs {
		if a.Name.Name == name {
			return a
		}
	}
	return nil
}

func declID(fn *check.Func) string { return fn.Module.Path + "::" + fn.Name() }

type binding struct {
	value *ir.Value
	slot  *ir.Slot
}

type builder struct {
	program     *check.Program
	info        *check.Info
	fn          *ir.Func
	target      targetfile.Descriptor // pinned target constants (G8, G12)
	current     *ir.Block
	nextValue   int
	bindings    map[check.Object]binding
	cleanup     check.CleanupPlan
	temporaries map[syntax.Expr]*ir.Value
	// mixedFlags holds, for a conditional of CleanupPlan.Mixed and each
	// of its owned arms, the slot recording that an owned arm made its
	// value (T142).
	mixedFlags map[syntax.Expr]*ir.Slot
	// condFlags holds, for each temporary of CleanupPlan.Conditional, the
	// slot recording that it was made and not yet released. A mixed
	// conditional shares this slot with its owned arms (O36, O37, I2).
	condFlags map[syntax.Expr]*ir.Slot
	// condValues holds each such temporary's value once a path made it.
	condValues map[syntax.Expr]*ir.Slot
	// addrArms holds the conditionals lent as places: their arms yield
	// addresses (addrOf, O36, B-14, T145).
	addrArms map[syntax.Expr]bool
	// subjectAddr is the address of the match subject whose payloads are
	// bound at their places (T152).
	subjectAddr *ir.Value
	addressed   map[check.Object]bool
	loop        *loop
	tasks       []threadContext
	test        bool // the function is a @test (X1)
	err         error
}

func (b *builder) excluded(arm any) bool {
	return b.program.TargetArmExcluded(b.target.ID, arm)
}

func (b *builder) live() bool { return b.current != nil && b.err == nil }

func (b *builder) unsupported(site source.Span, format string, args ...any) {
	if b.err == nil {
		b.err = fmt.Errorf("%s: unsupported %s", site.At(), fmt.Sprintf(format, args...))
	}
}

func (b *builder) value(t types.Type) *ir.Value {
	v := &ir.Value{ID: b.nextValue, Type: t}
	b.nextValue++
	return v
}

func (b *builder) block(params ...types.Type) *ir.Block {
	block := &ir.Block{ID: len(b.fn.Blocks)}
	for _, t := range params {
		block.Params = append(block.Params, b.value(t))
	}
	b.fn.Blocks = append(b.fn.Blocks, block)
	return block
}

func (b *builder) end(term ir.Term) {
	b.current.Term = term
	b.current = nil
}

// I7: keep every emitted operation's type and source site.
func (b *builder) emit(op ir.Op, t types.Type, site source.Span) *ir.Value {
	op.Site = site
	if t != nil {
		op.Result = b.value(t)
	}
	b.current.Ops = append(b.current.Ops, &op)
	return op.Result
}

func (b *builder) constant(t types.Type, text string, site source.Span) *ir.Value {
	return b.emit(ir.Op{Kind: ir.Const, Lit: text}, t, site)
}

func (b *builder) slot(name string, val *ir.Value, site source.Span) *ir.Slot {
	slot := &ir.Slot{ID: len(b.fn.Slots), Name: name, Type: val.Type}
	b.fn.Slots = append(b.fn.Slots, slot)
	b.emit(ir.Op{Kind: ir.Store, Slot: slot, Args: []*ir.Value{val}}, nil, site)
	return slot
}

func (b *builder) bind(id *syntax.Ident, val *ir.Value, site source.Span) {
	if id.Name == "_" {
		return
	}
	obj := b.info.Defs[id]
	local, _ := obj.(*check.Local)
	if b.addressed[obj] || local != nil && local.Var {
		b.bindings[obj] = binding{slot: b.slot(id.Name, val, site)}
	} else {
		b.bindings[obj] = binding{value: val}
	}
}

func (b *builder) use(path *syntax.Path) check.Object {
	return b.info.Uses[path.Segs[len(path.Segs)-1]]
}

func (b *builder) object(e syntax.Expr) check.Object {
	for {
		switch x := e.(type) {
		case *syntax.PathExpr:
			return b.use(x.Path)
		case *syntax.ParenExpr:
			// The parentheses do not change the place or direct callee.
			e = x.X
		default:
			return nil
		}
	}
}

// holdsArray reports whether a by-value t holds array storage, directly
// or in a struct field, that a borrow could project (O18, Y23).
// lentRead reports a non-write parameter that holds an array and is the
// origin of the returned view: the caller lends its storage by address
// (I7, O19), so the view never points into a callee-local copy.
func lentRead(f *types.Func, i int) bool {
	p := f.Params[i]
	if p.Mode == syntax.Read && check.LargeArray(p.Type) {
		return true // T135: a large array is lent by address, never copied
	}
	if p.Mode == syntax.Read && check.HoldsAtomic(p.Type) {
		return true // K17: a shared cell is lent by address, never copied
	}
	return p.Mode != syntax.Write && holdsArray(p.Type) && f.Origin.Kind == types.ParamOrigin && f.Origin.Param == i
}

func holdsArray(t types.Type) bool {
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
		return holdsArrayIn(t.Elem, active) // T152: a payload bound at its place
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

func isVariant(t types.Type) bool {
	switch t := t.(type) {
	case *types.Named:
		return t.Obj.Kind == types.EnumType
	case *types.Option, *types.Result:
		return true
	default:
		return false
	}
}
