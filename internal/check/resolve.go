package check

import (
	"fmt"
	"sort"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Resolve resolves the names of every module of prog after Collect. It
// records each resolved use in prog.Info.Uses, each local and parameter in
// prog.Info.Defs, marks Import.Used, Local.Used and Param.Used, and
// reports in module order then offset order.
func Resolve(prog *Program) []diag.Occurrence {
	prog.Info.Uses = make(map[*syntax.Ident]Object)
	prog.Info.failedImportUses = make(map[source.Span][]source.Span)
	prog.Info.failedImports = make(map[*syntax.Path]*Import)
	prog.Info.failedLengthImports = make(map[*syntax.ArrayType]*Import)
	prog.Info.failedRepeatImports = make(map[syntax.Expr]*Import)
	prog.Info.requiredArrays = make(map[source.Span][]*syntax.ArrayType)
	prog.Info.requiredRepeats = make(map[source.Span][]syntax.Expr)
	prog.Info.namedPremiseUses = make(map[source.Span][]namedPremiseUse)
	r := resolver{
		info:     prog.Info,
		modules:  make(map[string]*Module),
		variants: make(map[*types.Variant]*VariantObj),
	}
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			r.modules[mod.Path] = mod
		}
	}
	for _, obj := range r.info.Defs {
		if variant, ok := obj.(*VariantObj); ok {
			r.variants[variant.Variant] = variant
		}
	}
	var diagnostics []diag.Occurrence
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			diagnostics = append(diagnostics, r.resolveModule(mod)...)
		}
	}
	return diagnostics
}

type resolver struct {
	info        *Info
	modules     map[string]*Module
	variants    map[*types.Variant]*VariantObj
	mod         *Module
	function    *syntax.FnDecl
	arrayLength bool
	valueGuards []func(*Info) bool
	named       []Object
	diagnostics []diag.Occurrence
}

func (r *resolver) resolveModule(mod *Module) []diag.Occurrence {
	r.mod = mod
	r.named = r.named[:0]
	r.diagnostics = r.diagnostics[:0]
	for _, imp := range mod.Imports {
		imp.Used = false
	}
	for _, decl := range mod.File.Decls {
		r.function, _ = decl.(*syntax.FnDecl)
		r.decl(decl, mod.Scope)
	}
	// S27, S42, F11: check usage after visiting the module, except for unbound packages.
	for _, imp := range mod.Imports {
		if !imp.Used && !imp.unboundPackage {
			r.report("NAME.0008", diag.Error, imp.Decl.Sp, "import is unused")
		}
	}
	for _, obj := range r.named {
		var used bool
		switch obj := obj.(type) {
		case *Local:
			used = obj.Used
		case *Param:
			used = obj.Used
		}
		if !used {
			r.report("NAME.0009", diag.Report, obj.Span(), fmt.Sprintf("%q is unused", obj.Name()))
		}
	}
	sort.SliceStable(r.diagnostics, func(i, j int) bool {
		return r.diagnostics[i].Span.(diag.Span).Start < r.diagnostics[j].Span.(diag.Span).Start
	})
	return r.diagnostics
}

func (r *resolver) report(code string, sev diag.Severity, span source.Span, message string) {
	r.diagnostics = append(r.diagnostics, diag.At(code, sev, span, message))
}

// S25, B3: record declarations and check for overlapping bindings.
func (r *resolver) bind(scope *Scope, id *syntax.Ident, obj Object, reportUnused bool) {
	if id == nil || id.Name == "_" {
		return
	}
	name := id.Name
	r.info.Defs[id] = obj
	prelude := r.mod.Scope.Parent.Lookup(name)
	enclosing := scope.Parent.Lookup(name)
	_, duplicate := scope.Names[name]
	if duplicate {
		r.report("NAME.0004", diag.Error, id.Sp, fmt.Sprintf("%q is already declared in this scope", name))
	} else if r.mod.Imports[name] != nil || enclosing != nil && enclosing != prelude {
		r.report("NAME.0005", diag.Error, id.Sp, fmt.Sprintf("%q shadows an enclosing binding", name))
	}
	if prelude != nil {
		r.report("NAME.0006", diag.Error, id.Sp, fmt.Sprintf("%q is reserved by the prelude", name))
	}
	if !duplicate {
		scope.Names[name] = obj
		if reportUnused {
			r.named = append(r.named, obj)
		}
	}
}

func (r *resolver) local(scope *Scope, id *syntax.Ident, mutable bool) {
	r.bind(scope, id, &Local{Ident: id, Var: mutable}, true)
}

func (r *resolver) use(id *syntax.Ident, obj Object) {
	r.info.Uses[id] = obj
	switch obj := obj.(type) {
	case *Local:
		obj.Used = true
	case *Param:
		obj.Used = true
	}
}

func (r *resolver) ident(scope *Scope, id *syntax.Ident) {
	if obj := scope.Lookup(id.Name); obj != nil {
		r.use(id, obj)
	} else {
		r.missing(id)
	}
}

func (r *resolver) missing(id *syntax.Ident) {
	r.report("NAME.0001", diag.Error, id.Sp, fmt.Sprintf("%q has no binding", id.Name))
}

