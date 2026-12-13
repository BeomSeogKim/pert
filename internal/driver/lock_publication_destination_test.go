package driver

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"pert/internal/result"
)

// J36: a writable shared destination must publish a distinct file with
// the same permissions. An unwritable or nonregular destination must remain.
func TestLockPublicationDestination(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	for _, kind := range []string{"shared", "readonly", "directory"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "shared" && runtime.GOOS != "darwin" {
				t.Skip("shared publication requires Darwin access metadata")
			}
			dir := publicationFixture(t, "shared", nil)
			lock := filepath.Join(dir, "build.lock.json")
			switch kind {
			case "shared":
				if err := os.Chmod(lock, 0o620); err != nil {
					t.Fatal(err)
				}
			case "readonly":
				if err := os.Chmod(lock, 0o444); err != nil {
					t.Fatal(err)
				}
				f, err := os.OpenFile(lock, os.O_WRONLY, 0)
				if err == nil {
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					t.Skip("the effective user can write the mode 0444 lock")
				}
				if !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("write access probe: %v", err)
				}
			case "directory":
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(lock, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := observePublication(t, dir)
			r := Plan(dir, []string{"--write-lock"})
			after := observePublication(t, dir)
			if kind != "shared" {
				e, ok := r.Evidence.(result.PlanEvidence)
				if r.Outcome != "internal_failure" || len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != "TOOL.0011" ||
					!ok || e.Failure == nil || e.Failure.Stage != "write_lock" || !reflect.DeepEqual(before, after) {
					t.Fatalf("destination %s: result %+v, disk %+v -> %+v", kind, r, before, after)
				}
				return
			}
			if r.Outcome != "resolved" || !r.End.Complete || len(r.Diagnostics) != 0 || after.Shared ||
				after.Lock.Kind != "regular" || !reflect.DeepEqual(before.Inputs, after.Inputs) {
				t.Fatalf("shared publication: result %+v, disk %+v -> %+v", r, before, after)
			}
			info, err := os.Stat(lock)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o620 {
				t.Fatalf("replacement mode %v, want 0620", info.Mode().Perm())
			}
		})
	}
}

// J36: an ordinary write preserves the old inode's read restriction and
// succeeds even when its directory forbids deletion.
func TestLockPublicationOrdinaryACL(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("uses Darwin file ACLs")
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	for _, kind := range []string{"deny-read", "deny-delete"} {
		t.Run(kind, func(t *testing.T) {
			dir := publicationFixture(t, "separate", nil)
			lock := filepath.Join(dir, "build.lock.json")
			if kind == "deny-read" {
				setPublicationACL(t, lock, "everyone deny read")
				if _, err := os.ReadFile(lock); err == nil {
					t.Skip("the effective user can read despite the ACL")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("expected actual ACL read denial: %v", err)
				}
			} else {
				setPublicationACL(t, dir, "everyone deny delete_child")
				setPublicationACL(t, lock, "everyone deny delete")
				if err := os.Remove(lock); err == nil {
					t.Skip("the effective user can delete despite the ACLs")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatalf("expected actual ACL deletion denial: %v", err)
				}
			}
			old, err := os.Lstat(lock)
			if err != nil {
				t.Fatal(err)
			}
			names, err := filepath.Glob(filepath.Join(dir, "*"))
			if err != nil {
				t.Fatal(err)
			}
			r := Plan(dir, []string{"--write-lock"})
			if r.Outcome != "resolved" || !r.End.Complete || len(r.Diagnostics) != 0 {
				t.Errorf("publication outcome %s, diagnostics %+v", r.Outcome, r.Diagnostics)
			}
			current, err := os.Lstat(lock)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(old, current) || old.Mode() != current.Mode() || old.Size() == current.Size() {
				t.Errorf("expected the original entry to hold the candidate: %v -> %v", old, current)
			}
			after, err := filepath.Glob(filepath.Join(dir, "*"))
			if err != nil || !slices.Equal(names, after) {
				t.Errorf("entries changed: %v -> %v (%v)", names, after, err)
			}
			if kind == "deny-read" {
				if _, err := os.ReadFile(lock); !errors.Is(err, fs.ErrPermission) {
					t.Errorf("original read restriction was lost: %v", err)
				}
			}
		})
	}
}

func setPublicationACL(t *testing.T, path, entry string) {
	t.Helper()
	if output, err := exec.Command("/bin/chmod", "+a", entry, path).CombinedOutput(); err != nil {
		t.Fatalf("install ACL: %v: %s", err, output)
	}
	t.Cleanup(func() {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if output, err := exec.Command("/bin/chmod", "-N", path).CombinedOutput(); err != nil {
			t.Errorf("remove fixture ACL: %v: %s", err, output)
		}
	})
}
