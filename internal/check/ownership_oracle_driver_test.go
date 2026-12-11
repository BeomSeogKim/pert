package check_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/driver"
	"pert/internal/result"
)

const oraclePlan = `{"schema":"1.0","package":"app","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"}]`

func oracleWrite(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func oraclePackage(t *testing.T, options string) string {
	t.Helper()
	dir := t.TempDir()
	oracleWrite(t, dir, "build.plan.json", oraclePlan+options+"}")
	oracleWrite(t, dir, "src/a.pert", "fn f() {}\n")
	return dir
}

func oracleToolchain(t *testing.T) {
	t.Helper()
	root, err := filepath.Abs("../driver/testdata/toolchain")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", root)
}

func oracleLock(t *testing.T, dir string) {
	t.Helper()
	if got := driver.Plan(dir, []string{"--write-lock"}); got.Outcome != "resolved" {
		t.Fatalf("seed setup could not resolve reference input: %s %v", got.Outcome, got.Diagnostics)
	}
}

func oracleRemove(t *testing.T, dir, file string) {
	t.Helper()
	if err := os.Remove(filepath.Join(dir, file)); err != nil {
		t.Fatal(err)
	}
}

func oracleCheckRecord(t *testing.T, mismatch *check.OwnershipOracleMismatch, got *result.Result, rule, outcome string, complete bool, codes ...string) {
	t.Helper()
	var reported []string
	for _, occ := range got.Diagnostics {
		if occ.Sev == diag.Error {
			reported = append(reported, occ.Code)
		}
	}
	slices.Sort(reported)
	t.Logf("DRIVER %s want=%s/%v complete=%v got=%s/%v complete=%v", rule, outcome, codes, complete, got.Outcome, reported, got.End.Complete)
	if got.Outcome != outcome || got.End.Complete != complete || !slices.Equal(reported, codes) {
		kind := check.OracleWrongDiagnostic
		wantAccepted, gotAccepted := result.ExitStatus(outcome) == 0, result.ExitStatus(got.Outcome) == 0
		switch {
		case !wantAccepted && gotAccepted:
			kind = check.OracleAcceptsInvalid
		case wantAccepted && !gotAccepted:
			kind = check.OracleRejectsValid
		}
		mismatch.Addf(kind, "%s want=%s/%v complete=%v got=%s/%v complete=%v",
			rule, outcome, codes, complete, got.Outcome, reported, got.End.Complete)
	}
}

func oracleNoLock(mismatch *check.OwnershipOracleMismatch, dir string) {
	if _, err := os.Stat(filepath.Join(dir, "build.lock.json")); !errors.Is(err, fs.ErrNotExist) {
		mismatch.Addf(check.OracleWrongDiagnostic, "J36: expected no lock after failed resolution, stat error = %v", err)
	}
}

// Package inputs are not source operands. These report seeds use a
// separate observer and do not enter the ownership cross-product.
func TestOwnershipOracleDriverSeeds(t *testing.T) {
	oracleToolchain(t)
	ratchet := check.NewOwnershipOracleRatchet(t)
	const inputs = `,"tests":{"inputs":["data.txt"]}`
	ratchet.Run("R05-08-independent-source-error", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, inputs)
		oracleWrite(t, dir, "data.txt", "fixture\n")
		oracleLock(t, dir)
		oracleRemove(t, dir, "data.txt")
		oracleWrite(t, dir, "src/a.pert", "fn f() -> u8 { return true; }\n")
		oracleCheckRecord(t, mismatch, driver.Check(dir), "D6,J12,V4,V6", "missing_prerequisite", false, "PLAN.0022", "TYPE.0001")
	})
	ratchet.Run("R05-09-failed-lock", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, inputs)
		oracleCheckRecord(t, mismatch, driver.Plan(dir, []string{"--write-lock"}), "J12,J36,V4", "missing_prerequisite", false, "PLAN.0022")
		oracleNoLock(mismatch, dir)
	})
	ratchet.Run("R05-10-fixture-path", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, `,"compile_fixtures":[{"path":"fixtures/sample"}]`)
		oracleWrite(t, dir, "fixtures/sample/build.plan.json", oraclePlan+"}")
		oracleWrite(t, dir, "fixtures/sample/src/a.pert", "fn f() {}\n")
		oracleWrite(t, dir, "fixtures/sample/first\tsecond.txt", "fixture\n")
		oracleCheckRecord(t, mismatch, driver.Plan(dir, []string{"--write-lock"}), "G25,J20,J21,J36", "missing_prerequisite", false, "PLAN.0008")
		oracleNoLock(mismatch, dir)
	})
	ratchet.Run("R05-11-exact-spelling", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, `,"tests":{"inputs":["Data/value"]}`)
		oracleWrite(t, dir, "data/value", "fixture\n")
		got := driver.Plan(dir, []string{"--write-lock"})
		t.Logf("VOTE J3/G25/J38: want=reject got=%s codes=%v; J38 settles bindings, not generic tests.inputs", got.Outcome, got.Diagnostics)
		if got.Outcome != "missing_prerequisite" || len(got.Diagnostics) != 1 ||
			(got.Diagnostics[0].Code != "PLAN.0008" && got.Diagnostics[0].Code != "PLAN.0022") {
			kind := check.OracleWrongDiagnostic
			if result.ExitStatus(got.Outcome) == 0 {
				kind = check.OracleAcceptsInvalid
			}
			mismatch.Addf(kind, "J3: expected rejection for input with no exact directory entry")
		}
		oracleNoLock(mismatch, dir)
	})
	ratchet.Run("R06-12-two-missing-inputs", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, inputs+`,"policy":["policy.rules"]`)
		oracleWrite(t, dir, "data.txt", "fixture\n")
		oracleWrite(t, dir, "policy.rules", "schema 1.0;\n")
		oracleLock(t, dir)
		oracleRemove(t, dir, "data.txt")
		oracleRemove(t, dir, "policy.rules")
		oracleCheckRecord(t, mismatch, driver.Check(dir), "D6,J12,V4,V6", "missing_prerequisite", false, "PLAN.0022", "PLAN.0022")
	})
	ratchet.Run("R06-13-malformed-fixture-plan", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS("../driver/testdata/policy")); err != nil {
			t.Fatal(err)
		}
		oracleRemove(t, dir, "build.lock.json")
		oracleWrite(t, dir, "fixtures/hot-pass/build.plan.json", "{\n")
		oracleCheckRecord(t, mismatch, driver.Plan(dir, []string{"--write-lock"}), "J21,J36,V4", "invalid_invocation", false, "PLAN.0001")
		oracleNoLock(mismatch, dir)
	})
	ratchet.Run("R06-14-ordinary-source-path", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, "")
		oracleWrite(t, dir, "src/first\tsecond.pert", "fn g() {}\n")
		oracleCheckRecord(t, mismatch, driver.Plan(dir, []string{"--write-lock"}), "G25,J20,V6,V23", "missing_prerequisite", false, "PLAN.0008")
		oracleNoLock(mismatch, dir)
	})
}