// S21, S22, B3: resolve qualifiers before recording the leaf use.
func (r *resolver) path(scope *Scope, path *syntax.Path) {
	segs := path.Segs
	head := segs[0]
	if len(segs) == 1 {
		r.ident(scope, head)
		return
	}
	if imp := r.mod.Imports[head.Name]; imp != nil {
		imp.Used = true
		if imp.Target != nil {
			r.member(imp.Target, segs[1:])
		} else {
			// D6: record the failed premise at its use without another diagnostic.
			r.info.failedImports[path] = imp
			if r.function != nil {
				fn := r.function.Sp
				r.info.failedImportUses[fn] = append(r.info.failedImportUses[fn], path.Sp)
			}
		}
		return
	}
	prelude := r.mod.Scope.Parent
	if obj, ok := prelude.Lookup(head.Name).(*ModuleObj); ok {
		r.use(head, obj)
		if obj.Builtin == "target" {
			r.targetMember(segs[1:])
		} else if obj.Builtin == "thread" && len(segs) == 2 && segs[1].Name == "join" {
			// B3, H6: a qualified intrinsic resolves to its prelude entry.
			r.use(segs[1], prelude.Lookup("thread::join"))
		}
		return
	}
	if enum := r.enum(scope.Lookup(head.Name)); enum != nil {
		r.enumMember(enum, segs[1:])
		return
	}
	if r.needsImport(segs) {
		r.report("NAME.0002", diag.Error, path.Sp, "reference to another module requires a direct import")
		return
	}
	r.missing(head)
}

func (r *resolver) member(mod *Module, segs []*syntax.Ident) {
	id := segs[0]
	obj := mod.Scope.Names[id.Name]
	if obj == nil {
		r.missing(id)
		return
	}
	if len(segs) > 1 {
		r.enumMember(r.enum(obj), segs[1:])
		return
	}
	if r.visible(mod, obj, id) {
		r.use(id, obj)
	}
}

func (r *resolver) enum(obj Object) *types.TypeName {
	switch obj := obj.(type) {
	case *TypeObj:
		if obj.Named.Obj.Kind == types.EnumType {
			return obj.Named.Obj
		}
	case *Builtin:
		// K26: Option and Result have canonical variant objects in the prelude.
		prelude := r.mod.Scope.Parent
		switch obj.Ident {
		case "Option":
			return prelude.Lookup("Some").(*VariantObj).Enum
		case "Result":
			return prelude.Lookup("Ok").(*VariantObj).Enum
		}
	}
	return nil
}

func findVariant(enum *types.TypeName, name string) *types.Variant {
	if enum != nil {
		for _, variant := range enum.Variants {
			if variant.Name == name {
				return variant
			}
		}
	}
	return nil
}

func (r *resolver) enumMember(enum *types.TypeName, segs []*syntax.Ident) {
	id := segs[0]
	variant := findVariant(enum, id.Name)
	if variant == nil {
		r.missing(id)
		return
	}
	if len(segs) > 1 {
		r.missing(segs[1])
		return
	}
	if mod := r.modules[enum.Module]; mod != nil && !r.visible(mod, mod.Scope.Names[enum.Name], id) {
		return
	}
	obj := r.variants[variant]
	if obj == nil {
		obj, _ = r.mod.Scope.Parent.Lookup(id.Name).(*VariantObj)
		if obj == nil || obj.Variant != variant {
			obj = &VariantObj{Enum: enum, Variant: variant}
		}
		r.variants[variant] = obj
	}
	r.use(id, obj)
}

func (r *resolver) visible(mod *Module, obj Object, id *syntax.Ident) bool {
	var vis syntax.Vis
	switch obj := obj.(type) {
	case *Const:
		vis = obj.Vis
	case *Func:
		vis = obj.Vis
	case *TypeObj:
		vis = obj.Vis
	}
	if mod == r.mod || vis == syntax.Pub || vis == syntax.PubPackage && mod.Package == r.mod.Package {
		return true
	}
	r.report("NAME.0003", diag.Error, id.Sp, fmt.Sprintf("%q is inaccessible", id.Name))
	return false
}

func (r *resolver) needsImport(segs []*syntax.Ident) bool {
	path := segs[0].Name
	for i, id := range segs[1:] {
		path += "::" + id.Name
		mod := r.modules[path]
		if mod == nil || mod == r.mod {
			continue
		}
		tail := segs[i+2:]
		switch len(tail) {
		case 0:
			return true
		case 1:
			if mod.Scope.Names[tail[0].Name] != nil {
				return true
			}
		case 2:
			if findVariant(r.enum(mod.Scope.Names[tail[0].Name]), tail[1].Name) != nil {
				return true
			}
		}
	}
	return false
}

// G8, G27: `target::os`, `target::arch`, `target::abi` and the members of
// the target enums. Another path under `target` keeps no leaf use.
func (r *resolver) targetMember(segs []*syntax.Ident) {
	member := r.mod.Scope.Parent.Names["target::"+segs[0].Name]
	switch {
	case member == nil:
	case len(segs) == 1:
		r.use(segs[0], member)
	case r.enum(member) != nil:
		r.enumMember(r.enum(member), segs[1:])
	}
}
