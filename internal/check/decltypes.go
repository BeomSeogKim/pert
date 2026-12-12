package check

import (
	"fmt"
	"math/big"
	"sort"
	"sync"

	"pert/internal/diag"
	"pert/internal/lit"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

// DeclTypesTarget elaborates a fresh program's declarations for target
// (G9, T9, I19). Bodies must use the same target and program.
func DeclTypesTarget(prog *Program, target string) []diag.Occurrence {
	prog.declarationTarget = prog.TargetDescriptor(target)
	return DeclTypes(prog)
}

// DeclTypes computes the types of every declaration of prog after Collect
// and Resolve: Func.Type, Const.Type, struct Fields and enum Variant
// payloads, and prog.Info.TypeOf for every syntax type in a declaration.
// It reports in module order then offset order.
func DeclTypes(prog *Program) []diag.Occurrence {
	c := newTypeChecker(prog)
	c.shapes = make(map[*types.TypeName]int)
	c.discriminants = make(map[*syntax.Variant]int)
	c.blockedDiscriminants = make(map[*syntax.Variant]*lengthFailure)
	c.reportedDeclCycles = make(map[syntax.Expr]bool)
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			c.mod = mod
			for _, decl := range mod.File.Decls {
				c.decl(decl)
			}
		}
	}
	for _, check := range c.afterDeclTypes {
		check()
	}
	var diagnostics []diag.Occurrence
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			local := c.diagnostics[mod]
			sort.SliceStable(local, func(i, j int) bool {
				return local[i].Span.(diag.Span).Start < local[j].Span.(diag.Span).Start
			})
			diagnostics = append(diagnostics, local...)
		}
	}
	return diagnostics
}

// typeChecker turns syntax types into types.Type. The body checker reuses
// one value of it, setting mod to the module whose declaration it visits.
type typeChecker struct {
	info                 *Info
	mod                  *Module
	visiting             map[*Const]bool
	diagnostics          map[*Module][]diag.Occurrence
	declarationTarget    targetfile.Descriptor
	shapes               map[*types.TypeName]int // index on constStack while active, -1 after elaboration
	discriminants        map[*syntax.Variant]int // index on constStack while active, -1 after evaluation
	blockedDiscriminants map[*syntax.Variant]*lengthFailure
	constStack           []constantDefinition
	reportedDeclCycles   map[syntax.Expr]bool
	shapeCycleStart      int
	discriminantEval     *discriminantEvaluation
	afterDeclTypes       []func()
}

type constantDefinition struct {
	expr syntax.Expr
	mod  *Module
}

// A shape reached while trying to find an enum match can temporarily
// need an active declaration (I19).
type discriminantEvaluation struct {
	layoutFailure *lengthFailure
}

func (c *typeChecker) deferDeclCheck(check func()) {
	mod := c.mod
	c.afterDeclTypes = append(c.afterDeclTypes, func() {
		c.mod = mod
		check()
	})
}

func newTypeChecker(prog *Program) *typeChecker {
	if prog.Info == nil {
		prog.Info = NewInfo()
	}
	if prog.Info.TypeOf == nil {
		prog.Info.TypeOf = make(map[syntax.Type]types.Type)
	}
	if prog.Info.Discriminants == nil {
		prog.Info.Discriminants = make(map[*syntax.Variant]*big.Int)
	}
	return &typeChecker{
		info:              prog.Info,
		visiting:          make(map[*Const]bool),
		diagnostics:       make(map[*Module][]diag.Occurrence),
		declarationTarget: prog.declarationTarget,
	}
}

func (c *typeChecker) report(code string, span source.Span, message string) {
	c.diagnostics[c.mod] = append(c.diagnostics[c.mod], diag.At(code, diag.Error, span, message))
}

var invalid = types.Typ[types.Invalid]

// nominal holds the prelude types without a constructor (B3), one per name
// for every checker, so that a body checker sees the same type as a signature.
var (
	nominalMu sync.Mutex
	nominal   = make(map[string]*types.Named)
)

