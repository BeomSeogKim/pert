package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

// publicationEntry is one observed directory entry: its kind, and the digest
// of a regular file or the target of a symbolic link.
type publicationEntry struct {
	Kind   string `json:"kind"`
	Digest string `json:"digest,omitempty"`
	Target string `json:"target,omitempty"`
}

// publicationState is the observed package: every entry other than the lock,
// the lock entry, and whether the lock and the binding are one file.
type publicationState struct {
	Inputs map[string]publicationEntry `json:"inputs"`
	Lock   publicationEntry            `json:"lock"`
	Shared bool                        `json:"shared"`
}

func publicationDigest(b []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(b))
}

func observeEntry(t *testing.T, path string) (publicationEntry, os.FileInfo) {
	t.Helper()
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return publicationEntry{Kind: "absent"}, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			t.Fatal(err)
		}
		return publicationEntry{Kind: "symlink", Target: target}, info
	case info.Mode().IsRegular():
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return publicationEntry{Kind: "regular", Digest: publicationDigest(b)}, info
	case info.IsDir():
		return publicationEntry{Kind: "dir"}, info
	}
	return publicationEntry{Kind: "other"}, info
}

func observePublication(t *testing.T, dir string) publicationState {
	t.Helper()
	s := publicationState{Inputs: map[string]publicationEntry{}}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." || rel == "build.lock.json" {
			return err
		}
		s.Inputs[rel], _ = observeEntry(t, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var lockInfo os.FileInfo
	s.Lock, lockInfo = observeEntry(t, filepath.Join(dir, "build.lock.json"))
	_, bindingInfo := observeEntry(t, filepath.Join(dir, "package.bindings"))
	s.Shared = lockInfo != nil && bindingInfo != nil && os.SameFile(lockInfo, bindingInfo)
	return s
}

// publicationFixture writes the R33-2 root-only package: the clean milestone
// declaring the regular binding package.bindings with an empty JSON catalog,
// any further declared bindings, and the lock entry in the given state.
func publicationFixture(t *testing.T, dest string, extra []string) string {
	t.Helper()
	dir := copyMilestone(t, "clean")
	planPath := filepath.Join(dir, "build.plan.json")
	b, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	p["bindings"] = append([]string{"package.bindings"}, extra...)
	if b, err = json.Marshal(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, b, 0o644); err != nil {
		t.Fatal(err)
	}
	binding := filepath.Join(dir, "package.bindings")
	if err := os.WriteFile(binding, publicationStart, 0o644); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(dir, "build.lock.json")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	switch dest {
	case "absent":
	case "separate":
		err = os.WriteFile(lock, publicationStart, 0o644)
	case "shared":
		if err = os.Link(binding, lock); err != nil {
			t.Skipf("platform limit: cannot give the lock and the binding one file identity: %v", err)
		}
	case "symlink":
		err = os.Symlink("package.bindings", lock)
	default:
		t.Fatalf("destination %q", dest)
	}
	if err != nil {
		t.Fatal(err)
	}
	// Check the actual identity before any command runs.
	s := observePublication(t, dir)
	want := map[string]publicationEntry{
		"absent":   {Kind: "absent"},
		"separate": {Kind: "regular", Digest: publicationDigest(publicationStart)},
		"shared":   {Kind: "regular", Digest: publicationDigest(publicationStart)},
		"symlink":  {Kind: "symlink", Target: "package.bindings"},
	}[dest]
	if s.Lock != want || s.Shared != (dest == "shared") ||
		s.Inputs["package.bindings"] != (publicationEntry{Kind: "regular", Digest: publicationDigest(publicationStart)}) {
		t.Fatalf("fixture %s: %+v", dest, s)
	}
	for _, name := range extra {
		if s.Inputs[name].Kind != "" {
			t.Fatalf("fixture %s: extra binding %s exists", dest, name)
		}
	}
	return dir
}

var publicationStart = []byte("{}\n")

