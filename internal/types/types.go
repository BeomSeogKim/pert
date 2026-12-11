// Package types represents Pert types (chapter 03) for the checker.
// Built-in constructors (T28) are structural; struct and enum types are
// nominal (T31) and point at their TypeName.
package types

import (
	"fmt"
	"strings"

	"pert/internal/syntax"
)

// Type is a Pert type.
type Type interface {
	String() string
}

// BasicKind names a scalar or fixed built-in type.
type BasicKind int

const (
	Invalid BasicKind = iota // the type of an erroneous expression
	I8
	I16
	I32
	I64
	Isize
	U8
	U16
	U32
	U64
	Usize
	F32
	F64
	Bool
	Char
	Unit  // () (T24)
	Never // never (T24)
	Text  // T8, T14
)

var basicNames = [...]string{"invalid", "i8", "i16", "i32", "i64", "isize",
	"u8", "u16", "u32", "u64", "usize", "f32", "f64", "bool", "char", "()", "never", "Text"}

// Basic is a scalar, unit, never or Text. Use the values of Typ: two Basic
// types are identical exactly when their pointers are equal.
type Basic struct{ Kind BasicKind }

func (b *Basic) String() string { return basicNames[b.Kind] }

// Typ holds the one *Basic of each kind.
var Typ = func() [len(basicNames)]*Basic {
	var t [len(basicNames)]*Basic
	for k := range t {
		t[k] = &Basic{Kind: BasicKind(k)}
	}
	return t
}()

// ByName maps the prelude spelling of a Basic type to it (B3).
var ByName = func() map[string]*Basic {
	m := map[string]*Basic{}
	for _, b := range Typ[I8:] {
		if b.Kind != Unit && b.Kind != Never {
			m[b.String()] = b
		}
	}
	return m
}()

// IsInteger reports a T1 integer type; IsSigned a signed one.
func IsInteger(t Type) bool {
	b, ok := t.(*Basic)
	return ok && b.Kind >= I8 && b.Kind <= Usize
}

func IsSigned(t Type) bool {
	b, ok := t.(*Basic)
	return ok && b.Kind >= I8 && b.Kind <= Isize
}

// Array is [Elem; Len] (T9).
type Array struct {
	Elem Type
	Len  uint64
}

func (a *Array) String() string { return fmt.Sprintf("[%s; %d]", a.Elem, a.Len) }

// Slice is Slice<Elem> (T10); Slice<u8> prints as Bytes (T26).
type Slice struct{ Elem Type }

func (s *Slice) String() string {
	if s.Elem == Typ[U8] {
		return "Bytes"
	}
	return "Slice<" + s.Elem.String() + ">"
}

// OriginKind says what a view's origin names (O16-O19, Y9).
type OriginKind int

const (
	NoOrigin     OriginKind = iota
	ParamOrigin             // from NAME: a parameter of the enclosing signature
	StaticOrigin            // from static
)

// Origin is the `from` annotation of a view type.
type Origin struct {
	Kind OriginKind
	Name string // the parameter name for ParamOrigin
}

// View is View<Seq> with an optional origin (T12).
type View struct {
	Seq    Type
	Origin Origin
}

func (v *View) String() string {
	s := "View<" + v.Seq.String() + ">"
	switch v.Origin.Kind {
	case ParamOrigin:
		s += " from " + v.Origin.Name
	case StaticOrigin:
		s += " from static"
	}
	return s
}

// Option is Option<Elem> (T22).
type Option struct{ Elem Type }

func (o *Option) String() string { return "Option<" + o.Elem.String() + ">" }

// Result is Result<Ok, Err> (T22).
type Result struct{ Ok, Err Type }

func (r *Result) String() string { return "Result<" + r.Ok.String() + ", " + r.Err.String() + ">" }

// RawPtr is RawPtr<Elem> (T28, A16).
type RawPtr struct{ Elem Type }

func (p *RawPtr) String() string { return "RawPtr<" + p.Elem.String() + ">" }

// Param is one parameter of a function type: its mode and type (T25).
type Param struct {
	Mode syntax.Mode
	Type Type
}

