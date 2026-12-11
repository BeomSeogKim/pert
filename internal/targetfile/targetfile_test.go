package targetfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const darwin = "aarch64-apple-darwin"

// A key the format does not name is invalid, also one that only folds to a
// field name under Unicode case folding (U+017F folds to "s").
func TestDescriptorKeySpelling(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("targets", darwin, "descriptor.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeDescriptor(data, darwin); err != nil {
		t.Fatalf("shipped descriptor: %v", err)
	}
	folded := strings.Replace(string(data), `"os"`, "\"oſ\"", 1)
	if folded == string(data) {
		t.Fatal("the descriptor has no os key")
	}
	if _, err := DecodeDescriptor([]byte(folded), darwin); err == nil {
		t.Error("a key that folds to os is accepted")
	}
}

// G29: a present descriptor availability field must be a dotted version.
func TestDescriptorAvailabilityPresent(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("targets", darwin, "descriptor.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`""`, `null`, `13`, `"13."`} {
		t.Run(value, func(t *testing.T) {
			withLibc := strings.Replace(string(data), `{`, `{"min_libc":`+value+`,`, 1)
			if _, err := DecodeDescriptor([]byte(withLibc), darwin); err == nil {
				t.Error("accepted an invalid min_libc value")
			}
		})
	}
}

// G28, G29: validate target IDs and null at file scope, and validate dotted
// version strings and individual signatures only for their target.
func TestBindingCatalogScope(t *testing.T) {
	const linux = "x86_64-unknown-linux-gnu"
	const linuxEntry = `{"symbol":"f","calling_convention":"sysv-x86_64","params":[],"result":"void"`
	for _, tt := range []struct {
		name, id, section string
		fileOK, sectionOK bool
	}{
		{"unknown target", "x86_64-unknown-linx", `[]`, false, false},
		{"case-folded target", strings.ToUpper(linux), `[]`, false, false},
		{"duplicate symbol", linux, `[` + linuxEntry + `},` + linuxEntry + `}]`, true, false},
		{"null parameter", linux, `[{"symbol":"f","calling_convention":"sysv-x86_64","params":[null],"result":"void"}]`, false, false},
		{"null minimum", linux, `[` + linuxEntry + `,"min_os":null}]`, false, false},
		{"number minimum", linux, `[` + linuxEntry + `,"min_os":5}]`, false, false},
		{"empty minimum", linux, `[` + linuxEntry + `,"min_os":""}]`, true, false},
		{"omitted minima", linux, `[` + linuxEntry + `}]`, true, true},
		{"dotted minima", linux, `[` + linuxEntry + `,"min_os":"5","min_libc":"2.35"}]`, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := `{"schema":"1.0","targets":{"` + darwin + `":[],"` + tt.id + `":` + tt.section + `}}`
			b, err := DecodeBindings([]byte(data))
			if (err == nil) != tt.fileOK {
				t.Fatalf("decoding catalog: error %v, want ok=%v", err, tt.fileOK)
			}
			if err != nil {
				return
			}
			if _, err := b.For(darwin); err != nil {
				t.Errorf("valid Darwin section unavailable: %v", err)
			}
			if _, err := b.For(tt.id); (err == nil) != tt.sectionOK {
				t.Errorf("validating %s section: error %v, want ok=%v", tt.id, err, tt.sectionOK)
			}
		})
	}
}

// G29: a present signature availability field must be a dotted version.
func TestSignatureAvailabilityPresent(t *testing.T) {
	const entry = `{"symbol":"f","calling_convention":"darwin-arm64","params":[],"result":"void"%s}`
	for _, tt := range []struct {
		extra string
		ok    bool
	}{
		{``, true},
		{`,"min_os":"13.0"`, true},
		{`,"min_os":null`, false},
		{`,"min_os":""`, false},
		{`,"min_libc":null`, false},
		{"," + "\"min_oſ\":\"13.0\"", false},
	} {
		data := `{"schema":"1.0","targets":{"` + darwin + `":[` + strings.Replace(entry, "%s", tt.extra, 1) + `]}}`
		b, err := DecodeBindings([]byte(data))
		if err == nil {
			_, err = b.For(darwin)
		}
		if (err == nil) != tt.ok {
			t.Errorf("%s: error %v, want ok=%v", tt.extra, err, tt.ok)
		}
	}
}
