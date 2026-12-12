package toolchain

import (
	"bytes"
	"encoding/json"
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
	"pert/internal/targetfile"
)

const pinTarget = "aarch64-apple-darwin"

type dependencyFixture struct {
	root *plan.Plan
	tc   *Toolchain
	dir  string
	deps map[string]ResolvedDependency
}

func newDependencyFixture(t *testing.T) dependencyFixture {
	t.Helper()
	tcRoot, dir, _ := fixture(t)
	tc, ds := Open(tcRoot)
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	desc, err := json.Marshal(targetfile.Default(pinTarget))
	if err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(tcRoot, "targets", pinTarget)
	write(t, filepath.Join(targetDir, "descriptor.json"), string(desc))
	write(t, filepath.Join(targetDir, "bindings.json"), pinBinding("platform_call"))
	rootPlan := `{"schema":"1.0","package":"app","targets":[{"id":"` + pinTarget +
		`"}],"toolchain":"milestone","bindings":["os/sys.bindings"],"dependencies":{"lib":{"path":"../lib"}}}`
	write(t, filepath.Join(dir, "build.plan.json"), rootPlan)
	p, ds := plan.Parse(&source.File{Path: "app/build.plan.json", Bytes: []byte(rootPlan)})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	write(t, filepath.Join(dir, p.Bindings[0]), pinBinding("app_call"))

	deps := make(map[string]ResolvedDependency)
	for _, entry := range []struct{ name, path, dependencies string }{
		{"lib", "../lib", `,"dependencies":{"leaf":{"path":"../app/vendor/leaf"}}`},
		{"leaf", "vendor/leaf", ""},
	} {
		text := `{"schema":"1.0","package":"` + entry.name + `","source_root":"code/src","targets":[{"id":"` + pinTarget +
			`"}],"toolchain":"milestone","bindings":["os/sys.bindings"]` + entry.dependencies + `}`
		pkgDir := filepath.Join(dir, entry.path)
		write(t, filepath.Join(pkgDir, "build.plan.json"), text)
		write(t, filepath.Join(pkgDir, "code/src/nested/a.pert"), "source "+entry.name)
		write(t, filepath.Join(pkgDir, "code/src/ignored.txt"), "untracked")
		write(t, filepath.Join(pkgDir, "outside.pert"), "outside source root")
		write(t, filepath.Join(pkgDir, "build.lock.json"), "dependency locks are ignored")
		write(t, filepath.Join(pkgDir, "os/sys.bindings"), pinBinding(entry.name+"_call"))
		dp, ds := plan.Parse(&source.File{Path: entry.name + "/build.plan.json", Bytes: []byte(text)})
		if len(ds) != 0 {
			t.Fatal(ds)
		}
		deps[entry.name] = ResolvedDependency{Plan: dp, Path: entry.path}
	}
	return dependencyFixture{root: p, tc: tc, dir: dir, deps: deps}
}

func pinBinding(symbol string) string {
	return `{"schema":"1.0","targets":{"` + pinTarget + `":[{"symbol":"` + symbol +
		`","calling_convention":"darwin-arm64","params":[],"result":"void"}]}}`
}

func (f dependencyFixture) lock(t *testing.T) ([]byte, *plan.Lock) {
	t.Helper()
	b, err := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps)
	if err != nil {
		t.Fatal(err)
	}
	lock, ds := plan.ParseLock(&source.File{Path: "app/build.lock.json", Bytes: b})
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	return b, lock
}

func (f dependencyFixture) verify(lock *plan.Lock) (TargetInputs, []diag.Occurrence) {
	return VerifyTargetWithDependencies(f.root, lock, f.tc, f.dir, f.deps)
}

func pinCodes(ds []diag.Occurrence) string {
	var codes []string
	for _, d := range ds {
		codes = append(codes, d.Code)
	}
	return strings.Join(codes, " ")
}