// Func is a function type (T25), or with C set a C callback pointer type
// extern(C) fn(...), distinct from every Pert function type (A19, Y11).
type Func struct {
	Params  []Param
	Result  Type
	Noalloc bool // a required contract (C1)
	// Unsafe marks the value of an @unsafe_call function: its caller keeps
	// the declared obligation (A12, T25). No type spelling carries it.
	Unsafe bool
	C      bool // extern(C) fn(...)
	Origin ResultOrigin
}

// ResultOrigin identifies the Y10 origin by position, independently of
// parameter spelling and of where the annotation appears in the result.
type ResultOrigin struct {
	Kind  OriginKind
	Param int // zero-based when Kind is ParamOrigin
}

func (f *Func) String() string {
	var ps []string
	for _, p := range f.Params {
		s := p.Type.String()
		if p.Mode != syntax.NoMode {
			s = p.Mode.String() + " " + s
		}
		ps = append(ps, s)
	}
	s := "fn(" + strings.Join(ps, ", ") + ") -> " + f.Result.String()
	if f.Noalloc {
		s = "noalloc " + s
	}
	if f.Unsafe {
		s = "@unsafe_call " + s
	}
	if f.C {
		s = "extern(C) " + s
	}
	return s
}

// NamedKind is the kind of a nominal type.
type NamedKind int

const (
	StructType NamedKind = iota
	EnumType
)

// TypeName is a struct or enum declaration, user or built-in (T31).
type TypeName struct {
	Name     string // the declared name
	Module   string // the module path; "" for a built-in such as BoundsError
	Kind     NamedKind
	Decl     syntax.Decl // nil for a built-in
	Variants []*Variant  // enums, in declaration order
	Fields   []*Field    // structs, in declaration order
}

// ID is the package-qualified declaration ID, or the bare name of a
// built-in.
func (n *TypeName) ID() string {
	if n.Module == "" {
		return n.Name
	}
	return n.Module + "::" + n.Name
}

// Variant is one enum variant. Payloads are its payload types in declared
// order (Y21); Payload is the first of them, nil for a fieldless variant.
type Variant struct {
	Name     string
	Payload  Type
	Payloads []Type
	Index    int
}

// Field is one struct field.
type Field struct {
	Name string
	Type Type
	Vis  syntax.Vis
}

// Named is a nominal struct or enum type.
type Named struct{ Obj *TypeName }

func (n *Named) String() string { return n.Obj.Name }

// Identical reports type identity (T31): Basic by pointer, Named by
// declaration, constructors by their parts, array lengths and origins
// included.
func Identical(a, b Type) bool {
	return identical(a, b, false)
}

func identical(a, b Type, result bool) bool {
	switch x := a.(type) {
	case *Basic:
		return a == b
	case *Named:
		y, ok := b.(*Named)
		return ok && x.Obj == y.Obj
	case *Array:
		y, ok := b.(*Array)
		return ok && x.Len == y.Len && identical(x.Elem, y.Elem, result)
	case *Slice:
		y, ok := b.(*Slice)
		return ok && Identical(x.Elem, y.Elem)
	case *View:
		y, ok := b.(*View)
		return ok && (result || x.Origin == y.Origin) && Identical(x.Seq, y.Seq)
	case *Option:
		y, ok := b.(*Option)
		return ok && identical(x.Elem, y.Elem, result)
	case *Result:
		y, ok := b.(*Result)
		return ok && identical(x.Ok, y.Ok, result) && identical(x.Err, y.Err, result)
	case *RawPtr:
		y, ok := b.(*RawPtr)
		return ok && Identical(x.Elem, y.Elem)
	case *Func:
		y, ok := b.(*Func)
		if !ok || x.Noalloc != y.Noalloc || x.Unsafe != y.Unsafe || x.C != y.C || x.Origin != y.Origin ||
			len(x.Params) != len(y.Params) || !identical(x.Result, y.Result, true) {
			return false
		}
		for i := range x.Params {
			if x.Params[i].Mode != y.Params[i].Mode || !Identical(x.Params[i].Type, y.Params[i].Type) {
				return false
			}
		}
		return true
	}
	return false
}
