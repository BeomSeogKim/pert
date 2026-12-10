package check

import (
	"cmp"
	"slices"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
)

// RecordCheckFailures records the declarations whose primary semantic errors
// make their evidence incomplete (D3, D6, D21, P24).
func (prog *Program) RecordCheckFailures(findings []diag.Occurrence) {
	prog.failedDecls = nil
	byPath := make(map[string][]diag.Span)
	for _, d := range findings {
		if span, ok := d.Span.(diag.Span); ok && d.Sev == diag.Error {
			byPath[span.Path] = append(byPath[span.Path], span)
		}
	}
	if len(byPath) == 0 {
		return
	}
	prog.failedDecls = make(map[syntax.Decl]bool)
	for _, spans := range byPath {
		slices.SortFunc(spans, func(a, b diag.Span) int { return cmp.Compare(a.Start, b.Start) })
	}
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			spans := byPath[mod.Src.Path]
			for _, decl := range mod.File.Decls {
				if len(spans) == 0 {
					break
				}
				span := checkableDeclSpan(decl)
				if span.File == nil {
					continue
				}
				for len(spans) > 0 && spans[0].Start < span.Start {
					spans = spans[1:]
				}
				for _, primary := range spans {
					if primary.Start >= span.End {
						break
					}
					if primary.End <= span.End {
						prog.failedDecls[decl] = true
						break
					}
				}
			}
		}
	}
}

// P11: imports have their own table and are not Decl subjects.
func checkableDeclSpan(decl syntax.Decl) source.Span {
	switch d := decl.(type) {
	case *syntax.FnDecl:
		return d.Sp
	case *syntax.ExternDecl:
		return d.Sp
	case *syntax.StructDecl:
		return d.Sp
	case *syntax.EnumDecl:
		return d.Sp
	case *syntax.ConstDecl:
		return d.Sp
	}
	return source.Span{}
}