func TestDependencyPinsRoundtrip(t *testing.T) {
	f := newDependencyFixture(t)
	b, lock := f.lock(t)
	if len(lock.Dependencies) != 2 || len(lock.Bindings) != 3 {
		t.Fatalf("want two dependency and three binding pins, got %s", b)
	}
	for name, dep := range f.deps {
		content, err := os.ReadFile(filepath.Join(f.dir, dep.Path, "build.plan.json"))
		if err != nil {
			t.Fatal(err)
		}
		binding := name + "/os/sys.bindings"
		bindingDigest := plan.FileDigest([]byte(pinBinding(name + "_call")))
		want := plan.LockDependency{Path: dep.Path, Digest: plan.TreeDigest(map[string]string{
			name + "/build.plan.json":        plan.FileDigest(content),
			name + "/code/src/nested/a.pert": plan.FileDigest([]byte("source " + name)),
			binding:                          bindingDigest,
		})}
		if got := lock.Dependencies[name]; got != want {
			t.Errorf("%s pin = %+v, want %+v", name, got, want)
		}
		if got := lock.Bindings[binding]; got != bindingDigest {
			t.Errorf("%s binding digest = %q", binding, got)
		}
	}
	if lock.Bindings["app/os/sys.bindings"] != plan.FileDigest([]byte(pinBinding("app_call"))) {
		t.Error("root binding pin missing")
	}

	reordered := map[string]ResolvedDependency{"leaf": f.deps["leaf"], "lib": f.deps["lib"]}
	write(t, filepath.Join(f.dir, "vendor/leaf/code/src/ignored.txt"), "changed ignored bytes")
	again, err := WriteLockWithDependencies(f.root, f.tc, f.dir, reordered)
	if err != nil || !bytes.Equal(b, again) {
		t.Fatalf("nondeterministic lock or non-source bytes affected it: %v\n%s", err, again)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "build.lock.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("writer published a root lock: %v", err)
	}
	if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
		t.Fatalf("shape: %v", ds)
	}
	in, ds := f.verify(lock)
	if len(ds) != 0 || in.BindingError != nil || in.Descriptor.ID != pinTarget || len(in.Signatures) != 4 {
		t.Fatalf("verify: %+v, %v", in, ds)
	}
	for _, symbol := range []string{"platform_call", "app_call", "lib_call", "leaf_call"} {
		if in.Signatures[symbol].Symbol != symbol {
			t.Errorf("missing decoded signature %q", symbol)
		}
	}
}

func TestDependencyPinsRootOnlyCompatibility(t *testing.T) {
	f := newDependencyFixture(t)
	f.root.Dependencies = nil
	f.deps = nil
	modern, lock := f.lock(t)
	legacyPlan := *f.root
	legacyPlan.Bindings = []string{"app/os/sys.bindings"}
	legacy, err := WriteLock(&legacyPlan, f.tc, f.dir)
	if err != nil || !bytes.Equal(legacy, modern) {
		t.Fatalf("root-only lock changed: %v\n%s", err, modern)
	}
	path := filepath.Join(f.dir, f.root.Bindings[0])
	write(t, path, "changed root binding")
	_, oldFindings := VerifyTarget(&legacyPlan, lock, f.tc, f.dir)
	_, newFindings := f.verify(lock)
	if pinCodes(oldFindings) != "PLAN.0021" || !reflect.DeepEqual(oldFindings, newFindings) {
		t.Fatalf("root-only verification changed: old %v, new %v", oldFindings, newFindings)
	}
}

func TestDependencyPinsTargetBindingEvidence(t *testing.T) {
	f := newDependencyFixture(t)
	const linux = "x86_64-unknown-linux-gnu"
	f.root.Targets = append(f.root.Targets, plan.Target{ID: linux})
	descriptor, err := json.Marshal(targetfile.Default(linux))
	if err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(f.tc.Root, "targets", linux)
	write(t, filepath.Join(targetDir, "descriptor.json"), string(descriptor))
	write(t, filepath.Join(targetDir, "bindings.json"), `{"schema":"1.0","targets":{"`+linux+`":[]}}`)
	binding := strings.Replace(pinBinding("leaf_call"), "darwin-arm64", "bad-convention", 1)
	binding = strings.Replace(binding, pinTarget, linux, 1)
	write(t, filepath.Join(f.dir, "vendor/leaf/os/sys.bindings"), binding)

	_, lock := f.lock(t)
	if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
		t.Fatal(ds)
	}
	root := *f.root
	root.Targets = []plan.Target{{ID: pinTarget}}
	if in, ds := VerifyTargetWithDependencies(&root, lock, f.tc, f.dir, f.deps); len(ds) != 0 || in.BindingError != nil {
		t.Fatalf("unaffected target: %v, %v", ds, in.BindingError)
	}
	root.Targets = []plan.Target{{ID: linux}}
	in, ds := VerifyTargetWithDependencies(&root, lock, f.tc, f.dir, f.deps)
	if len(ds) != 0 || in.BindingError == nil || !strings.Contains(in.BindingError.Error(), "leaf/os/sys.bindings") {
		t.Fatalf("affected target: %v, %v", ds, in.BindingError)
	}
}

