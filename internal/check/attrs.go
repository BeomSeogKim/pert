package check

import (
	"pert/internal/facts"
	"strings"

	"pert/internal/diag"
	"pert/internal/lit"
	"pert/internal/syntax"
)

// Attributes checks the attributes of every declaration of f, and of the
// noalloc function types in it, under K22-K25, in offset order. A noalloc
// function type is the NoallocFn form of the tree and carries nothing to
// check, so only declarations are visited.
func Attributes(f *syntax.File) []diag.Occurrence {
	var out []diag.Occurrence
	for _, d := range f.Decls {
		var t attachment
		var attrs []*syntax.Attr
		switch d := d.(type) {
		case *syntax.FnDecl:
			t, attrs = attachment{kind: atFn}, d.Attrs
		case *syntax.ExternDecl:
			t, attrs = attachment{kind: atExtern}, d.Attrs
		case *syntax.StructDecl:
			t, attrs = attachment{kind: atStruct}, d.Attrs
		case *syntax.EnumDecl:
			t, attrs = attachment{kind: atEnum, fieldless: fieldless(d)}, d.Attrs
		case *syntax.ImportDecl:
			t, attrs = attachment{kind: atImport}, d.Attrs
		case *syntax.ConstDecl:
			t, attrs = attachment{kind: atOther}, d.Attrs
		}
		out = append(out, checkAttrs(t, attrs)...)
	}
	return out
}

type attachKind int

const (
	atFn attachKind = iota
	atExtern
	atStruct
	atEnum
	atImport
	atOther // a declaration that no attribute row names
)

type attachment struct {
	kind      attachKind
	fieldless bool // an enum none of whose variants has a payload
}

func fieldless(e *syntax.EnumDecl) bool {
	for _, v := range e.Variants {
		if v.Payload != nil {
			return false
		}
	}
	return true
}

// row is one line of the attribute signature table of chapter 09.
type row struct {
	attach func(t attachment, a *syntax.Attr) bool
	args   func(a *syntax.Attr) bool
}

func onFn(t attachment, _ *syntax.Attr) bool     { return t.kind == atFn }
func onExtern(t attachment, _ *syntax.Attr) bool { return t.kind == atExtern }

var attrTable = map[string]row{
	"noalloc": {onFn, noArgs},
	"bench":   {onFn, noArgs},
	"test": {
		func(t attachment, a *syntax.Attr) bool {
			// K22: `@test(...)` is for a function definition only; the bare
			// form (and an empty list, which K24 rejects as an argument
			// error) may also stand on an import.
			return t.kind == atFn || (t.kind == atImport && len(a.Args) == 0)
		},
		testArgs,
	},
	"export":         {onFn, textArg(true)},
	"trusted":        {onFn, textArg(false)},
	"unsafe_call":    {func(t attachment, _ *syntax.Attr) bool { return t.kind == atFn || t.kind == atExtern }, textArg(false)},
	"assume_noalloc": {onExtern, textArg(false)},
	"assume_abi":     {onExtern, textArg(false)},
	"authority":      {onExtern, authorityArgs},
	"repr":           {reprAttach, reprArgs},
}

func checkAttrs(t attachment, attrs []*syntax.Attr) []diag.Occurrence {
	var out []diag.Occurrence
	seen := make(map[string]*syntax.Attr)
	for _, a := range attrs {
		name := a.Name.Name
		first := seen[name] == nil
		if first {
			seen[name] = a
		}
		r, known := attrTable[name]
		switch {
		case !known:
			out = append(out, diag.At("ATTR.0001", diag.Error, a.Sp, "unknown attribute @"+name))
		case !first:
			out = append(out, diag.At("ATTR.0002", diag.Error, a.Sp, "attribute @"+name+" repeats on one declaration"))
		case !r.attach(t, a):
			out = append(out, diag.At("ATTR.0003", diag.Error, a.Sp, "attribute @"+name+" cannot attach to this declaration"))
		case !r.args(a):
			out = append(out, diag.At("ATTR.0004", diag.Error, a.Sp, "invalid arguments for attribute @"+name))
		}
		// ATTR.0005 stands at the later of the first @test and first @bench.
		if first && (name == "test" || name == "bench") {
			other := "bench"
			if name == "bench" {
				other = "test"
			}
			if seen[other] != nil {
				out = append(out, diag.At("ATTR.0005", diag.Error, a.Sp, "@test and @bench on one declaration"))
			}
		}
	}
	return out
}

