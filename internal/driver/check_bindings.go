package driver

import (
	"slices"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/syntax"
)

// G13: an opaque package input can be pinned without consulting it. Once a
// target checks an extern, all declared package catalogs must be readable.
func (c *checkRun) requireBindings(prog *check.Program, verified []string, ds []diag.Occurrence) ([]string, []diag.Occurrence) {
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			for _, decl := range mod.File.Decls {
				if _, ok := decl.(*syntax.ExternDecl); ok {
					return c.requireBindingEvidence(verified, ds)
				}
			}
		}
	}
	return verified, ds
}

func (c *checkRun) requireBindingEvidence(verified []string, ds []diag.Occurrence) ([]string, []diag.Occurrence) {
	available := slices.DeleteFunc(slices.Clone(verified), func(id string) bool {
		err := c.targetInputs[id].BindingError
		if err == nil {
			return false
		}
		c.missingPins[id] = true
		ds = append(ds, diag.Occurrence{
			Code: "TARGET.0003", Sev: diag.Error, Target: id, Span: unavailable("missing_prerequisite"),
			Msg: "Cannot read package binding signatures: " + err.Error(),
		})
		return true
	})
	return available, ds
}