func TestDependencyPinsShape(t *testing.T) {
	for _, change := range []struct {
		name   string
		mutate func(*plan.Lock)
	}{
		{"missing transitive dependency", func(l *plan.Lock) { delete(l.Dependencies, "leaf") }},
		{"extra dependency", func(l *plan.Lock) { l.Dependencies["extra"] = l.Dependencies["leaf"] }},
		{"wrong path", func(l *plan.Lock) {
			dep := l.Dependencies["leaf"]
			dep.Path = "../wrong"
			l.Dependencies["leaf"] = dep
		}},
		{"missing dependency binding", func(l *plan.Lock) { delete(l.Bindings, "leaf/os/sys.bindings") }},
		{"extra dependency binding", func(l *plan.Lock) {
			l.Bindings["leaf/extra"] = l.Bindings["leaf/os/sys.bindings"]
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := newDependencyFixture(t)
			_, lock := f.lock(t)
			change.mutate(lock)
			// Parse the changed lock again so the J16 check has the corresponding spans.
			raw, err := json.Marshal(map[string]any{
				"schema": lock.Schema,
				"toolchains": map[string]any{f.root.Toolchain: map[string]any{
					"version":    lock.Toolchains[f.root.Toolchain].Version,
					"components": lock.Toolchains[f.root.Toolchain].Components,
				}},
				"targets": map[string]any{pinTarget: map[string]string{"descriptor": lock.Targets[pinTarget]}},
				"dependencies": func() map[string]map[string]string {
					deps := make(map[string]map[string]string)
					for name, pin := range lock.Dependencies {
						deps[name] = map[string]string{"path": pin.Path, "digest": pin.Digest}
					}
					return deps
				}(),
				"bindings": lock.Bindings,
			})
			if err != nil {
				t.Fatal(err)
			}
			lock, ds := plan.ParseLock(&source.File{Path: "app/build.lock.json", Bytes: raw})
			if len(ds) != 0 {
				t.Fatal(ds)
			}
			// A simultaneous absent input must not turn a shape error into a missing pin.
			if err := os.Remove(filepath.Join(f.dir, "vendor/leaf/build.plan.json")); err != nil {
				t.Fatal(err)
			}
			ds = CheckLockWithDependencies(f.root, lock, f.deps)
			if pinCodes(ds) != "PLAN.0018" {
				t.Fatalf("shape: %v", ds)
			}
			if _, ok := ds[0].Span.(diag.Span); !ok {
				t.Fatalf("expected a lock span, got %#v", ds[0].Span)
			}
		})
	}
}

func TestDependencyPinsChangedAndRepin(t *testing.T) {
	for _, change := range []struct {
		name, path, content, codes string
		remove                     bool
	}{
		{"changed source", "code/src/nested/a.pert", "new source", "PLAN.0021", false},
		{"removed source", "code/src/nested/a.pert", "", "PLAN.0021", true},
		{"added source", "code/src/new.pert", "new source", "PLAN.0021", false},
		{"changed plan bytes", "build.plan.json", "", "PLAN.0021", false},
		{"changed binding", "os/sys.bindings", pinBinding("new_call"), "PLAN.0021 PLAN.0021", false},
	} {
		t.Run(change.name, func(t *testing.T) {
			f := newDependencyFixture(t)
			before, lock := f.lock(t)
			path := filepath.Join(f.dir, "vendor/leaf", change.path)
			switch {
			case change.remove:
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case change.path == "build.plan.json":
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				write(t, path, string(b)+"\n")
			default:
				write(t, path, change.content)
			}
			if ds := CheckLockWithDependencies(f.root, lock, f.deps); len(ds) != 0 {
				t.Fatalf("a content edit changes shape: %v", ds)
			}
			if _, ds := f.verify(lock); pinCodes(ds) != change.codes {
				t.Fatalf("old lock: %v", ds)
			}
			after, fresh := f.lock(t)
			if bytes.Equal(before, after) || fresh.Dependencies["lib"] != lock.Dependencies["lib"] {
				t.Fatal("repin should change the leaf and preserve the direct dependency pin")
			}
			if in, ds := f.verify(fresh); len(ds) != 0 || in.BindingError != nil {
				t.Fatalf("repinned: %v, %v", ds, in.BindingError)
			}
		})
	}
}