func nominalType(name string) *types.Named {
	nominalMu.Lock()
	defer nominalMu.Unlock()
	if n := nominal[name]; n != nil {
		return n
	}
	n := &types.Named{Obj: &types.TypeName{Name: name, Kind: types.StructType}}
	nominal[name] = n
	return n
}

// builtinModule reports a path that starts at a built-in module, which
// Resolve records by its head only and does not check further.
func (c *typeChecker) builtinModule(path *syntax.Path) bool {
	module, ok := c.info.Uses[path.Segs[0]].(*ModuleObj)
	return ok && module.Builtin != ""
}

// typeOf resolves one syntax type in the scope of module c.mod and records
// it in Info.TypeOf. A type that cannot be formed is types.Typ[Invalid].
func (c *typeChecker) typeOf(t syntax.Type) types.Type {
	if typ := c.info.TypeOf[t]; typ != nil && c.declarationTarget.ID != "" {
		return typ
	}
	var typ types.Type = invalid
	switch t := t.(type) {
	case *syntax.NamedType:
		typ = c.named(t)
	case *syntax.UnitType:
		typ = types.Typ[types.Unit]
	case *syntax.ArrayType:
		typ = c.array(t)
	case *syntax.FnType:
		typ = c.function(t)
	}
	if c.discriminantEval == nil || c.discriminantEval.layoutFailure == nil {
		c.info.TypeOf[t] = typ
	}
	return typ
}

// T26, T28, T31, B3: names resolve through Info.Uses.
func (c *typeChecker) named(t *syntax.NamedType) types.Type {
	args := make([]types.Type, len(t.Args))
	for i, arg := range t.Args {
		args[i] = c.typeOf(arg)
	}
	segs := t.Path.Segs
	obj := c.info.Uses[segs[len(segs)-1]]
	if obj == nil {
		if !c.builtinModule(t.Path) {
			return invalid // Resolve reported the name
		}
		if len(segs) == 2 {
			obj = c.mod.Scope.Parent.Lookup(segs[0].Name + "::" + segs[1].Name)
		}
		if obj == nil {
			c.report("TYPE.0006", t.Sp, fmt.Sprintf("%q is not a type", t.Path.Segs[len(segs)-1].Name))
			return invalid
		}
	}

	switch obj := obj.(type) {
	case *TypeObj:
		if !c.arity(t, 0) {
			return invalid
		}
		return obj.Named
	case *Builtin:
		if obj.Kind == BuiltinType {
			return c.builtin(t, obj.Ident, args)
		}
	}
	c.report("TYPE.0006", t.Sp, fmt.Sprintf("%q is not a type", segs[len(segs)-1].Name))
	return invalid
}

// arity reports whether t has want type arguments, and TYPE.0006 when not.
func (c *typeChecker) arity(t *syntax.NamedType, want int) bool {
	if len(t.Args) == want && (want > 0) == (t.Args != nil) {
		return true
	}
	c.report("TYPE.0006", t.Sp, fmt.Sprintf("%q takes %d type arguments, found %d",
		t.Path.Segs[len(t.Path.Segs)-1].Name, want, len(t.Args)))
	return false
}

func (c *typeChecker) builtin(t *syntax.NamedType, name string, args []types.Type) types.Type {
	switch name {
	case "Slice", "Option", "RawPtr", "View":
		if !c.arity(t, 1) {
			return invalid
		}
	case "Result":
		if !c.arity(t, 2) {
			return invalid
		}
	default:
		if !c.arity(t, 0) {
			return invalid
		}
	}
	switch name {
	case "Slice":
		return &types.Slice{Elem: args[0]}
	case "Option":
		return &types.Option{Elem: args[0]}
	case "Result":
		return &types.Result{Ok: args[0], Err: args[1]}
	case "RawPtr":
		return &types.RawPtr{Elem: args[0]}
	case "View":
		return c.view(t, args[0])
	case "Bytes":
		return &types.Slice{Elem: types.Typ[types.U8]}
	case "never":
		return types.Typ[types.Never]
	}
	if b := types.ByName[name]; b != nil {
		return b
	}
	return nominalType(name)
}

