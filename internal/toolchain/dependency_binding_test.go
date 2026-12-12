package toolchain

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
	"pert/internal/source"
)

func newIndependentBindingFixture(t *testing.T) (dependencyFixture, string) {
	t.Helper()
	f := newDependencyFixture(t)
	leaf := f.deps["leaf"]
	dir := filepath.Join(f.dir, leaf.Path)
	path := filepath.Join(dir, "build.plan.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(data), `"os/sys.bindings"]`, `"os/sys.bindings","os/other.bindings"]`, 1)
	write(t, path, text)
	p, ds := plan.Parse(&source.File{Path: "leaf/build.plan.json", Bytes: []byte(text)})
	if len(ds) != 0 || len(p.Bindings) != 2 {
		t.Fatalf("parse leaf with two bindings: %v", ds)
	}
	leaf.Plan = p
	f.deps["leaf"] = leaf
	write(t, filepath.Join(dir, "os/other.bindings"), pinBinding("other_call"))
	return f, dir
}

func TestIndependentDependencyBindingFailures(t *testing.T) {
	for _, tc := range []struct {
		name, changed, failed string
		wrongKind             bool
	}{
		{"R27-3", "os/sys.bindings", "os/other.bindings", false},
		{"missing peer sorts after changed binding", "os/other.bindings", "os/sys.bindings", false},
		{"wrong-kind peer sorts before changed binding", "os/sys.bindings", "os/other.bindings", true},
		{"wrong-kind peer sorts after changed binding", "os/other.bindings", "os/sys.bindings", true},
		{"missing plan", "os/sys.bindings", "build.plan.json", false},
		{"missing source root", "os/sys.bindings", "code/src", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := newIndependentBindingFixture(t)
			original, lock := f.lock(t)
			lockPath := filepath.Join(f.dir, "build.lock.json")
			write(t, lockPath, string(original))
			changed := pinBinding("changed_call")
			write(t, filepath.Join(dir, tc.changed), changed)
			failed := filepath.Join(dir, tc.failed)
			if err := os.RemoveAll(failed); err != nil {
				t.Fatal(err)
			}
			wantCode, wantErr := "PLAN.0020", fs.ErrNotExist
			if tc.wrongKind {
				if err := os.Mkdir(failed, 0o755); err != nil {
					t.Fatal(err)
				}
				wantCode, wantErr = "PLAN.0008", inputfs.ErrPath
			}

			if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
				t.Fatalf("shape: %v", ds)
			}
			in, ds := f.verify(lock)
			if !reflect.DeepEqual(in, TargetInputs{}) {
				t.Errorf("failed verification returned target inputs: %+v", in)
			}
			if got := pinCodes(ds); got != wantCode+" PLAN.0021" {
				t.Errorf("got %s (%v), want %s and independent binding mismatch", got, ds, wantCode)
			} else {
				if !strings.Contains(ds[0].Msg, "leaf/"+tc.failed) {
					t.Errorf("acquisition diagnostic does not identify the failed input: %s", ds[0].Msg)
				}
				logical := "leaf/" + tc.changed
				want := "the binding file " + quote(logical) + " has digest " + plan.FileDigest([]byte(changed)) +
					", the lock pins " + lock.Bindings[logical] + " (J17)"
				if ds[1].Msg != want {
					t.Errorf("mismatch = %q, want %q", ds[1].Msg, want)
				}
				for _, d := range ds {
					if d.Span != (diag.Unavailable{Reason: "missing_prerequisite"}) {
						t.Errorf("%s: want missing_prerequisite, got %v", d.Code, d.Span)
					}
				}
			}
			if b, err := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps); b != nil || !errors.Is(err, wantErr) {
				t.Errorf("write: %q, %v, want no candidate and %v", b, err, wantErr)
			}
			if b, err := os.ReadFile(lockPath); err != nil || !bytes.Equal(b, original) {
				t.Errorf("existing root lock changed: %v", err)
			}
		})
	}
}

func TestIndependentDependencyBindingControls(t *testing.T) {
	f, dir := newIndependentBindingFixture(t)
	_, lock := f.lock(t)
	verify := func(lock *plan.Lock, symbol string) {
		t.Helper()
		in, ds := f.verify(lock)
		if len(ds) != 0 || in.BindingError != nil || in.Descriptor.ID != pinTarget ||
			in.Signatures[symbol].Symbol != symbol || in.Signatures["other_call"].Symbol != "other_call" {
			t.Fatalf("verify %q: %+v, %v", symbol, in, ds)
		}
	}
	verify(lock, "leaf_call")

	write(t, filepath.Join(dir, "os/sys.bindings"), pinBinding("changed_call"))
	_, ds := f.verify(lock)
	if pinCodes(ds) != "PLAN.0021 PLAN.0021" || !strings.HasPrefix(ds[0].Msg, `the dependency "leaf" `) ||
		!strings.HasPrefix(ds[1].Msg, `the binding file "leaf/os/sys.bindings" `) {
		t.Fatalf("complete tree should report the tree and binding mismatches: %v", ds)
	}
	_, fresh := f.lock(t)
	verify(fresh, "changed_call")
}