type oracleQueryRow struct {
	ID   any `json:"id"`
	Data struct {
		Kind        string           `json:"kind"`
		Primitive   string           `json:"primitive"`
		Obligations []map[string]any `json:"obligations"`
	} `json:"data"`
}

func oracleTrustedRows(t *testing.T, dir, selector string) (*result.Result, []oracleQueryRow) {
	t.Helper()
	got := driver.Query(dir, []string{"trusted-sites", selector})
	encoded, err := json.Marshal(got.Evidence)
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		Rows []oracleQueryRow `json:"rows"`
	}
	if err := json.Unmarshal(encoded, &evidence); err != nil {
		t.Fatal(err)
	}
	return got, evidence.Rows
}

func TestOwnershipOracleQuerySeeds(t *testing.T) {
	oracleToolchain(t)
	ratchet := check.NewOwnershipOracleRatchet(t)
	ratchet.Run("R04-16-ambiguous-id", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, "")
		oracleWrite(t, dir, "src/parent.pert", "@trusted(\"Outer.\") fn child() {}\n")
		oracleWrite(t, dir, "src/parent/child.pert", "@trusted(\"Inner.\") fn touch() {}\n")
		oracleLock(t, dir)
		got, _ := oracleTrustedRows(t, dir, "app::parent::child")
		oracleCheckRecord(t, mismatch, got, "D18,D24,V4", "invalid_invocation", false, "TOOL.0003")
	})
	ratchet.Run("R04-17-obligations", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, "")
		oracleWrite(t, dir, "src/a.pert", `@trusted("Destination is writable.")
@unsafe_call("Caller supplies storage.")
@export("poke")
fn poke(p: RawPtr<u8>) { raw_store(p, 0u8); }
`)
		oracleLock(t, dir)
		got, rows := oracleTrustedRows(t, dir, "app::a::poke")
		oracleCheckRecord(t, mismatch, got, "A34,B9,K25", "answered", true)
		var declaration, primitive bool
		for _, row := range rows {
			switch row.Data.Kind {
			case "trusted_fn":
				declaration = len(row.Data.Obligations) == 2
			case "unchecked_op":
				primitive = row.Data.Primitive == "raw_store" && len(row.Data.Obligations) > 0
			}
		}
		if !declaration || !primitive {
			mismatch.Addf(check.OracleWrongDiagnostic, "A34: want two declaration obligations and named raw_store obligations, got %+v", rows)
		}
	})
	ratchet.Run("R04-18-known-site-prefix", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, "")
		oracleWrite(t, dir, "src/a.pert", "@trusted(\"Destination is writable.\") fn poke(p: RawPtr<u8>) { raw_store(p, 0u8); missing(); }")
		oracleLock(t, dir)
		got, rows := oracleTrustedRows(t, dir, "app::a::poke")
		oracleCheckRecord(t, mismatch, got, "A32,A33,P24", "answered", false, "NAME.0001")
		if !slices.ContainsFunc(rows, func(row oracleQueryRow) bool {
			id, ok := row.ID.(string)
			return ok && id == "app::a::poke unchecked_op #0"
		}) {
			mismatch.Addf(check.OracleWrongDiagnostic, "A33: want the established site ID despite a later unknown site, got %+v", rows)
		}
	})
	ratchet.Run("R04-18-duplicate-owner-id", func(t *testing.T, mismatch *check.OwnershipOracleMismatch) {
		dir := oraclePackage(t, "")
		oracleWrite(t, dir, "src/a.pert", `@trusted("First.") fn poke() {}
@trusted("Second.") fn poke() {}
`)
		oracleLock(t, dir)
		got, rows := oracleTrustedRows(t, dir, "app::a")
		oracleCheckRecord(t, mismatch, got, "A33,D23,P24", "answered", false, "NAME.0004")
		for _, row := range rows {
			if row.Data.Kind == "trusted_fn" {
				if _, known := row.ID.(string); known {
					mismatch.Addf(check.OracleWrongDiagnostic, "A33: duplicate owner cannot have known site identity, got %v", row.ID)
				}
			}
		}
	})
}