// view builds View<seq> with the origin written after it (T12, Y9).
func (c *typeChecker) view(t *syntax.NamedType, seq types.Type) types.Type {
	switch seq.(type) {
	case *types.Slice, *types.Array:
	default:
		if seq != types.Typ[types.Text] && seq != invalid {
			c.report("TYPE.0006", t.Sp, fmt.Sprintf("View of %s: the type is not a Slice, Bytes, Text or array", seq))
			return invalid
		}
	}
	v := &types.View{Seq: seq}
	switch from := t.From; {
	case from == nil:
	case from.Static:
		v.Origin = types.Origin{Kind: types.StaticOrigin}
	default:
		v.Origin = types.Origin{Kind: types.ParamOrigin, Name: from.Name.Name}
	}
	return v
}

// T25: a function type keeps modes, the result and the noalloc contract.
func (c *typeChecker) function(t *syntax.FnType) types.Type {
	f := &types.Func{Noalloc: t.Kind == syntax.NoallocFn, C: t.Kind == syntax.ExternCFn, Result: types.Typ[types.Unit]}
	for _, param := range t.Params {
		f.Params = append(f.Params, types.Param{Mode: param.Mode, Type: c.typeOf(param.Type)})
		c.writeViewParam(param.Mode, param.Type, f.Params[len(f.Params)-1].Type)
	}
	if t.Result != nil {
		f.Result = c.typeOf(t.Result)
		f.Origin = resultOrigin(t.Result, len(t.Params), func(i int) *syntax.Ident { return t.Params[i].Name })
	}
	return f
}

// array resolves [T; N] (T9).
func (c *typeChecker) array(t *syntax.ArrayType) types.Type {
	elem := c.typeOf(t.Elem)
	n, ok := c.length(t)
	if !ok {
		return invalid
	}
	return &types.Array{Elem: elem, Len: n}
}

// T9, T29, I19: the length is a constant usize evaluated by the stage-0
// constant evaluator. A name that Resolve could not bind was reported there.
func (c *typeChecker) length(t *syntax.ArrayType) (uint64, bool) {
	delete(c.info.failedLengthImports, t)
	if path, ok := t.Len.(*syntax.PathExpr); ok && c.info.Uses[path.Path.Segs[len(path.Path.Segs)-1]] == nil {
		if root := c.info.failedImports[path.Path]; root != nil {
			c.info.failedLengthImports[t] = root
		}
		if c.builtinModule(path.Path) {
			// Q35 (T152): an absent member of a built-in module has no
			// value binding, as in any other value expression.
			c.report("NAME.0001", path.Sp, "the built-in module has no such value member")
		}
		return 0, false
	}
	if typ := establishedType(c.info, t.Len); typ != nil && typ != types.Typ[types.Usize] {
		// T37 (T162): a length whose established type is not usize is
		// TYPE.0001, which Bodies reports, and is not evaluated.
		if c.info.failedLengths == nil {
			c.info.failedLengths = make(map[*syntax.ArrayType]*lengthFailure)
		}
		c.info.failedLengths[t] = &lengthFailure{code: "CONST.0002", expr: t.Len}
		return 0, false
	}
	value, fail := c.declConst(t.Len, types.Typ[types.Usize], c.declarationTarget)
	if fail != nil && len(fail.declCycle) != 0 {
		if c.discriminantEval != nil {
			c.discriminantEval.layoutFailure = fail
			return 0, false
		}
		c.reportDiscriminantCycle(fail)
	}
	if fail != nil && fail.premise {
		c.reportArity(fail.expr) // S26, B4, D6 (T157)
		return 0, false
	}
	c.reportConstForms(t.Len, "array length uses a form outside constant expressions", fail)
	if fail == nil && value.typ != types.Typ[types.Usize] {
		fail = &lengthFailure{code: "CONST.0002", expr: t.Len}
	}
	if fail == nil {
		return value.number.Uint64(), true
	}
	if fail.importRoot != nil {
		c.info.failedLengthImports[t] = fail.importRoot
	}
	if fail.code == "CONST.0002" && !fail.outside || fail.binaryTyping() {
		// D6: Bodies types the length first; a type error there is the
		// cause, and this failure is reported only without one.
		if c.info.failedLengths == nil {
			c.info.failedLengths = make(map[*syntax.ArrayType]*lengthFailure)
		}
		c.info.failedLengths[t] = fail
		return 0, false
	}
	c.reportDeclConst(fail, t.Len, "cannot evaluate required array length as a constant usize")
	return 0, false
}

