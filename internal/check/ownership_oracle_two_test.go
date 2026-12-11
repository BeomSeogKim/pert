package check

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/syntax"
)

// T158 extends the T100 oracle with the dimensions later cards added:
// cleanup owners on every exit and in every full-expression context,
// scoped threads and atomics, function values with obligations and
// @noalloc contracts, and arms that are a place on one path and an owned
// value on another. Every review probe of R07 to R14 is a seed row.
// Expectations come from spec/, never from the checker.
func TestOwnershipOracleTwo(t *testing.T) {
	var rows []oracleRow
	rows = append(rows, oracleProbeRows(t)...)
	rows = append(rows, oracleCleanupRows()...)
	rows = append(rows, oracleThreadRows()...)
	rows = append(rows, oracleFunctionValueRows()...)
	rows = append(rows, oracleMixedArmRows()...)
	ratchet := NewOwnershipOracleRatchet(t)
	for _, row := range rows {
		if row.rules == "" {
			t.Fatalf("missing rule citation: %s", row.name)
		}
		ratchet.Run(row.name, func(t *testing.T, mismatch *OwnershipOracleMismatch) {
			oracleJudge(t, mismatch, row, observeOracleTwo(t, row))
		})
	}
}

// oracleJudge compares one observation with the row's judgment, as
// TestOwnershipOracle does.
func oracleJudge(t *testing.T, mismatch *OwnershipOracleMismatch, row oracleRow, got []string) {
	t.Helper()
	want := slices.Sorted(slices.Values(row.errors))
	tags := fmt.Sprintf("carrier=%s operand=%s edge=%s live=%s arm=%s rules=%s",
		row.carrier, row.operand, row.edge, row.live, row.arm, row.rules)
	if row.vote != "" {
		t.Logf("VOTE %s %s allowed=%v got=%s question=%s", row.name, tags, want, oracleVerdict(got), row.vote)
		if len(want) == 0 {
			return
		}
		if len(got) == 0 {
			mismatch.Addf(OracleAcceptsInvalid, "%s want=reject got=accept", tags)
		} else if slices.ContainsFunc(got, func(code string) bool { return !slices.Contains(want, code) }) {
			mismatch.Addf(OracleWrongDiagnostic, "%s want=one-of-%v got=%s", tags, want, oracleVerdict(got))
		}
		return
	}
	t.Logf("CELL %s %s want=%s got=%s", row.name, tags, oracleVerdict(want), oracleVerdict(got))
	if slices.Equal(want, got) {
		return
	}
	kind := OracleWrongDiagnostic
	switch {
	case len(got) == 0:
		kind = OracleAcceptsInvalid
	case len(want) == 0:
		kind = OracleRejectsValid
	}
	mismatch.Addf(kind, "%s want=%s got=%s", tags, oracleVerdict(want), oracleVerdict(got))
}

// observeOracleTwo is observeOracle followed by the allocation check the
// driver runs after it (D6, C1 to C9, C27), so a @noalloc promise is
// judged as `pert check` judges it.
func observeOracleTwo(t *testing.T, row oracleRow) []string {
	t.Helper()
	mods := row.modules
	if mods == nil {
		mods = map[string]string{"app::a": row.source}
	}
	// D6: a lexical or syntax error ends checking; its codes are the
	// verdict (program would abort the cell instead).
	var syntaxCodes []string
	for _, text := range mods {
		src := &source.File{Path: "app/src/a.pert", Bytes: []byte(text)}
		toks, ld := lex.Lex(src)
		_, pd := syntax.Parse(src, toks)
		for _, d := range append(ld, pd...) {
			if d.Sev == diag.Error {
				syntaxCodes = append(syntaxCodes, d.Code)
			}
		}
	}
	if len(syntaxCodes) != 0 {
		slices.Sort(syntaxCodes)
		return syntaxCodes
	}
	p := program(t, mods)
	ds := Collect(p)
	ds = append(ds, Resolve(p)...)
	for _, mod := range p.Packages[0].Modules {
		ds = append(ds, Attributes(mod.File)...)
	}
	target := row.target
	if target == "" {
		target = macTarget
	}
	ds = append(ds, DeclTypesTarget(p, target)...)
	ds = append(ds, Authority(p)...)
	ds = append(ds, Bodies(p, p.TargetDescriptor(target).PointerBits)...)
	p.SelectTargetArms([]string{target})
	p.RecordCheckFailures(ds)
	own := p.TargetFindings(ds, target)
	own = append(own, OwnershipTarget(p, target)...)
	own = append(own, LoansTarget(p, target)...)
	ds = Cascades(own)
	p.RecordCheckFailures(ds)
	_, costs := NoallocTarget(p, target)
	ds = append(ds, costs...)
	var codes []string
	for _, d := range ds {
		if d.Sev == diag.Error {
			codes = append(codes, d.Code)
		}
	}
	slices.Sort(codes)
	return codes
}

const oracleProbeRoot = "testdata/oracle_probes"

// oracleProbeRows loads the review probes. Each file's first line is
// `// want: accept` or `// want: CODE[+CODE]`, the spec's answer when the
// reviewer wrote it; oracleProbeSuperseded replaces an answer that a
// later vote, correction or fence decision changed.
func oracleProbeRows(t *testing.T) []oracleRow {
	t.Helper()
	var rows []oracleRow
	used := map[string]bool{}
	err := fs.WalkDir(os.DirFS(oracleProbeRoot), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(path.Join(oracleProbeRoot, name))
		if err != nil {
			return err
		}
		first, _, _ := strings.Cut(string(body), "\n")
		want, ok := strings.CutPrefix(first, "// want:")
		if !ok {
			return fmt.Errorf("%s: no want line", name)
		}
		want = strings.TrimSpace(want)
		group := path.Dir(name)
		info, ok := oracleProbeGroups[group]
		if !ok {
			return fmt.Errorf("%s: group %s has no rule citation", name, group)
		}
		id := strings.TrimSuffix(name, ".pert")
		row := oracleRow{name: "probe/" + id, carrier: "probe", operand: group, edge: "probe", live: info.dimension,
			arm: "probe", rules: info.rules, source: string(body)}
		if s, ok := oracleProbeSuperseded[id]; ok {
			used[id] = true
			if s.old != want {
				return fmt.Errorf("%s: superseded entry names want %q, file has %q", name, s.old, want)
			}
			want, row.rules, row.vote = s.now, row.rules+","+s.citation, s.vote
		}
		if want != "accept" {
			row.errors = strings.Split(want, "+")
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for id := range oracleProbeSuperseded {
		if !used[id] {
			t.Fatalf("superseded entry %s names no probe", id)
		}
	}
	return rows
}

type oracleProbeGroup struct{ review, dimension, rules string }

type oracleProbeAnswer struct{ old, now, citation, vote string }