func noArgs(a *syntax.Attr) bool { return !a.HasArgs }

// bare returns the name of an argument that is one unkeyed single-segment
// path, and whether it is one.
func bare(arg *syntax.AttrArg) (string, bool) {
	if arg.Key != nil {
		return "", false
	}
	p, ok := arg.Value.(*syntax.PathExpr)
	if !ok || len(p.Path.Segs) != 1 {
		return "", false
	}
	return p.Path.Segs[0].Name, true
}

var trapKinds = map[string]bool{
	"integer_overflow": true, "zero_divisor": true, "invalid_shift_count": true,
	"index_out_of_bounds": true, "assert_failed": true, "unreachable_executed": true,
}

// testArgs: bare `@test`, or `@test(trap = kind)` (K23).
func testArgs(a *syntax.Attr) bool {
	if !a.HasArgs {
		return true
	}
	if len(a.Args) != 1 {
		return false
	}
	arg := a.Args[0]
	if arg.Key == nil || arg.Key.Name != "trap" {
		return false
	}
	p, ok := arg.Value.(*syntax.PathExpr)
	return ok && len(p.Path.Segs) == 1 && trapKinds[p.Path.Segs[0].Name]
}

// textArg: exactly one text literal (K24) that decodes to a nonempty string,
// NUL-free when nulFree.
func textArg(nulFree bool) func(*syntax.Attr) bool {
	return func(a *syntax.Attr) bool {
		if len(a.Args) != 1 || a.Args[0].Key != nil {
			return false
		}
		l, ok := a.Args[0].Value.(*syntax.Lit)
		if !ok || l.Kind != "text" {
			return false
		}
		s := lit.Text(l.Text)
		return s != "" && !(nulFree && strings.ContainsRune(s, 0))
	}
}

// authorityKinds are the A1 kinds.
var authorityKinds = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range facts.Authorities {
		m[k] = true
	}
	return m
}()

// authorityArgs: the single word `none`, or distinct A1 kinds (A14).
func authorityArgs(a *syntax.Attr) bool {
	if len(a.Args) == 0 {
		return false
	}
	seen := make(map[string]bool)
	for _, arg := range a.Args {
		n, ok := bare(arg)
		if !ok || seen[n] {
			return false
		}
		if n == "none" {
			if len(a.Args) != 1 {
				return false
			}
		} else if !authorityKinds[n] {
			return false
		}
		seen[n] = true
	}
	return true
}

var reprInts = map[string]bool{"u8": true, "u16": true, "u32": true, "u64": true, "usize": true}

// reprForm classifies the argument list: 'C' for the single word C, 'U'
// for a single unsigned integer type, 0 for anything else.
func reprForm(a *syntax.Attr) byte {
	if len(a.Args) != 1 {
		return 0
	}
	n, ok := bare(a.Args[0])
	switch {
	case !ok:
		return 0
	case n == "C":
		return 'C'
	case reprInts[n]:
		return 'U'
	}
	return 0
}

// reprAttach: `@repr(C)` stands on a struct, `@repr(U)` on a fieldless
// enum; an argument of neither form is judged by whether either row could
// take the declaration, and then fails as ATTR.0004.
func reprAttach(t attachment, a *syntax.Attr) bool {
	structOK := t.kind == atStruct
	enumOK := t.kind == atEnum && t.fieldless
	switch reprForm(a) {
	case 'C':
		return structOK
	case 'U':
		return enumOK
	}
	return structOK || enumOK
}

func reprArgs(a *syntax.Attr) bool { return reprForm(a) != 0 }