// D6, D27, T9: a required type can depend on a missing binding in a
// component type or on a failed evaluation of its array length.
func (info *Info) requiredTypeImportFailure(t syntax.Type) *Import {
	switch t := t.(type) {
	case *syntax.NamedType:
		if root := info.failedImports[t.Path]; root != nil {
			return root
		}
		for _, arg := range t.Args {
			if root := info.requiredTypeImportFailure(arg); root != nil {
				return root
			}
		}
	case *syntax.ArrayType:
		if root := info.requiredTypeImportFailure(t.Elem); root != nil {
			return root
		}
		// T37: a non-usize length can be established by typing after
		// declaration elaboration, for example at a forward reference.
		if typ := info.Types[t.Len]; typ != nil && typ != invalid && typ != types.Typ[types.Usize] {
			return nil
		}
		return info.failedLengthImports[t]
	case *syntax.FnType:
		for _, param := range t.Params {
			if root := info.requiredTypeImportFailure(param.Type); root != nil {
				return root
			}
		}
		return info.requiredTypeImportFailure(t.Result)
	}
	return nil
}

// reportDeclConst reports a failed declaration constant at the failing
// subexpression when it is in the module being checked, else at e.
func (c *typeChecker) reportDeclConst(fail *lengthFailure, e syntax.Expr, message string) {
	if !reportedHere(fail, e) {
		return
	}
	sp := bodySpan(fail.expr)
	if sp.File != c.mod.Src {
		sp = bodySpan(e)
	}
	switch _, literal := fail.expr.(*syntax.Lit); {
	case fail.message != "":
		message = fail.message
	case fail.gap:
		message = gapMessage
	case fail.code == UnsupportedCode:
		message = "constant expression depending on the target not supported in a declaration in stage 0"
	case fail.code == "CONST.0003" && literal:
		// T2: a literal outside its type is a typing error, not an
		// evaluation failure.
		fail.code, message = "TYPE.0003", "numeric literal is outside its type"
	}
	c.report(fail.code, sp, message)
}

// constType computes the type of k once, in k's own module.
func (c *typeChecker) constType(k *Const) types.Type {
	if k.Type != nil {
		return k.Type
	}
	if c.visiting[k] {
		return invalid
	}
	c.visiting[k] = true
	saved := c.mod
	c.mod = k.Module
	typ := c.typeOf(k.Decl.Type)
	if c.discriminantEval == nil || c.discriminantEval.layoutFailure == nil {
		k.Type = typ
	}
	c.mod = saved
	delete(c.visiting, k)
	return typ
}

func (c *typeChecker) decl(decl syntax.Decl) {
	switch d := decl.(type) {
	case *syntax.FnDecl:
		if f, ok := c.info.Defs[d.Name].(*Func); ok {
			f.Type = c.signature(d.Attrs, d.Params, d.Result, true)
		}
	case *syntax.ExternDecl:
		if f, ok := c.info.Defs[d.Name].(*Func); ok {
			f.Type = c.signature(d.Attrs, d.Params, d.Result, false)
		}
	case *syntax.ConstDecl:
		if k, ok := c.info.Defs[d.Name].(*Const); ok {
			c.constType(k)
		}
	case *syntax.StructDecl:
		if o, ok := c.info.Defs[d.Name].(*TypeObj); ok {
			c.shape(o)
		}
	case *syntax.EnumDecl:
		if o, ok := c.info.Defs[d.Name].(*TypeObj); ok {
			c.shape(o)
			c.enum(d)
		}
	}
}

