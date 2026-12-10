package check

import (
	"cmp"
	"slices"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/syntax"
)

// RecordCheckFailures records the declarations whose primary semantic errors
// make their evidence incomplete (D3, D6, D21, P24). An error without a
// target applies to every target; one with a target only to that target (G9).
func (prog *Program) RecordCheckFailures(findings []diag.Occurrence) {
	byTarget := make(map[string][]diag.Occurrence)
	for _, d := range findings {
		byTarget[d.Target] = append(byTarget[d.Target], d)
	}
	prog.failedDecls = prog.failedDeclsOf(byTarget[""])
	prog.targetFailedDecls = make(map[string]map[syntax.Decl]bool)
	for target, ds := range byTarget {
		if target != "" {
			prog.targetFailedDecls[target] = prog.failedDeclsOf(ds)
		}
	}
}

func (prog *Program) declFailed(target string, decl syntax.Decl) bool {
	return prog.failedDecls[decl] || prog.targetFailedDecls[target][decl]
}

func (prog *Program) failedDeclsOf(findings []diag.Occurrence) map[syntax.Decl]bool {
	byPath := make(map[string][]diag.Span)
	for _, d := range findings {
		if span, ok := d.Span.(diag.Span); ok && d.Sev == diag.Error {
			byPath[span.Path] = append(byPath[span.Path], span)
		}
	}
	if len(byPath) == 0 {
		return nil
	}
	failed := make(map[syntax.Decl]bool)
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
						failed[decl] = true
						break
					}
				}
			}
		}
	}
	return failed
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
