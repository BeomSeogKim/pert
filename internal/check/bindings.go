package check

import (
	"fmt"
	"slices"
	"strings"

	"pert/internal/diag"
	"pert/internal/lit"
	"pert/internal/plan"
	"pert/internal/syntax"
	"pert/internal/targetfile"
	"pert/internal/types"
)

// Bindings checks the G11 contract of every extern declaration (G9, G26).
// In stage 0 externs are module declarations, so G10 cannot exclude them.
func Bindings(prog *Program, target plan.Target, signatures map[string]targetfile.Signature) []diag.Occurrence {
	assumed := make(map[*syntax.ExternDecl]bool)
	if prog.abiAssumptions == nil {
		prog.abiAssumptions = make(map[string]map[*syntax.ExternDecl]bool)
	}
	prog.abiAssumptions[target.ID] = assumed
	d := prog.TargetDescriptor(target.ID)
	var ds []diag.Occurrence
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			for _, decl := range mod.File.Decls {
				ext, ok := decl.(*syntax.ExternDecl)
				if !ok || prog.declFailed(target.ID, decl) {
					continue
				}
				fn, _ := prog.Info.Defs[ext.Name].(*Func)
				if fn == nil || fn.Type == nil {
					continue
				}
				symbol := lit.Text(ext.Lib.Text)
				binding, pinned := signatures[symbol]
				var code, msg string
				if pinned {
					n := abiNormalizer{bits: d.PointerBits, active: make(map[*types.TypeName]bool), dependent: new(bool)}
					params, result, normalized := n.function(fn.Type)
					switch {
					case !normalized && *n.dependent:
						// D6: a @repr(C) struct of the signature has a field
						// without a C layout, reported there as TYPE.0011.
					case !normalized:
						// Guard: A19 rejects every other form (ABI.0001) before
						// G11 compares the signature.
						code, msg = UnsupportedCode, fmt.Sprintf("cannot normalize the C signature of extern %q", symbol)
					case binding.CallingConvention != d.CallingConvention ||
						!slices.Equal(binding.Params, params) || binding.Result != result:
						code, msg = "ABI.0003", fmt.Sprintf("extern %q disagrees with its pinned C signature", symbol)
					case plan.CompareVersions(target.MinOS, binding.MinOS) < 0 ||
						plan.CompareVersions(target.MinLibc, binding.MinLibc) < 0:
						code, msg = "TARGET.0001", fmt.Sprintf("extern %q is unavailable at the target's deployment floor", symbol)
					}
				} else if text, ok := basis(ext.Attrs, "assume_abi"); ok && text != "" {
					assumed[ext] = true
				} else {
					code, msg = "ABI.0004", fmt.Sprintf("extern %q has no pinned signature and requires @assume_abi", symbol)
				}
				if code != "" {
					o := diag.At(code, diag.Error, ext.Name.Sp, msg)
					o.Target = target.ID
					ds = append(ds, o)
				}
			}
		}
	}
	return ds
}

type abiNormalizer struct {
	bits   int
	active map[*types.TypeName]bool
	// dependent records a failure inside a @repr(C) struct whose field has
	// no C layout, which T16 reports as TYPE.0011 (T150).
	dependent *bool
}

func (n abiNormalizer) function(f *types.Func) ([]string, string, bool) {
	params := make([]string, 0, len(f.Params))
	for _, param := range f.Params {
		t := n.typ(param.Type, false)
		if t == "" || param.Mode != syntax.NoMode {
			return nil, "", false
		}
		params = append(params, t)
	}
	result := n.typ(f.Result, true)
	return params, result, result != ""
}

// A19, A23, T16: normalize the C type before register or stack classification.
// Data-pointer pointees, nominal struct names and field names do not cross the ABI.
func (n abiNormalizer) typ(t types.Type, result bool) string {
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind {
		case types.Isize:
			return fmt.Sprintf("i%d", n.bits)
		case types.Usize:
			return fmt.Sprintf("u%d", n.bits)
		case types.Unit:
			if result {
				return "void"
			}
		default:
			if isCABIType(t, result) && t.Kind != types.Invalid {
				return t.String()
			}
		}
	case *types.RawPtr:
		return "ptr"
	case *types.Func:
		if !t.C {
			return ""
		}
		if params, out, ok := n.function(t); ok {
			return "fn(" + strings.Join(append([]string{out}, params...), ",") + ")"
		}
	case *types.Named:
		if !isCABIType(t, result) || n.active[t.Obj] {
			return ""
		}
		n.active[t.Obj] = true
		defer delete(n.active, t.Obj)
		fields := make([]string, 0, len(t.Obj.Fields))
		for _, field := range t.Obj.Fields {
			f := n.typ(field.Type, false)
			if f == "" {
				if n.dependent != nil {
					*n.dependent = true
				}
				return ""
			}
			fields = append(fields, f)
		}
		return "struct(" + strings.Join(fields, ",") + ")"
	case *types.Array:
		if elem := n.typ(t.Elem, false); t.Len > 0 && elem != "" {
			return fmt.Sprintf("array(%d,%s)", t.Len, elem)
		}
	}
	return ""
}