// T25
func (c *typeChecker) signature(attrs []*syntax.Attr, params []*syntax.Param, result syntax.Type, source bool) *types.Func {
	f := &types.Func{Noalloc: attr(attrs, "noalloc") != nil, Result: types.Typ[types.Unit]}
	for _, param := range params {
		f.Params = append(f.Params, types.Param{Mode: param.Mode, Type: c.typeOf(param.Type)})
		if source {
			c.writeViewParam(param.Mode, param.Type, f.Params[len(f.Params)-1].Type)
		}
	}
	if result != nil {
		f.Result = c.typeOf(result)
		f.Origin = resultOrigin(result, len(params), func(i int) *syntax.Ident { return params[i].Name })
	}
	return f
}

// Y9, Y10: the single annotation may appear on an enclosing aggregate.
// Loans diagnoses missing, ambiguous or invalid origins.
func resultOrigin(t syntax.Type, count int, param func(int) *syntax.Ident) types.ResultOrigin {
	var from *syntax.Origin
	switch t := t.(type) {
	case *syntax.NamedType:
		from = t.From
		if from == nil {
			for _, arg := range t.Args {
				if origin := resultOrigin(arg, count, param); origin.Kind != types.NoOrigin {
					return origin
				}
			}
		}
	case *syntax.ArrayType:
		from = t.From
		if from == nil {
			return resultOrigin(t.Elem, count, param)
		}
	}
	if from != nil {
		if from.Static {
			return types.ResultOrigin{Kind: types.StaticOrigin}
		}
		for i := 0; i < count; i++ {
			if p := param(i); p != nil && p.Name == from.Name.Name {
				return types.ResultOrigin{Kind: types.ParamOrigin, Param: i}
			}
		}
	}
	return types.ResultOrigin{}
}

func attr(attrs []*syntax.Attr, name string) *syntax.Attr {
	for _, a := range attrs {
		if a.Name.Name == name {
			return a
		}
	}
	return nil
}

// shape elaborates a nominal type on first use, including a layout query
// that refers to a later declaration (T15, T17, T20, T32).
func (c *typeChecker) shape(o *TypeObj) bool {
	obj := o.Named.Obj
	if index, seen := c.shapes[obj]; seen {
		if index >= 0 {
			c.shapeCycleStart = index
			return false
		}
		return true
	}
	c.shapes[obj] = len(c.constStack)
	saved := c.mod
	c.mod = o.Module
	switch d := obj.Decl.(type) {
	case *syntax.StructDecl:
		obj.Fields = nil
		for _, field := range d.Fields {
			obj.Fields = append(obj.Fields,
				&types.Field{Name: field.Name.Name, Type: c.typeOf(field.Type), Vis: field.Vis})
		}
	case *syntax.EnumDecl:
		for i, variant := range d.Variants {
			v := obj.Variants[i]
			v.Payload, v.Payloads = nil, nil
			for j, payload := range variant.Payload {
				typ := c.typeOf(payload)
				if j == 0 {
					v.Payload = typ
				}
				v.Payloads = append(v.Payloads, typ)
			}
		}
	}
	c.mod = saved
	if c.discriminantEval != nil && c.discriminantEval.layoutFailure != nil {
		delete(c.shapes, obj)
		return false
	}
	c.shapes[obj] = -1
	return true
}

