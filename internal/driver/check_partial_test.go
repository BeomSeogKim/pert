package driver

import (
	"path/filepath"
	"testing"

	"pert/internal/diag"
)

// P24, D21: the failed const in app::os::bad leaves the codec import known.
func TestCheckMilestoneMutantDiagnostics(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	r := Check(filepath.Join(milestoneDir, "mutant"))
	if len(r.Diagnostics) != 2 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	typeError, ruleError := r.Diagnostics[0], r.Diagnostics[1]
	span, ok := typeError.Span.(diag.Span)
	if typeError.Code != "TYPE.0001" || !ok || span.Path != "app/src/os/bad.pert" ||
		ruleError.Code != "RULE.0001" || ruleError.Rule != "app::layers" {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
}