func TestDependencyPinsInvalidInputs(t *testing.T) {
	for _, broken := range []struct{ name, path, kind string }{
		{"missing dependency directory", "vendor/leaf", "absent"},
		{"wrong spelling of dependency directory", "vendor/leaf", "case"},
		{"symlinked dependency directory", "vendor/leaf", "link"},
		{"wrong kind of dependency directory", "vendor/leaf", "file"},
		{"missing plan", "vendor/leaf/build.plan.json", "absent"},
		{"wrong spelling of plan", "vendor/leaf/build.plan.json", "case"},
		{"symlinked plan", "vendor/leaf/build.plan.json", "link"},
		{"wrong kind of plan", "vendor/leaf/build.plan.json", "dir"},
		{"missing source root", "vendor/leaf/code/src", "absent"},
		{"wrong spelling of source root", "vendor/leaf/code/src", "case"},
		{"wrong kind of source root", "vendor/leaf/code/src", "file"},
		{"symlinked source root", "vendor/leaf/code/src", "link"},
		{"missing binding", "vendor/leaf/os/sys.bindings", "absent"},
		{"wrong kind of binding", "vendor/leaf/os/sys.bindings", "dir"},
		{"symlinked binding ancestor", "vendor/leaf/os", "link"},
		{"wrong spelling of binding", "vendor/leaf/os/sys.bindings", "case"},
		{"dotdot inside dependency path", "", "dep-dotdot"},
		{"dotdot inside binding path", "", "binding-dotdot"},
	} {
		t.Run(broken.name, func(t *testing.T) {
			f := newDependencyFixture(t)
			_, lock := f.lock(t)
			path := filepath.Join(f.dir, broken.path)
			wantCode, wantErr := "PLAN.0008", inputfs.ErrPath
			switch broken.kind {
			case "absent":
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
				wantCode, wantErr = "PLAN.0020", fs.ErrNotExist
			case "case", "link":
				moved := path + ".moved"
				if err := os.Rename(path, moved); err != nil {
					t.Fatal(err)
				}
				if broken.kind == "case" {
					if err := os.Rename(moved, filepath.Join(filepath.Dir(path), strings.ToUpper(filepath.Base(path)))); err != nil {
						t.Fatal(err)
					}
					wantCode, wantErr = "PLAN.0020", fs.ErrNotExist
				} else if err := os.Symlink(moved, path); err != nil {
					t.Fatal(err)
				}
			case "dep-dotdot":
				dep := f.deps["leaf"]
				dep.Path = "vendor/../vendor/leaf"
				f.deps["leaf"] = dep
			case "binding-dotdot":
				f.deps["leaf"].Plan.Bindings = []string{"os/../os/sys.bindings"}
			default:
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
				if broken.kind == "file" {
					write(t, path, "wrong kind")
				} else if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if b, err := WriteLockWithDependencies(f.root, f.tc, f.dir, f.deps); b != nil || !errors.Is(err, wantErr) {
				t.Errorf("write: %q, %v, want %v", b, err, wantErr)
			}
			if broken.kind == "dep-dotdot" || broken.kind == "binding-dotdot" {
				// These malformed resolved arguments cannot have a parsed matching lock.
				return
			}
			_, ds := f.verify(lock)
			if pinCodes(ds) != wantCode || ds[0].Span != (diag.Unavailable{Reason: "missing_prerequisite"}) {
				t.Errorf("verify: %v, want %s/missing_prerequisite", ds, wantCode)
			} else if strings.Contains(ds[0].Msg, f.dir) {
				t.Errorf("local absolute path in pin diagnostic: %s", ds[0].Msg)
			}
		})
	}
}