// enum checks the discriminants in source order (T21, T36). A lookup
// may already have evaluated some of their initializers.
func (c *typeChecker) enum(d *syntax.EnumDecl) {
	backing, repr := "", attr(d.Attrs, "repr")
	if repr != nil {
		backing = unsignedRepr(repr)
		if backing == "" {
			return // T17 checks the attribute itself
		}
	}
	seen := make(map[string]bool)
	missing := false
	for _, variant := range d.Variants {
		switch {
		case repr == nil && variant.Discr != nil:
			if !missing {
				// T21, Y8, Q2 (T161): the missing @repr is one premise,
				// reported once per enum.
				c.report("TYPE.0016", variant.Sp, "an explicit discriminant requires @repr with an unsigned integer type")
				missing = true
			}
			// T34: a form outside constant expressions is reported
			// whatever the backing type.
			c.reportConstForms(variant.Discr, "discriminant uses a form outside constant expressions", nil)
		case repr == nil:
		case variant.Discr == nil:
			if len(variant.Payload) == 0 {
				c.report("TYPE.0017", variant.Sp, fmt.Sprintf("variant %q has no discriminant", variant.Name.Name))
			}
		default:
			if fail := c.resolveDiscriminant(variant, backing, c.mod); fail != nil {
				c.reportDiscriminantCycle(fail)
				c.discriminants[variant] = -1
				clear(c.blockedDiscriminants)
				c.reportConstForms(variant.Discr, "discriminant uses a form outside constant expressions", fail)
			}
			if value := c.info.Discriminants[variant]; value != nil {
				key := value.String()
				if seen[key] {
					c.report("TYPE.0018", variant.Sp, fmt.Sprintf("discriminant of %q repeats an earlier value", variant.Name.Name))
				}
				seen[key] = true
			}
		}
	}
}

// I19, Q34: a lookup may reach an active discriminant while seeking a
// match. Keep that cycle provisional until the required evaluation fails.
func (c *typeChecker) resolveDiscriminant(variant *syntax.Variant, backing string, mod *Module) *lengthFailure {
	if index, seen := c.discriminants[variant]; seen {
		if index < 0 {
			return nil
		}
		return c.declarationCycle(variant.Discr, index)
	}
	if fail := c.blockedDiscriminants[variant]; fail != nil {
		return fail
	}
	index := len(c.constStack)
	known := len(c.info.Discriminants)
	c.discriminants[variant] = index
	c.constStack = append(c.constStack, constantDefinition{variant.Discr, mod})
	saved := c.mod
	enclosingEval := c.discriminantEval
	c.discriminantEval = &discriminantEvaluation{}
	c.mod = mod
	fail := c.discriminant(variant, backing)
	c.mod = saved
	c.discriminantEval = enclosingEval
	c.constStack = c.constStack[:index]
	if fail != nil {
		delete(c.discriminants, variant)
		if len(c.info.Discriminants) == known {
			// The same search cannot make progress until another
			// discriminant becomes known.
			c.blockedDiscriminants[variant] = fail
		}
		return fail
	}
	c.discriminants[variant] = -1
	clear(c.blockedDiscriminants)
	return nil
}

func (c *typeChecker) declarationCycle(e syntax.Expr, start int) *lengthFailure {
	cycle := make(map[constantDefinition]bool)
	for _, def := range c.constStack[start:] {
		cycle[def] = true
	}
	return &lengthFailure{code: "CONST.0001", expr: e, declCycle: cycle}
}

// Q34, D6: report each initializer on the cycle in its defining module.
func (c *typeChecker) reportDiscriminantCycle(fail *lengthFailure) {
	saved := c.mod
	for def := range fail.declCycle {
		if c.reportedDeclCycles[def.expr] {
			continue
		}
		c.reportedDeclCycles[def.expr] = true
		c.mod = def.mod
		c.report("CONST.0001", bodySpan(def.expr), "constant evaluation depends cyclically on this initializer")
	}
	c.mod = saved
}

// unsignedRepr returns the unsigned type named by @repr(U), or "".
func unsignedRepr(a *syntax.Attr) string {
	if len(a.Args) != 1 || a.Args[0].Key != nil {
		return ""
	}
	path, ok := a.Args[0].Value.(*syntax.PathExpr)
	if !ok || len(path.Path.Segs) != 1 {
		return ""
	}
	switch name := path.Path.Segs[0].Name; name {
	case "u8", "u16", "u32", "u64", "usize":
		return name
	}
	return ""
}