// J36, J17, J15, J38, G6, V10: publishing the lock leaves every declared
// input as it was, so the saved lock pins the retained bytes and immediate
// verification succeeds, whether the old lock is a separate file or another
// name for a declared binding (R33-2, B-23). A failure before publication
// publishes nothing, and the destination rules are kept.
func TestLockPublicationDeclaredInputs(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))

	// The independent candidate: a separate fixture with no old lock.
	candidateDir := publicationFixture(t, "absent", nil)
	created := Plan(candidateDir, []string{"--write-lock"})
	if created.Outcome != "resolved" || len(created.Diagnostics) != 0 {
		t.Fatalf("candidate %s %+v", created.Outcome, created.Diagnostics)
	}
	candidate, err := os.ReadFile(filepath.Join(candidateDir, "build.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Bindings map[string]string `json:"bindings"`
	}
	if err := json.Unmarshal(candidate, &decoded); err != nil {
		t.Fatal(err)
	}
	pin := publicationDigest(publicationStart)
	if !reflect.DeepEqual(decoded.Bindings, map[string]string{"app/package.bindings": pin}) {
		t.Fatalf("candidate bindings %v", decoded.Bindings)
	}
	t.Logf("T269OBS %s", mustJSON(t, map[string]any{"case": "candidate", "lock": publicationDigest(candidate), "bytes": len(candidate)}))

	for _, dest := range []string{"absent", "separate", "shared", "symlink"} {
		for _, fault := range []string{"none", "pre"} {
			t.Run(fmt.Sprintf("dest=%s/fault=%s", dest, fault), func(t *testing.T) {
				var extra []string
				if fault == "pre" {
					extra = []string{"absent.bindings"}
				}
				dir := publicationFixture(t, dest, extra)
				before := observePublication(t, dir)
				r := Plan(dir, []string{"--write-lock"})
				after := observePublication(t, dir)
				codes := []string{}
				for _, d := range r.Diagnostics {
					codes = append(codes, d.Code)
				}
				obs := map[string]any{
					"case": t.Name(), "outcome": r.Outcome, "status": result.ExitStatus(r.Outcome),
					"codes": codes, "before": before, "after": after,
				}
				defer func() { t.Logf("T269OBS %s", mustJSON(t, obs)) }()

				// Every declared input remains unchanged, in every case.
				if !reflect.DeepEqual(before.Inputs, after.Inputs) {
					for name, e := range before.Inputs {
						if after.Inputs[name] != e {
							t.Errorf("input %s changed: %+v -> %+v", name, e, after.Inputs[name])
						}
					}
					for name, e := range after.Inputs {
						if _, ok := before.Inputs[name]; !ok {
							t.Errorf("input %s appeared: %+v", name, e)
						}
					}
				}

				switch {
				case fault == "pre":
					// J36, J38: the absent binding fails creation before publication.
					rootCreationResult(t, r, []string{"PLAN.0020"})
					if after.Lock != before.Lock || after.Shared != before.Shared {
						t.Errorf("published on failure: %+v -> %+v", before, after)
					}
				case dest == "symlink":
					// J36: the existing rule refuses to write through a symbolic link.
					if r.Outcome != "missing_prerequisite" || result.ExitStatus(r.Outcome) != 2 ||
						len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "PLAN.0008" || r.Diagnostics[0].Sev != diag.Error {
						t.Errorf("symbolic link destination: %s %+v", r.Outcome, r.Diagnostics)
					}
					if after.Lock != before.Lock {
						t.Errorf("published through a symbolic link: %+v -> %+v", before.Lock, after.Lock)
					}
				case r.Outcome == "resolved":
					// A successful publication matches the candidate and verifies.
					if result.ExitStatus(r.Outcome) != 0 || len(r.Diagnostics) != 0 || !r.End.Complete ||
						r.End.Errors != 0 || r.End.Reports != 0 || r.End.Omitted != 0 {
						t.Errorf("success result: %+v", r)
					}
					got, err := os.ReadFile(filepath.Join(dir, "build.lock.json"))
					if err != nil || after.Lock.Kind != "regular" || !bytes.Equal(got, candidate) {
						t.Errorf("saved lock %+v %v differs from candidate %s", after.Lock, err, publicationDigest(candidate))
					}
					if after.Inputs["package.bindings"].Digest != pin {
						t.Errorf("lock pins %s, binding is %s", pin, after.Inputs["package.bindings"].Digest)
					}
					c := Check(dir)
					obs["check"] = map[string]any{"outcome": c.Outcome, "diagnostics": c.Diagnostics,
						"input_hash": c.InputHash, "plan_id": c.PlanID}
					if c.Outcome != "satisfied" || len(c.Diagnostics) != 0 {
						t.Errorf("immediate check %s %+v", c.Outcome, c.Diagnostics)
					}
					// V10: plan reports the identities that check reports.
					if r.PlanID != c.PlanID || r.InputHash != c.InputHash {
						t.Errorf("plan identities %v %v, check %v %v", r.PlanID, r.InputHash, c.PlanID, c.InputHash)
					}
				case dest == "shared":
					// No alias policy is prescribed: a refusal is allowed when it
					// matches its status and publishes nothing.
					if result.ExitStatus(r.Outcome) == 0 || len(r.Diagnostics) == 0 || r.End.Complete ||
						r.End.Errors != len(r.Diagnostics) {
						t.Errorf("refusal result: %+v", r)
					}
					for _, d := range r.Diagnostics {
						if d.Sev != diag.Error {
							t.Errorf("refusal occurrence: %+v", d)
						}
					}
					if after.Lock != before.Lock || !after.Shared {
						t.Errorf("published on refusal: %+v -> %+v", before, after)
					}
				default:
					t.Errorf("creation %s %+v", r.Outcome, r.Diagnostics)
				}
			})
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
