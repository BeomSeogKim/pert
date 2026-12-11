package targetfile

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Signature records the target ABI of one external C symbol (A19, G11).
type Signature struct {
	Symbol            string   `json:"symbol"`
	CallingConvention string   `json:"calling_convention"`
	Params            []string `json:"params"`
	Result            string   `json:"result"`
	MinOS             string   `json:"min_os,omitempty"`
	MinLibc           string   `json:"min_libc,omitempty"`
}

type Bindings map[string][]Signature

// DecodeBindings reads a package or platform binding. A present target key
// with [] records a catalog that supplies no symbols for that target.
func DecodeBindings(data []byte) (Bindings, error) {
	var f struct {
		Schema  string   `json:"schema"`
		Targets Bindings `json:"targets"`
	}
	if err := decode(data, &f); err != nil {
		return nil, err
	}
	if f.Schema != "1.0" || f.Targets == nil {
		return nil, fmt.Errorf("expected schema 1.0 and a targets object")
	}
	for _, id := range slices.Sorted(maps.Keys(f.Targets)) {
		entries := f.Targets[id]
		d := Default(id)
		if d.ID == "" || entries == nil {
			return nil, fmt.Errorf("expected an array of signatures for a supported target, got %q", id)
		}
		symbols := make(map[string]bool)
		for _, s := range entries {
			if err := s.validate(d); err != nil {
				return nil, fmt.Errorf("%s: %w", id, err)
			}
			if symbols[s.Symbol] {
				return nil, fmt.Errorf("%s: duplicate signature for %q", id, s.Symbol)
			}
			symbols[s.Symbol] = true
		}
	}
	return f.Targets, nil
}

func (s Signature) validate(d Descriptor) error {
	if s.Symbol == "" || strings.ContainsFunc(s.Symbol, unicode.IsControl) {
		return fmt.Errorf("invalid symbol %q", s.Symbol)
	}
	switch s.CallingConvention {
	case "darwin-arm64", "sysv-x86_64", "windows-x64":
	default:
		return fmt.Errorf("invalid calling convention for %q", s.Symbol)
	}
	if s.MinOS != "" && !Version(s.MinOS) || s.MinLibc != "" && (d.MinLibc == "" || !Version(s.MinLibc)) {
		return fmt.Errorf("invalid availability for %q", s.Symbol)
	}
	if s.Params == nil || !validType(s.Result, true) {
		return fmt.Errorf("invalid signature for %q", s.Symbol)
	}
	for _, p := range s.Params {
		if !validType(p, false) {
			return fmt.Errorf("invalid parameter type %q for %q", p, s.Symbol)
		}
	}
	return nil
}

func validType(s string, result bool) bool {
	p := s
	return readType(&p, result, false, 0) && p == ""
}

// readType consumes one normalized ABI type. Inline arrays are allowed in
// structures, and void is allowed only in a function result.
func readType(p *string, result, field bool, depth int) bool {
	if depth > 128 {
		return false
	}
	i := strings.IndexAny(*p, "(),")
	if i < 0 {
		i = len(*p)
	}
	name := (*p)[:i]
	*p = (*p)[i:]
	switch name {
	case "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64", "ptr":
		return true
	case "void":
		return result
	case "struct", "array", "fn":
		if !take(p, "(") {
			return false
		}
	default:
		return false
	}
	if name == "array" {
		n, rest, ok := strings.Cut(*p, ",")
		count, err := strconv.ParseUint(n, 10, 64)
		if !field || !ok || err != nil || count == 0 || n != strconv.FormatUint(count, 10) {
			return false
		}
		*p = rest
		return readType(p, false, true, depth+1) && take(p, ")")
	}
	if !readType(p, name == "fn", name == "struct", depth+1) {
		return false
	}
	for take(p, ",") {
		if !readType(p, false, name == "struct", depth+1) {
			return false
		}
	}
	return take(p, ")")
}

func take(p *string, prefix string) bool {
	if tail, ok := strings.CutPrefix(*p, prefix); ok {
		*p = tail
		return true
	}
	return false
}
