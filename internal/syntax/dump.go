package syntax

import (
	"fmt"
	"reflect"
	"strings"
)

func (v Vis) String() string    { return [...]string{"private", "pub", "pub(package)"}[v] }
func (m Mode) String() string   { return [...]string{"none", "read", "write"}[m] }
func (k FnKind) String() string { return [...]string{"fn", "noalloc", "extern_c"}[k] }

// Dump renders a node as an S-expression for tests: `(Type Field=value ...)`
// with spans, nil values, empty lists, false and zero enums left out; an
// Ident is its name, a Path its segments joined by "::", a Lit its text.
func Dump(n any) string {
	var b strings.Builder
	dump(&b, reflect.ValueOf(n))
	return b.String()
}

func dump(b *strings.Builder, v reflect.Value) {
	if v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	switch x := v.Interface().(type) {
	case *Ident:
		b.WriteString(x.Name)
		return
	case *Path:
		for i, s := range x.Segs {
			if i > 0 {
				b.WriteString("::")
			}
			b.WriteString(s.Name)
		}
		return
	case *Lit:
		b.WriteString(x.Text)
		return
	case fmt.Stringer:
		b.WriteString(x.String())
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		dump(b, v.Elem())
	case reflect.Struct:
		b.WriteString("(" + v.Type().Name())
		for i := 0; i < v.NumField(); i++ {
			f, name := v.Field(i), v.Type().Field(i).Name
			if name == "Sp" || f.IsZero() || (f.Kind() == reflect.Slice && f.Len() == 0) {
				continue
			}
			b.WriteString(" " + name + "=")
			dump(b, f)
		}
		b.WriteString(")")
	case reflect.Slice:
		b.WriteString("[")
		for i := 0; i < v.Len(); i++ {
			if i > 0 {
				b.WriteString(" ")
			}
			dump(b, v.Index(i))
		}
		b.WriteString("]")
	default:
		fmt.Fprint(b, v.Interface())
	}
}
