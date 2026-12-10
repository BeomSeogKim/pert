package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/golden"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/source"
	"pert/internal/toolchain"
)

const exemptionDir = "testdata/exemption"

// J15–J20: the exemption package's lock. Use -run TestExemptionLock
// -update to refresh it.
func TestExemptionLock(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(exemptionDir, "toolchain"))
	tc, ds := toolchain.Open(toolchain.Root("milestone"))
	if len(ds) != 0 {
		t.Fatalf("open exemption toolchain: %v", ds)
	}
	dir := filepath.Join(exemptionDir, "app")
	data, err := os.ReadFile(filepath.Join(dir, "build.plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, ds := plan.Parse(&source.File{Path: "app/build.plan.json", Bytes: data})
	if len(ds) != 0 {
		t.Fatalf("parse plan: %v", ds)
	}
	lock, err := toolchain.WriteLock(p, tc, dir)
	if err != nil {
		t.Fatal(err)
	}
	golden.Check(t, filepath.Join(dir, "build.lock.json"), lock)
}

// P16, P17, P20, J32–J34, V12, V17: an exemptible rule with one trusted
// site outside app::os. As written, the exemption covers the site; each
// variant replaces the policy file and must fail verification under the
// code named. Goldens hold check's compact text, masked as in the
// milestone; refresh them with -run TestExemptionCheck -update.
func TestExemptionCheck(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(exemptionDir, "toolchain"))
	const witness = "trust app::codec::clock::now trusted_fn"
	for _, tc := range []struct {
		name, code string // code is the exemption error; empty when none
		exemptions int
		covered    bool // whether the witness is exempted rather than an error
	}{
		{"written", "", 1, true},
		{"stale", "RULE.0004", 0, false},
		{"closed", "RULE.0008", 0, false},
		{"duplicate", "RULE.0009", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(exemptionDir, "app")
			if tc.name != "written" {
				dir = t.TempDir()
				if err := os.CopyFS(dir, os.DirFS(filepath.Join(exemptionDir, "app"))); err != nil {
					t.Fatal(err)
				}
				rules, err := os.ReadFile(filepath.Join(exemptionDir, "variants", tc.name+".rules"))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(dir, "rules", "app.rules"), string(rules))
			}
			r := Check(dir)

			p, ok := r.Policy.(result.Policy)
			if !ok {
				t.Fatalf("no policy record: %+v", r.Policy)
			}
			var codes []string
			for _, d := range r.Diagnostics {
				codes = append(codes, d.Code)
			}
			wantCodes := []string{"RULE.0001"}
			wantOutcome, wantRule := "violated", "violated"
			if tc.covered {
				wantCodes = nil
			}
			if tc.code != "" {
				wantCodes = append(wantCodes, tc.code)
			}
			if tc.name == "written" {
				wantOutcome, wantRule = "satisfied", "satisfied"
			}
			slices.Sort(codes)
			slices.Sort(wantCodes)
			if r.Outcome != wantOutcome || p.RuleResult != wantRule || p.Exemptions != tc.exemptions || !slices.Equal(codes, wantCodes) {
				t.Errorf("outcome %s, rule result %s, exemptions %d, codes %v; want %s, %s, %d, %v",
					r.Outcome, p.RuleResult, p.Exemptions, codes, wantOutcome, wantRule, tc.exemptions, wantCodes)
			}
			if covered := len(p.Exempted) == 1 && p.Exempted[0].Witness == witness; covered != tc.covered || len(p.Exempted) > 1 {
				t.Errorf("exempted %+v; want the witness covered: %v", p.Exempted, tc.covered)
			}
			wantExempt := "exemptible"
			if tc.code == "RULE.0008" {
				wantExempt = "no"
			}
			for _, d := range r.Diagnostics {
				if d.Code == "RULE.0001" && (d.Witness != witness || d.Exempt != wantExempt) {
					t.Errorf("violation %+v: want witness %q, exempt %s (V17)", d, witness, wantExempt)
				}
			}

			var got bytes.Buffer
			if err := r.WriteText(&got); err != nil {
				t.Fatal(err)
			}
			masked := strings.Join(milestoneRecords(got.String()), "\n")
			golden.Check(t, filepath.Join(exemptionDir, "expected", tc.name+".txt"), []byte(masked))
		})
	}
}
