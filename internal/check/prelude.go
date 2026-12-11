package check

import (
	"strings"

	"pert/internal/syntax"
	"pert/internal/types"
)

// Prelude returns a fresh scope for the built-in names (B3, T1, T26, T28).
func Prelude() *Scope {
	scope := NewScope(nil)
	for name := range types.ByName {
		scope.Names[name] = &Builtin{Ident: name, Kind: BuiltinType}
	}
	for _, name := range []string{
		"never", "Slice", "Bytes", "View", "Option", "Result", "RawPtr", "Buffer", "AtomicU32",
		"Allocator", "Threads", "Stdin", "Stdout", "Stderr", "FilesRead", "FilesWrite",
		"Network", "Clock", "Random", "Args", "EnvRead",
	} {
		scope.Names[name] = &Builtin{Ident: name, Kind: BuiltinType}
	}
	// The signature tables in chapter 09 (B3, B4) include qualified functions.
	for _, name := range []string{
		"convert", "checked_int", "low_bits", "to_float", "trunc_int", "checked_enum",
		"wrapping_add", "wrapping_sub", "wrapping_mul", "saturating_add", "saturating_sub",
		"saturating_mul", "checked_add", "checked_sub", "checked_mul", "wrapping_neg",
		"saturating_neg", "checked_neg", "checked_div", "checked_rem", "rotate_left", "rotate_right",
		"swap_bytes", "count_ones", "leading_zeros", "trailing_zeros",
		"len", "checked_slice", "validate_utf8", "equal_elements", "equal_text", "fill", "copy", "drop",
		"assert", "assert_eq", "unreachable",
		"load_le", "load_be", "store_le", "store_be", "alloc_bytes", "copy_bytes",
		"raw_read_bytes", "raw_data", "raw_store",
		"atomic_u32", "atomic_load", "atomic_store", "atomic_fetch_add", "thread::join",
	} {
		scope.Names[name] = &Builtin{Ident: name, Kind: BuiltinFunc}
	}
	for _, name := range []string{"sizeof", "alignof", "offsetof"} {
		scope.Names[name] = &Builtin{Ident: name, Kind: BuiltinLayout}
	}
	for _, name := range []string{"target", "thread"} {
		scope.Names[name] = &ModuleObj{Bound: name, Builtin: name}
	}

	// T22, K26: the generic constructors also have bare variant names.
	for _, enum := range []*types.TypeName{
		builtinEnum("Option", "None", "Some"), builtinEnum("Result", "Ok", "Err"),
	} {
		for _, variant := range enum.Variants {
			scope.Names[variant.Name] = &VariantObj{Enum: enum, Variant: variant}
		}
	}

	// Chapter 09 also declares nominal fieldless enums (B11, G27, H14).
	for _, enum := range []*types.TypeName{
		builtinEnum("BoundsError", "InsufficientRange"),
		builtinEnum("AllocError", "Unavailable"),
		builtinEnum("ThreadError", "Unavailable"),
		builtinEnum("AtomicOrdering", "Relaxed", "Acquire", "Release", "AcqRel", "SeqCst"),
		builtinEnum("target::Os", "Macos", "Linux", "Windows"),
		builtinEnum("target::Arch", "Aarch64", "X86_64"),
		builtinEnum("target::Abi", "Darwin", "Gnu", "Msvc"),
	} {
		scope.Names[enum.Name] = &TypeObj{
			Ident: &syntax.Ident{Name: enum.Name},
			Named: &types.Named{Obj: enum},
		}
	}
	// G8, G27: the pinned target constants have the target enum types.
	for i, name := range []string{"os", "arch", "abi"} {
		enum := scope.Names["target::"+strings.ToUpper(name[:1])+name[1:]].(*TypeObj)
		scope.Names["target::"+name] = &TargetConst{Ident: "target::" + name, Index: i, Type: enum.Named}
	}
	return scope
}

func builtinEnum(name string, variants ...string) *types.TypeName {
	enum := &types.TypeName{Name: name, Kind: types.EnumType}
	for index, name := range variants {
		enum.Variants = append(enum.Variants, &types.Variant{Name: name, Index: index})
	}
	return enum
}
