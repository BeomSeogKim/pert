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
	prog.targetFailedDecls = make(map[string]map[syntax.Decl]int)
	for target, ds := range byTarget {
		if target != "" {
			prog.targetFailedDecls[target] = prog.failedDeclsOf(ds)
		}
	}
}

func (prog *Program) declFailed(target string, decl syntax.Decl) bool {
	_, all := prog.failedDecls[decl]
	_, own := prog.targetFailedDecls[target][decl]
	return all || own
}

type namedPremiseUse struct {
	span        source.Span
	object      Object
	arrayLength bool
	valueGuards []func(*Info) bool
}

// FunctionHasBlockedPremise reports a D6 import failure blocking a premise
// needed by the selected function on target (D27, G10).
func (prog *Program) FunctionHasBlockedPremise(target string, function source.Span) bool {
	excluded := prog.excludedArms[target].spans
	for _, use := range prog.Info.failedImportUses[function] {
		if !insideArm(diag.FromSource(use), excluded) {
			return true
		}
	}
	for _, array := range prog.Info.requiredArrays[function] {
		if !insideArm(diag.FromSource(array.Sp), excluded) && prog.Info.requiredTypeImportFailure(array) != nil {
			return true
		}
	}
	for _, length := range prog.Info.requiredRepeats[function] {
		if prog.Info.failedRepeatImports[length] != nil && !insideArm(diag.FromSource(bodySpan(length)), excluded) {
			return true
		}
	}
	checked := make(map[*Const]bool)
	for _, use := range prog.Info.namedPremiseUses[function] {
		if insideArm(diag.FromSource(use.span), excluded) {
			continue
		}
		switch object := use.object.(type) {
		case *Func:
			if object.Fn == nil {
				continue
			}
			if prog.Info.requiredTypeImportFailure(object.Fn.Result) != nil {
				return true
			}
			for _, param := range object.Fn.Params {
				if prog.Info.requiredTypeImportFailure(param.Type) != nil {
					return true
				}
			}
		case *Const:
			if prog.Info.requiredTypeImportFailure(object.Decl.Type) != nil {
				return true
			}
			// T9, I2: length evaluation records the reached value failure.
			if use.arrayLength {
				continue
			}
			// G30: leave the value-only question for unselected code open.
			unselected := slices.ContainsFunc(use.valueGuards, func(skip func(*Info) bool) bool {
				return skip(prog.Info)
			})
			if unselected || checked[object] {
				continue
			}
			checked[object] = true
			if prog.requiredConstImportFailure(target, object) != nil {
				return true
			}
		}
	}
	return false
}

// SitesUncertainFrom maps the D23 ID of each function of the root package
// that failed checking on target to the source offset from which a site
// could be missing (A33): the start of the body statement that holds its
// earliest primary error, or the declaration's start when that error lies
// outside the body's statements. An expression that could hold a missing
// site holds that error, so it lies inside that statement, and every site
// that starts before it precedes the missing one in A32 order.
func SitesUncertainFrom(prog *Program, target string) map[string]int {
	from := make(map[string]int)
	for _, mod := range prog.Packages[0].Modules {
		for _, decl := range mod.File.Decls {
			fn, ok := decl.(*syntax.FnDecl)
			if !ok || !prog.declFailed(target, decl) {
				continue
			}
			first, ok := prog.failedDecls[decl]
			if own, ok2 := prog.targetFailedDecls[target][decl]; ok2 && (!ok || own < first) {
				first = own
			}
			start := fn.Sp.Start
			if fn.Body != nil {
				for _, st := range fn.Body.Stmts {
					if sp := fullStmtSpan(st); sp.Start <= first && first < sp.End {
						start = sp.Start
					}
				}
			}
			from[mod.Path+"::"+fn.Name.Name] = start
		}
	}
	return from
}

func fullStmtSpan(s syntax.Stmt) source.Span {
	switch s := s.(type) {
	case *syntax.Block:
		return s.Sp
	case *syntax.LetStmt:
		return s.Sp
	case *syntax.ReturnStmt:
		return s.Sp
	case *syntax.BreakStmt:
		return s.Sp
	case *syntax.ContinueStmt:
		return s.Sp
	case *syntax.IfStmt:
		return s.Sp
	case *syntax.WhileStmt:
		return s.Sp
	case *syntax.ForStmt:
		return s.Sp
	case *syntax.MatchStmt:
		return s.Sp
	case *syntax.SplitStmt:
		return s.Sp
	case *syntax.SpawnStmt:
		return s.Sp
	case *syntax.DiscardStmt:
		return s.Sp
	case *syntax.ExprStmt:
		return s.Sp
	case *syntax.AssignStmt:
		return s.Sp
	}
	return source.Span{}
}

// failedDeclsOf maps each declaration that holds a primary error to the
// start of its earliest one.
func (prog *Program) failedDeclsOf(findings []diag.Occurrence) map[syntax.Decl]int {
	byPath := make(map[string][]diag.Span)
	for _, d := range findings {
		if span, ok := d.Span.(diag.Span); ok && d.Sev == diag.Error {
			byPath[span.Path] = append(byPath[span.Path], span)
		}
	}
	if len(byPath) == 0 {
		return nil
	}
	failed := make(map[syntax.Decl]int)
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
						failed[decl] = primary.Start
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
