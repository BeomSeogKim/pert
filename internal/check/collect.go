package check

import (
	"fmt"
	"sort"
	"strings"

	"pert/internal/diag"
	"pert/internal/syntax"
	"pert/internal/types"
)

// Collect builds module scopes and binds direct imports (S19-S25, B3).
func Collect(prog *Program) []diag.Occurrence {
	prelude := Prelude()
	if prog.Info == nil {
		prog.Info = NewInfo()
	} else if prog.Info.Defs == nil {
		prog.Info.Defs = make(map[*syntax.Ident]Object)
	}

	var modules []*Module
	byPath := make(map[string]*Module)
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			modules = append(modules, mod)
			byPath[mod.Path] = mod
		}
	}

	graph := make(map[*Module][]*Import)
	byModule := make(map[*Module][]diag.Occurrence)
	for _, mod := range modules {
		graph[mod], byModule[mod] = collectModule(mod, prelude, byPath, prog.Info.Defs)
	}
	for mod, cycle := range importCycles(modules, graph) {
		byModule[mod] = append(byModule[mod], cycleDiagnostic(mod, cycle))
	}

	var diagnostics []diag.Occurrence
	for _, mod := range modules {
		local := byModule[mod]
		sort.SliceStable(local, func(i, j int) bool {
			return local[i].Span.(diag.Span).Start < local[j].Span.(diag.Span).Start
		})
		diagnostics = append(diagnostics, local...)
	}
	return diagnostics
}

func collectModule(mod *Module, prelude *Scope, byPath map[string]*Module, defs map[*syntax.Ident]Object) ([]*Import, []diag.Occurrence) {
	mod.Scope = NewScope(prelude)
	mod.Imports = make(map[string]*Import)
	seen := make(map[string]bool)
	var edges []*Import
	var diagnostics []diag.Occurrence

	// File.Decls is in source order. S21 and S25 give imports and declarations one namespace.
	for _, decl := range mod.File.Decls {
		var ident *syntax.Ident
		var object Object
		var binding *Import
		switch d := decl.(type) {
		case *syntax.ImportDecl:
			parts := make([]string, len(d.Path.Segs))
			for i, seg := range d.Path.Segs {
				parts[i] = seg.Name
			}
			path := strings.Join(parts, "::")
			// S41: graph membership does not grant access. A nil map is
			// reserved for checker fixtures that have no plan.
			pkg := mod.Package
			unbound := pkg.DirectImports != nil && parts[0] != pkg.Name && !pkg.DirectImports[parts[0]]
			binding = &Import{Decl: d, unboundPackage: unbound}
			if !unbound {
				binding.Target = byPath[path]
			}
			ident = d.Alias
			if ident == nil {
				ident = d.Path.Segs[len(parts)-1]
			}
			object = &ModuleObj{Bound: ident.Name, Module: binding.Target}
			switch {
			case unbound:
				// S42, D6: keep the failed alias and diagnose the whole path.
				diagnostics = append(diagnostics, diag.At("NAME.0001", diag.Error, d.Path.Sp,
					fmt.Sprintf("package %q is not a direct dependency", parts[0])))
			case binding.Target == nil:
				diagnostics = append(diagnostics, diag.At("NAME.0001", diag.Error, d.Path.Sp,
					fmt.Sprintf("imported module %q does not exist", path)))
			default:
				edges = append(edges, binding)
			}
		case *syntax.FnDecl:
			ident = d.Name
			object = &Func{Ident: ident, Module: mod, Decl: d, Fn: d, Vis: d.Vis}
		case *syntax.ExternDecl:
			ident = d.Name
			object = &Func{Ident: ident, Module: mod, Decl: d, Vis: d.Vis}
		case *syntax.ConstDecl:
			ident = d.Name
			object = &Const{Ident: ident, Module: mod, Decl: d, Vis: d.Vis}
		case *syntax.StructDecl:
			ident = d.Name
			shape := &types.TypeName{Name: ident.Name, Module: mod.Path, Kind: types.StructType, Decl: d}
			object = &TypeObj{Ident: ident, Module: mod, Vis: d.Vis, Named: &types.Named{Obj: shape}}
		case *syntax.EnumDecl:
			ident = d.Name
			shape := &types.TypeName{Name: ident.Name, Module: mod.Path, Kind: types.EnumType, Decl: d}
			// S22: each variant belongs to its enum.
			for index, variant := range d.Variants {
				v := &types.Variant{Name: variant.Name.Name, Index: index}
				shape.Variants = append(shape.Variants, v)
				defs[variant.Name] = &VariantObj{Ident: variant.Name, Enum: shape, Variant: v}
			}
			object = &TypeObj{Ident: ident, Module: mod, Vis: d.Vis, Named: &types.Named{Obj: shape}}
		}

		name := ident.Name
		defs[ident] = object
		duplicate := seen[name]
		seen[name] = true
		if duplicate {
			diagnostics = append(diagnostics, diag.At("NAME.0004", diag.Error, ident.Sp,
				fmt.Sprintf("%q is already declared in this module", name)))
		}
		reserved := prelude.Lookup(name) != nil
		if reserved {
			diagnostics = append(diagnostics, diag.At("NAME.0006", diag.Error, ident.Sp,
				fmt.Sprintf("%q is reserved by the prelude", name)))
		}
		if !duplicate && !reserved {
			if binding != nil {
				mod.Imports[name] = binding
			} else {
				mod.Scope.Names[name] = object
			}
		}
	}
	return edges, diagnostics
}
