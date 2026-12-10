package registry

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"
)

func TestTable(t *testing.T) {
	if len(Domains) != 22 || Domains[0] != "PLAN" || Domains[21] != "TOOL" {
		t.Fatalf("domains: %v", Domains)
	}
	if len(Codes) != 220 {
		t.Fatalf("got %d codes, want 220", len(Codes))
	}
	form := regexp.MustCompile(`^[A-Z]+\.[0-9]{4}$`)
	seen := map[string]bool{}
	sev := map[string]int{}
	for _, c := range Codes {
		if !form.MatchString(c.Code) || seen[c.Code] {
			t.Errorf("bad or repeated code %q", c.Code)
		}
		seen[c.Code] = true
		sev[c.Severity+"/"+c.Fixture]++
		if DomainIndex(c.Code) == 0 || len(c.Rules) == 0 || c.Meaning == "" {
			t.Errorf("incomplete entry %+v", c)
		}
	}
	want := map[string]int{"error/J": 25, "error/M": 129, "error/N": 50, "report/N": 16}
	for k, n := range want {
		if sev[k] != n {
			t.Errorf("%s: got %d, want %d", k, sev[k], n)
		}
	}
	c, ok := Lookup("PLAN.0002")
	if !ok || c.Severity != "error" || c.Fixture != "J" ||
		c.Meaning != "A JSON object repeats a key." ||
		len(c.Rules) != 2 || c.Rules[0] != "G4" || c.Rules[1] != "J1" {
		t.Errorf("PLAN.0002: %+v", c)
	}
	if _, ok := Lookup("PLAN.9999"); ok || DomainIndex("NOPE.0001") != 0 {
		t.Error("lookup of an unknown code succeeded")
	}
	if DomainIndex("TYPE.0001") != 6 || DomainIndex("TOOL.0001") != 22 {
		t.Error("domain order")
	}
}

// The generated file must match the chapter as it stands.
func TestGeneratedIsCurrent(t *testing.T) {
	out := filepath.Join(t.TempDir(), "codes_gen.go")
	cmd := exec.Command("go", "run", "./gen", "../../spec/17-diagnostic-registry.md", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gen: %v\n%s", err, b)
	}
	got, _ := os.ReadFile(out)
	have, _ := os.ReadFile("codes_gen.go")
	if !bytes.Equal(got, have) {
		t.Error("codes_gen.go is stale: run go generate ./internal/registry")
	}
}