// T21, T29, I19: a discriminant is a constant of the backing type; a
// literal, negated or not, outside that type is TYPE.0019.
func (c *typeChecker) discriminant(variant *syntax.Variant, backing string) *lengthFailure {
	target := c.declarationTarget
	width := target.PointerBits
	if width == 0 {
		width = 64 // G1: the target-neutral pass uses the v0 width.
	}
	e := variant.Discr
	if u, ok := e.(*syntax.UnaryExpr); ok && u.Op == "-" {
		e = u.X
	}
	var value *big.Int
	if l, ok := e.(*syntax.Lit); ok && l.Kind == "int" {
		var suffix string
		value, suffix = lit.Int(l.Text)
		if suffix != "" && suffix != backing {
			// T36: a suffix fixes another type than the backing type.
			c.report("TYPE.0001", bodySpan(variant.Discr), fmt.Sprintf("expected %s, found %s", backing, suffix))
			return nil
		}
		if !lit.IntFits(value, e != variant.Discr, backing, width) {
			c.report("TYPE.0019", variant.Sp, fmt.Sprintf("discriminant of %q is outside %s", variant.Name.Name, backing))
			return nil
		}
		if e != variant.Discr {
			value = new(big.Int).Neg(value)
		}
	} else {
		want := types.ByName[backing]
		typed := c.discriminantType(variant.Discr, want, width)
		if fail := c.discriminantEval.layoutFailure; fail != nil {
			return fail
		}
		if !typed {
			c.reportConstForms(variant.Discr, "discriminant uses a form outside constant expressions", nil)
			return nil
		}
		v, fail := c.declConst(variant.Discr, want, target)
		if layout := c.discriminantEval.layoutFailure; layout != nil {
			return layout
		}
		if fail != nil && fail.premise {
			c.reportArity(fail.expr) // S26, B4, D6 (T157)
			return nil
		}
		if fail != nil && len(fail.declCycle) != 0 {
			return fail
		}
		c.reportConstForms(variant.Discr, "discriminant uses a form outside constant expressions", fail)
		if fail == nil && !types.Identical(v.typ, want) {
			// T36: a well-typed discriminant of another type.
			c.report("TYPE.0001", bodySpan(variant.Discr), fmt.Sprintf("expected %s, found %s", backing, v.typ))
			return nil
		}
		if fail != nil {
			message := fmt.Sprintf("cannot evaluate the discriminant of %q as a constant %s", variant.Name.Name, backing)
			if fail.code == "CONST.0002" && !fail.elsewhere() {
				// T34, Q2: the form check can identify a more specific
				// disallowed form once later operand types are known.
				c.deferDeclCheck(func() { c.reportDeclConst(fail, variant.Discr, message) })
			} else {
				c.reportDeclConst(fail, variant.Discr, message)
			}
			return nil
		}
		value = v.number
	}
	c.info.Discriminants[variant] = value
	return nil
}

// T17, T34, T36, G9, G10, Q35, Q37: use ordinary contextual typing for
// a target-dependent discriminant on its target, and for binary operators
// or a layout name used as a value in any required discriminant.
func (c *typeChecker) discriminantType(e syntax.Expr, backing types.Type, width int) bool {
	target := c.declarationTarget
	targetTyped := target.ID != "" && c.targetDependent(e, make(map[*Const]bool))
	needsTyping := targetTyped
	var references []Object
	walkConstExpr(e, func(e syntax.Expr) bool {
		switch e := e.(type) {
		case *syntax.BinaryExpr:
			needsTyping = true
		case *syntax.PathExpr:
			ref := c.info.Uses[e.Path.Segs[len(e.Path.Segs)-1]]
			references = append(references, ref)
			if b, ok := ref.(*Builtin); ok && b.Kind == BuiltinLayout {
				needsTyping = true
			}
		}
		return !c.outsideForm(e)
	})
	if !needsTyping {
		return true
	}
	// Discriminants are typed during declaration elaboration, so the
	// declarations of their operands can still be ahead of this enum.
	seen := make(map[*types.TypeName]bool)
	for _, reference := range references {
		switch o := reference.(type) {
		case *Const:
			c.prepareLayout(c.constType(o), seen)
		case *TypeObj:
			if o.Named != nil {
				c.prepareLayout(o.Named, seen)
			}
		case *VariantObj:
			c.prepareLayout(&types.Named{Obj: o.Enum}, seen)
		}
	}
	if c.info.Types == nil {
		c.info.Types = make(map[syntax.Expr]types.Type)
	}
	b := &bodyChecker{typeChecker: c, ptrBits: width, target: target, decl: true, declConstant: true}
	start := len(c.diagnostics[c.mod])
	result := b.expect(e, backing, "TYPE.0001")
	return result != invalid && len(c.diagnostics[c.mod]) == start
}

