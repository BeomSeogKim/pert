// Package check resolves names and checks one resolved plan (chapters 01
// and 03 to 07). This file is the object model the checker stages share:
// modules, scopes, the objects names resolve to, and the per-node results.
package check

import (
	"math/big"

	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

// Program is every package of a resolved plan, root first.
type Program struct {
	Packages []*Package
	Info     *Info
	Targets  map[string]targetfile.Descriptor
	// G9, I19: the target used to elaborate declaration types.
	declarationTarget targetfile.Descriptor

	// G11, P26: the declarations whose ABI basis the checker relied on.
	abiAssumptions map[string]map[*syntax.ExternDecl]bool

	failedDecls map[syntax.Decl]int
	// G9, D21, P24: failures of findings that carry a target, by target ID.
	targetFailedDecls map[string]map[syntax.Decl]int
	// G10: the arms excluded from each declared target's checking, by
	// target ID; set by SelectTargetArms.
	excludedArms map[string]targetArms
	// targetConsts caches TargetConstValue by target ID.
	targetConsts map[string]map[*Const]*ConstValue
}

// Package is one package: its unique local name (S20) and its modules in
// bytewise order of logical path.
type Package struct {
	Name          string
	Modules       []*Module
	DirectImports map[string]bool // S41: nil only for checker fixtures without a plan.
}

// Module is one module (S19).
type Module struct {
	Path    string // e.g. "app::codec::hot"
	Package *Package
	Src     *source.File // File.Path is the G25 logical path
	File    *syntax.File
	Scope   *Scope             // the module's own declarations
	Imports map[string]*Import // by bound name: last component or alias (S21)
}

// Import is one import declaration and what it binds.
type Import struct {
	Decl   *syntax.ImportDecl
	Target *Module // nil when the import could not resolve
	Used   bool    // S27: a resolved use exists

	unboundPackage bool // S41: the importing package's plan does not name the package.
}

// Object is what a name resolves to.
type Object interface {
	Name() string
	Span() source.Span // the declaring name; zero for a built-in
}

// Func is a function declaration, plain, noalloc or extern.
type Func struct {
	Ident  *syntax.Ident
	Module *Module
	Decl   syntax.Decl // *syntax.FnDecl, or the *syntax.ExternDecl holding it
	Fn     *syntax.FnDecl
	Vis    syntax.Vis
	Type   *types.Func // nil until signatures are checked
	// valueType is the type of the function's value when it differs from
	// Type: an @unsafe_call function's value carries its obligation (A12).
	valueType *types.Func
}

// Const is a const declaration.
type Const struct {
	Ident  *syntax.Ident
	Module *Module
	Decl   *syntax.ConstDecl
	Vis    syntax.Vis
	Type   types.Type // nil until checked
	// Value is the T29 value of the initializer when Bodies evaluated it,
	// nil when the initializer is outside the stage-0 evaluator.
	Value *ConstValue
}

// ConstValue is an evaluated constant (T29, T35, I19) computed at the
// pointer width PtrBits.
type ConstValue struct {
	Type    types.Type
	Number  *big.Int // integer and char constants
	Bool    bool     // bool constants
	Float   float64  // f32 and f64 constants, exact in Type (T3)
	Text    *string  // UTF-8 bytes of a static text view (T14, B1)
	Variant *types.Variant
	// Elems holds array elements, struct fields in declared order, or a
	// variant's payloads in order.
	Elems []*ConstValue
	// Repeat, when not zero, is an array's length and Elems holds its one
	// repeated element (T9), never expanded (I19).
	Repeat  uint64
	PtrBits int
}

// Aggregate reports an array, struct or payload-carrying variant constant
// (Option, Result, an enum with payloads), which lowering keeps in static
// storage (B1, T22).
func (v *ConstValue) Aggregate() bool {
	switch t := v.Type.(type) {
	case *types.Array, *types.Option, *types.Result:
		return true
	case *types.Named:
		if t.Obj.Kind == types.StructType {
			return true
		}
		for _, variant := range t.Obj.Variants {
			if variant.Payload != nil || len(variant.Payloads) != 0 {
				return true
			}
		}
	}
	return false
}

// TypeObj is a struct or enum declaration.
type TypeObj struct {
	Ident  *syntax.Ident
	Module *Module
	Vis    syntax.Vis
	Named  *types.Named
}

// VariantObj is an enum variant, reached as Enum::Variant or, for the
// built-in Option and Result, as a bare Some, None, Ok or Err (K26).
type VariantObj struct {
	Ident   *syntax.Ident // nil for a built-in variant
	Enum    *types.TypeName
	Variant *types.Variant
}

// Local is a let/var binding, a for binding, a match or split/spawn
// binding.
type Local struct {
	Ident *syntax.Ident
	Var   bool // declared with var (S8)
	Split bool // exclusive slice bound by O15
	Type  types.Type
	Used  bool // S27
}

// Param is a function parameter.
type Param struct {
	Ident *syntax.Ident
	Mode  syntax.Mode
	Type  types.Type
	Used  bool
}

// ModuleObj is a module bound by an import, or a built-in module
// (`target`, `thread`, B3).
type ModuleObj struct {
	Bound   string
	Module  *Module // nil for a built-in module
	Builtin string  // "target" or "thread" for a built-in module
}

// TargetConst is a pinned target constant `target::os`, `target::arch`
// or `target::abi` (G8, G27).
type TargetConst struct {
	Ident string // "target::os", "target::arch" or "target::abi"
	Index int    // the component of a G1 target ID: 0 OS, 1 architecture, 2 ABI
	Type  *types.Named
}

// BuiltinKind classifies a prelude name (B3).
type BuiltinKind int

const (
	BuiltinType   BuiltinKind = iota // u8, Bytes, View, Option, ... (B3, T28)
	BuiltinFunc                      // an intrinsic function (chapter 09)
	BuiltinLayout                    // a layout name with no value form (Y19, K12)
)

// Builtin is a prelude name that is not a variant.
type Builtin struct {
	Ident string
	Kind  BuiltinKind
}

func (o *Func) Name() string        { return o.Ident.Name }
func (o *Const) Name() string       { return o.Ident.Name }
func (o *TypeObj) Name() string     { return o.Ident.Name }
func (o *VariantObj) Name() string  { return o.Variant.Name }
func (o *Local) Name() string       { return o.Ident.Name }
func (o *Param) Name() string       { return o.Ident.Name }
func (o *ModuleObj) Name() string   { return o.Bound }
func (o *Builtin) Name() string     { return o.Ident }
func (o *TargetConst) Name() string { return o.Ident }

func (o *Func) Span() source.Span    { return o.Ident.Sp }
func (o *Const) Span() source.Span   { return o.Ident.Sp }
func (o *TypeObj) Span() source.Span { return o.Ident.Sp }
func (o *VariantObj) Span() source.Span {
	if o.Ident == nil {
		return source.Span{}
	}
	return o.Ident.Sp
}
func (o *Local) Span() source.Span       { return o.Ident.Sp }
func (o *Param) Span() source.Span       { return o.Ident.Sp }
func (o *ModuleObj) Span() source.Span   { return source.Span{} }
func (o *Builtin) Span() source.Span     { return source.Span{} }
func (o *TargetConst) Span() source.Span { return source.Span{} }

// Scope maps names to objects; lookup walks to the parent.
type Scope struct {
	Parent *Scope
	Names  map[string]Object
}

// NewScope returns an empty scope under parent.
func NewScope(parent *Scope) *Scope {
	return &Scope{Parent: parent, Names: map[string]Object{}}
}

// Lookup finds name in s or an enclosing scope.
func (s *Scope) Lookup(name string) Object {
	for ; s != nil; s = s.Parent {
		if o, ok := s.Names[name]; ok {
			return o
		}
	}
	return nil
}

// Info is what checking records per syntax node.
type Info struct {
	// Uses maps each resolved name use to its object: an unqualified
	// PathExpr or NamedType records its one segment; a qualified one
	// records the whole path's last segment.
	Uses map[*syntax.Ident]Object
	// failedImportUses records paths with a failed import premise by function span (D6).
	failedImportUses map[source.Span][]source.Span
	// D6, D27: suppressed import roots and the uses that need those premises.
	failedImports       map[*syntax.Path]*Import
	failedLengthImports map[*syntax.ArrayType]*Import
	failedRepeatImports map[syntax.Expr]*Import
	requiredArrays      map[source.Span][]*syntax.ArrayType
	requiredRepeats     map[source.Span][]syntax.Expr
	namedPremiseUses    map[source.Span][]namedPremiseUse
	// Defs maps each declaring identifier to its object.
	Defs map[*syntax.Ident]Object
	// Types gives the type of each checked expression.
	Types map[syntax.Expr]types.Type
	// writeViews marks each write parameter type reported under O39.
	writeViews map[syntax.Type]bool
	// ConstantBools gives the value of each condition, short-circuit
	// left operand and Boolean match subject that I19 constant evaluation
	// establishes in Bodies, beyond a literal (G30). Target constants are
	// left to G10.
	ConstantBools map[syntax.Expr]bool
	// ConstantKeys gives the value key (matchLiteralKey's) of each match
	// subject that I19 constant evaluation establishes beyond a literal:
	// a named or computed integer, char, unit or fieldless variant (G30).
	ConstantKeys map[syntax.Expr]string
	// atomicSites gives each atomic ordering argument (H15, K16, T139);
	// atomicTargetSites lists, in check order, those target data decides.
	atomicSites       map[syntax.Expr]atomicSite
	atomicTargetSites []syntax.Expr
	// noallocConversions holds the spans of expressions Bodies converted
	// from an ordinary function type to its @noalloc form; the noalloc
	// analysis requires evidence for each (C6, COST.0003, T143).
	noallocConversions map[source.Span]bool
	// obligationBase maps the value type of an @unsafe_call function to
	// the declared type, whose loan contract it shares (A12, O19, T143).
	obligationBase map[*types.Func]*types.Func
	// deferredCompletion holds each function whose normal completion
	// depends on target data; each declared target decides it (G31).
	deferredCompletion []deferredCompletion
	// failedLengths holds each declaration length whose evaluation failed
	// with no more specific code; Bodies types it and reports the failure
	// only when typing finds no error (D6, R09-9).
	failedLengths map[*syntax.ArrayType]*lengthFailure
	// TypeOf gives the type each syntax type denotes.
	TypeOf map[syntax.Type]types.Type
	// Discriminants gives the evaluated discriminant of each enum variant
	// that declares one and passes T21.
	Discriminants map[*syntax.Variant]*big.Int
}

// NewInfo returns an empty Info.
func NewInfo() *Info {
	return &Info{
		Uses:   map[*syntax.Ident]Object{},
		Defs:   map[*syntax.Ident]Object{},
		Types:  map[syntax.Expr]types.Type{},
		TypeOf: map[syntax.Type]types.Type{},

		Discriminants: map[*syntax.Variant]*big.Int{},
	}
}
