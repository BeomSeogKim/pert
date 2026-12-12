package toolchain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"pert/internal/inputfs"
	"pert/internal/plan"
)

// J36, J38, D6: each disjoint acquisition retains its own request and cause.
func rootCreationMatch(errs []error, want map[string]error) error {
	if len(errs) != len(want) {
		return fmt.Errorf("got %d errors, want %d", len(errs), len(want))
	}
	remaining := make(map[string]error, len(want))
	for p, e := range want {
		remaining[p] = e
	}
	for _, err := range errs {
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			return fmt.Errorf("no PathError: %v", err)
		}
		cause, ok := remaining[pe.Path]
		if !ok || !errors.Is(pe, cause) {
			return fmt.Errorf("unexpected request or cause: %v", err)
		}
		delete(remaining, pe.Path)
	}
	if len(remaining) != 0 {
		return fmt.Errorf("unconsumed requests: %v", remaining)
	}
	return nil
}

func TestRootCreationWriter(t *testing.T) {
	tc, ds := Open(filepath.Join("..", "driver", "testdata", "milestone", "toolchain"))
	if tc == nil || len(ds) != 0 {
		t.Fatalf("toolchain: %v", ds)
	}
	cases := []struct{ name, a, b string }{
		{"clean", "ok", "ok"}, {"single-absent-a", "absent", "ok"}, {"single-absent-b", "ok", "absent"},
		{"single-kind-a", "kind", "ok"}, {"single-kind-b", "ok", "kind"},
		{"both-absent", "absent", "absent"}, {"both-kind", "kind", "kind"},
		{"mixed-a", "absent", "kind"}, {"mixed-b", "kind", "absent"},
	}
	for _, c := range cases {
		for _, reverse := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reverse=%t", c.name, reverse), func(t *testing.T) {
				dir := t.TempDir()
				if err := os.Mkdir(filepath.Join(dir, "include"), 0755); err != nil {
					t.Fatal(err)
				}
				names := []string{"a.json", "b.json"}
				states := []string{c.a, c.b}
				want := map[string]error{}
				for i, name := range names {
					path := filepath.Join("include", name)
					full := filepath.Join(dir, path)
					switch states[i] {
					case "ok":
						if err := os.WriteFile(full, []byte("contents-"+name), 0644); err != nil {
							t.Fatal(err)
						}
					case "kind":
						if err := os.Mkdir(full, 0755); err != nil {
							t.Fatal(err)
						}
						want[path] = inputfs.ErrPath
					case "absent":
						want[path] = fs.ErrNotExist
					}
				}
				bindings := []string{"app/include/a.json", "app/include/b.json"}
				if reverse {
					bindings[0], bindings[1] = bindings[1], bindings[0]
				}
				p := &plan.Plan{Package: "app", Toolchain: "milestone", Targets: []plan.Target{{ID: "aarch64-apple-darwin"}}, Bindings: bindings}
				b, errs := WriteRootLock(p, tc, dir)
				if err := rootCreationMatch(errs, want); err != nil {
					t.Fatal(err)
				}
				if len(want) != 0 {
					if b != nil {
						t.Fatalf("failure returned candidate: %s", b)
					}
					return
				}
				var lock struct {
					Bindings map[string]string `json:"bindings"`
				}
				if err := json.Unmarshal(b, &lock); err != nil {
					t.Fatal(err)
				}
				if len(lock.Bindings) != 2 {
					t.Fatalf("bindings: %v", lock.Bindings)
				}
				for _, name := range names {
					key := "app/include/" + name
					wantDigest := plan.FileDigest([]byte("contents-" + name))
					if lock.Bindings[key] != wantDigest {
						t.Errorf("%s: %s want %s", key, lock.Bindings[key], wantDigest)
					}
				}
			})
		}
	}
}

// J36: a subsequent clean acquisition hashes restored bytes.
func TestRootCreationWriterRestored(t *testing.T) {
	tc, ds := Open(filepath.Join("..", "driver", "testdata", "milestone", "toolchain"))
	if tc == nil || len(ds) != 0 {
		t.Fatalf("toolchain: %v", ds)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "include"), 0755); err != nil {
		t.Fatal(err)
	}
	p := &plan.Plan{Package: "app", Toolchain: "milestone", Targets: []plan.Target{{ID: "aarch64-apple-darwin"}}, Bindings: []string{"app/include/a.json", "app/include/b.json"}}
	b, errs := WriteRootLock(p, tc, dir)
	if b != nil {
		t.Fatalf("failure returned candidate: %s", b)
	}
	if err := rootCreationMatch(errs, map[string]error{"include/a.json": fs.ErrNotExist, "include/b.json": fs.ErrNotExist}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(dir, "include", name), []byte("restored-"+name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	b, errs = WriteRootLock(p, tc, dir)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	var lock struct {
		Bindings map[string]string `json:"bindings"`
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		t.Fatal(err)
	}
	if len(lock.Bindings) != 2 {
		t.Fatal(lock.Bindings)
	}
	for _, name := range []string{"a.json", "b.json"} {
		key := "app/include/" + name
		if lock.Bindings[key] != plan.FileDigest([]byte("restored-"+name)) {
			t.Errorf("wrong digest for %s", key)
		}
	}
}
