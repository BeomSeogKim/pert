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

// A present min_os or min_libc is a dotted version; null and "" are not the
// omitted field.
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