// O39: a write parameter of a Pert source function declaration or of a
// function type has no view-bearing type (TYPE.0029 at the type). One
// syntax type is reported once, whichever pass types it.
func (c *typeChecker) writeViewParam(mode syntax.Mode, syntaxType syntax.Type, t types.Type) {
	if mode != syntax.Write || !writeHoldsView(t) {
		return
	}
	if c.info.writeViews == nil {
		c.info.writeViews = make(map[syntax.Type]bool)
	}
	if c.info.writeViews[syntaxType] {
		return
	}
	c.info.writeViews[syntaxType] = true
	c.report("TYPE.0029", syntaxTypeSpan(syntaxType), "a write parameter cannot have a view-bearing type")
}

func syntaxTypeSpan(t syntax.Type) source.Span {
	switch t := t.(type) {
	case *syntax.NamedType:
		return t.Sp
	case *syntax.ArrayType:
		return t.Sp
	case *syntax.FnType:
		return t.Sp
	case *syntax.UnitType:
		return t.Sp
	}
	return source.Span{}
}

// reportArity reports the argument count of an intrinsic call that a
// declaration's constant evaluates, which no later typing pass checks:
// TYPE.0006 for its type arguments, else TYPE.0007 (S26, B4; T157).
func (c *typeChecker) reportArity(e syntax.Expr) {
	switch e := e.(type) {
	case *syntax.TypedCallExpr:
		typeArgs, count, _ := intrinsicArity(e.Head.Name)
		if len(e.TArgs) != typeArgs {
			c.report("TYPE.0006", e.Sp, fmt.Sprintf("%s takes %d type arguments, found %d", e.Head.Name, typeArgs, len(e.TArgs)))
			return
		}
		c.report("TYPE.0007", e.Sp, fmt.Sprintf("expected %d arguments, found %d", count, len(e.Args)))
	case *syntax.CallExpr:
		_, count, _ := intrinsicArity(lengthCallee(e).Name)
		c.report("TYPE.0007", e.Sp, fmt.Sprintf("expected %d arguments, found %d", count, len(e.Args)))
	}
}

// establishedType returns the type a constant expression has whatever its
// context, where its form fixes one: a comparison or logical operation is
// bool, a suffixed literal has its suffix, a named constant its declared
// type, and arithmetic its operands' type. Nil where the context decides,
// as for an unsuffixed literal (T37, T162).
func establishedType(info *Info, e syntax.Expr) types.Type {
	switch e := ungroupOwnership(e).(type) {
	case *syntax.Lit:
		switch e.Kind {
		case "bool":
			return types.Typ[types.Bool]
		case "int":
			if _, suffix := lit.Int(e.Text); suffix != "" {
				return types.ByName[suffix]
			}
		}
	case *syntax.BinaryExpr:
		switch e.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return types.Typ[types.Bool]
		case "<<", ">>":
			return establishedType(info, e.X)
		}
		if t := establishedType(info, e.X); t != nil {
			return t
		}
		return establishedType(info, e.Y)
	case *syntax.UnaryExpr:
		if e.Op == "!" {
			return types.Typ[types.Bool]
		}
		return establishedType(info, e.X)
	case *syntax.PathExpr:
		if k, ok := info.Uses[e.Path.Segs[len(e.Path.Segs)-1]].(*Const); ok && k.Type != nil && k.Type != invalid {
			return k.Type
		}
	}
	return nil
}
