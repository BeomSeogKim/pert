// Package targetfile decodes the stage-0 target inputs of G11 and G12.
package targetfile

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Descriptor holds the G12 facts used by stage 0.
type Descriptor struct {
	Schema            string `json:"schema"`
	ID                string `json:"id"`
	PointerBits       int    `json:"pointer_bits"`
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	ABI               string `json:"abi"`
	CallingConvention string `json:"calling_convention"`
	ObjectFormat      string `json:"object_format"`
	CPUBaseline       string `json:"cpu_baseline"`
	MinOS             string `json:"min_os"`
	MinLibc           string `json:"min_libc,omitempty"`
	SystemLibrary     string `json:"system_library,omitempty"`
}

// Values is the ordered set of G27 enum variants.
func (d Descriptor) Values() [3]string { return [3]string{d.OS, d.Arch, d.ABI} }

// These copies let plan parsing and standalone compiler passes apply G1,
// G27 and J7 before a toolchain is selected. Driver checks load pinned files.
//
//go:embed targets/*/descriptor.json
var defaultsFS embed.FS

var defaults = func() map[string]Descriptor {
	descriptors := make(map[string]Descriptor)
	paths, _ := fs.Glob(defaultsFS, "targets/*/descriptor.json")
	for _, path := range paths {
		data, _ := defaultsFS.ReadFile(path)
		var d Descriptor
		if err := decode(data, &d); err != nil {
			panic(err)
		}
		descriptors[d.ID] = d
	}
	return descriptors
}()

func IDs() []string { return slices.Sorted(maps.Keys(defaults)) }

func Default(id string) Descriptor { return defaults[id] }

// DecodeDescriptor checks the fixed v0 ABI and deployment facts before a
// descriptor is used with the stage-0 checker or the native backend.
func DecodeDescriptor(data []byte, id string) (Descriptor, error) {
	var raw struct {
		Descriptor
		MinLibc *string `json:"min_libc"`
	}
	if err := decode(data, &raw); err != nil {
		return raw.Descriptor, err
	}
	d := raw.Descriptor
	// G29: a present minimum must be dotted, even when the target has no
	// libc floor and an omitted field would decode as the empty string.
	if !Version(d.MinOS) || raw.MinLibc != nil && !Version(*raw.MinLibc) {
		return d, fmt.Errorf("invalid descriptor availability for %q", id)
	}
	if raw.MinLibc != nil {
		d.MinLibc = *raw.MinLibc
	}
	if expected := Default(id); expected.ID == "" || d != expected {
		return d, fmt.Errorf("descriptor for %q does not state the supported v0 target facts", id)
	}
	return d, nil
}

// Version is the dotted decimal version form used by J7.
func Version(s string) bool {
	for _, c := range strings.Split(s, ".") {
		if c == "" || strings.Trim(c, "0123456789") != "" {
			return false
		}
	}
	return true
}

func decode(data []byte, out any) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("expected UTF-8 JSON")
	}
	tokens := json.NewDecoder(bytes.NewReader(data))
	first, err := tokens.Token()
	if err != nil {
		return err
	}
	if first != json.Delim('{') {
		return fmt.Errorf("expected a JSON object")
	}
	if err := uniqueKeys(tokens, '{', 0); err != nil {
		return err
	}
	if _, err := tokens.Token(); err != io.EOF {
		return fmt.Errorf("expected one JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func uniqueKeys(dec *json.Decoder, open json.Delim, depth int) error {
	if depth > 128 {
		return fmt.Errorf("JSON is nested too deeply")
	}
	var keys map[string]bool
	if open == '{' {
		keys = make(map[string]bool)
	}
	for dec.More() {
		if keys != nil {
			k, err := dec.Token()
			if err != nil {
				return err
			}
			// Every key the format names is lowercase ASCII. encoding/json
			// matches field names under Unicode case folding, so any other
			// key could stand for a known one (U+017F for "s").
			key := k.(string)
			if strings.ContainsFunc(key, func(r rune) bool { return r > unicode.MaxASCII || 'A' <= r && r <= 'Z' }) {
				return fmt.Errorf("unexpected JSON key %q", key)
			}
			if keys[key] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			keys[key] = true
		}
		t, err := dec.Token()
		if err != nil {
			return err
		}
		// G29: no value of the format is null; decoding would take it for an
		// omitted field.
		if t == nil {
			return fmt.Errorf("unexpected JSON null")
		}
		if d, ok := t.(json.Delim); ok {
			if err := uniqueKeys(dec, d, depth+1); err != nil {
				return err
			}
		}
	}
	_, err := dec.Token()
	return err
}
