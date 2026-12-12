// Package toolchain opens a local toolchain directory, computes the tree
// digests of its components and target descriptors, verifies a lock
// against them and writes a new lock (J17-J20, J36, J37).
package toolchain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/inputfs"
	"pert/internal/plan"
)

// Toolchain is an opened local toolchain (J37).
type Toolchain struct {
	Root       string
	Components map[string]string // component name -> directory relative to Root
}

// reason is the result-schema reason of a pinned input that is absent or
// malformed (V4, J17, J37).
const reason = "missing_prerequisite"

func occ(code, msg string) diag.Occurrence {
	return diag.Occurrence{Code: code, Sev: diag.Error, Span: diag.Unavailable{Reason: reason}, Msg: msg}
}

// Root returns the directory of the locally selected toolchain named
// name: $PERT_TOOLCHAIN_ROOT when set, else $HOME/.pert/toolchains/<name>.
func Root(name string) string {
	if r := os.Getenv("PERT_TOOLCHAIN_ROOT"); r != "" {
		return r
	}
	return filepath.Join(os.Getenv("HOME"), ".pert", "toolchains", name)
}

// Open reads Root/components.json (J37). A missing file is PLAN.0020; a
// malformed one is PLAN.0025; one without "compiler" is PLAN.0019.
func Open(root string) (*Toolchain, []diag.Occurrence) {
	path := filepath.Join(root, "components.json")
	b, err := os.ReadFile(path)
	if err != nil {
		code := "PLAN.0020"
		if !errors.Is(err, fs.ErrNotExist) {
			code = "PLAN.0019"
		}
		return nil, []diag.Occurrence{occ(code, "cannot read the toolchain manifest components.json: "+err.Error())}
	}
	comps, err := decodeComponents(b)
	if err != nil {
		return nil, []diag.Occurrence{occ("PLAN.0025", "components.json is malformed: "+err.Error())}
	}
	if _, ok := comps["compiler"]; !ok {
		return nil, []diag.Occurrence{occ("PLAN.0019", "components.json names no component \"compiler\" (J37)")}
	}
	return &Toolchain{Root: root, Components: comps}, nil
}

// decodeComponents reads the UTF-8 JSON object of J37: unique component
// names, each a lock component name, each with a path-form string value.
func decodeComponents(b []byte) (map[string]string, error) {
	if bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")) {
		return nil, errors.New("it starts with a byte-order mark")
	}
	if !utf8.Valid(b) {
		return nil, errors.New("it is not UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("it is not a JSON object")
	}
	out := map[string]string{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name := kt.(string)
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("the key %q is repeated", name)
		}
		if !isName(name) {
			return nil, fmt.Errorf("%q is not a component name", name)
		}
		dir, ok := v.(string)
		if !ok || !isPath(dir) {
			return nil, fmt.Errorf("the value of %q is not a directory path", name)
		}
		out[name] = dir
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("there is data after the object")
	}
	return out, nil
}

// isName is the form of a name in the lock schema.
func isName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// isPath is the chapter 11 path form: "/"-separated, no empty, "." or ".."
// component and no control character.
func isPath(s string) bool {
	for _, c := range strings.Split(s, "/") {
		if c == "" || c == "." || c == ".." {
			return false
		}
		for _, r := range c {
			if r < 0x20 || (r >= 0x7F && r <= 0x9F) {
				return false
			}
		}
	}
	return true
}

// ComponentDigest is the J20 tree digest of one component's directory;
// DescriptorDigest that of Root/targets/<target>/ (J19, G12). PATH in the
// J20 lines is the "/"-separated path relative to that directory.
func (t *Toolchain) ComponentDigest(name string) (string, error) {
	dir, ok := t.Components[name]
	if !ok {
		return "", fmt.Errorf("the toolchain has no component %q", name)
	}
	return t.treeDigest(dir)
}

// ReadComponentFile returns a component file and the J20 digest of the
// tree as read, so a caller can check the file against a pin (J17).
// A component tree may omit path.
func (t *Toolchain) ReadComponentFile(name, path string) ([]byte, string, error) {
	dir, ok := t.Components[name]
	if !ok {
		return nil, "", fmt.Errorf("the toolchain has no component %q", name)
	}
	files := map[string][]byte{path: nil}
	digest, err := t.readTree(dir, files)
	if err != nil {
		return nil, "", err
	}
	return files[path], digest, nil
}

func (t *Toolchain) DescriptorDigest(target string) (string, error) {
	if target == "" || strings.Contains(target, "/") || target == "." || target == ".." {
		return "", fmt.Errorf("%q is not a target ID", target)
	}
	return t.treeDigest("targets/" + target)
}

// treeDigest digests the tree at rel (a "/" path below the toolchain
// root). No component of rel below the root and no entry of the tree may be
// a symbolic link.
func (t *Toolchain) treeDigest(rel string) (string, error) {
	return t.readTree(rel, nil)
}

func (t *Toolchain) readTree(rel string, keep map[string][]byte) (string, error) {
	dir := t.Root
	for _, c := range strings.Split(rel, "/") {
		dir = filepath.Join(dir, c)
		fi, err := os.Lstat(dir)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a symbolic link", dir)
		}
	}
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link", p)
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a regular file", p)
		}
		r, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		r = filepath.ToSlash(r)
		if !utf8.ValidString(r) || !isPath(r) {
			return fmt.Errorf("the file name %q cannot be a J20 path", r)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[r] = plan.FileDigest(b)
		if _, ok := keep[r]; ok {
			keep[r] = b
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return plan.TreeDigest(files), nil
}

func bindingDigest(p *plan.Plan, fsys fs.FS, logical string) (string, error) {
	data, err := readBinding(p, fsys, logical)
	if err != nil {
		return "", err
	}
	return plan.FileDigest(data), nil
}

// J3, G25, J38: the binding's logical path has the package prefix, followed by
// a regular file path spelled exactly as it appears under the package root.
func readBinding(p *plan.Plan, fsys fs.FS, logical string) ([]byte, error) {
	rest, ok := strings.CutPrefix(logical, p.Package+"/")
	if !ok || !isPath(rest) {
		return nil, fmt.Errorf("%q is not a logical path of package %q: %w", logical, p.Package, inputfs.ErrPath)
	}
	return fs.ReadFile(fsys, rest)
}

// Verify recomputes every pinned digest of lock against tc and the
// package directory pkgDir (J17): the component names must equal the
// lock's (J18, J37: PLAN.0019), each component and descriptor digest must
// match (PLAN.0021) and exist (PLAN.0020), and each binding file's
// FileDigest must match its lock entry (PLAN.0021, absent PLAN.0020, a
// path that leaves the package or names no regular file PLAN.0008).
// Dependencies are not supported yet: a lock with dependencies is
// PLAN.0019 with a message saying so.
func Verify(p *plan.Plan, lock *plan.Lock, tc *Toolchain, pkgDir string) []diag.Occurrence {
	return verify(p, lock, tc, pkgDir, nil, nil, nil).occurrences
}

func verify(p *plan.Plan, lock *plan.Lock, tc *Toolchain, pkgDir string, deps map[string]ResolvedDependency, targetFiles, bindingFiles map[string][]byte) dependencyPinResult {
	var result dependencyPinResult
	add := func(code, msg string) { result.occurrences = append(result.occurrences, occ(code, msg)) }

	// compare reports an absent input (PLAN.0020), an input that cannot be
	// digested (PLAN.0020, the digest is not recomputable) or a digest that
	// differs from its lock entry (PLAN.0021).
	compare := func(what, locked string, got func() (string, error)) {
		d, err := got()
		switch {
		case err != nil:
			add("PLAN.0020", what+" cannot be digested: "+err.Error()+" (J17)")
		case d != locked:
			add("PLAN.0021", what+" has digest "+d+", the lock pins "+locked+" (J17)")
		}
	}

	if deps == nil && len(lock.Dependencies) > 0 {
		add("PLAN.0019", "the lock has dependencies; dependencies are not supported yet (J19)")
	}

	if lt, ok := lock.Toolchains[p.Toolchain]; !ok {
		add("PLAN.0018", "the lock has no toolchain entry "+quote(p.Toolchain)+" (J16)")
	} else {
		for _, name := range sortedKeys(tc.Components) {
			if _, ok := lt.Components[name]; !ok {
				add("PLAN.0019", "the installed toolchain has the component "+quote(name)+" that the lock does not pin (J18, J37)")
			}
		}
		for _, name := range sortedKeys(lt.Components) {
			if _, ok := tc.Components[name]; !ok {
				add("PLAN.0019", "the lock pins the component "+quote(name)+" that the installed toolchain lacks (J18, J37)")
				continue
			}
			compare("the component "+quote(name), lt.Components[name], func() (string, error) { return tc.ComponentDigest(name) })
		}
	}

	for _, t := range p.Targets {
		lt, ok := lock.Targets[t.ID]
		if !ok {
			add("PLAN.0018", "the lock has no target entry "+quote(t.ID)+" (J16)")
			continue
		}
		compare("the descriptor of "+quote(t.ID), lt, func() (string, error) {
			if targetFiles == nil {
				return tc.DescriptorDigest(t.ID)
			}
			return tc.readTree("targets/"+t.ID, targetFiles)
		})
	}

	bindings := append([]string(nil), p.Bindings...)
	sort.Strings(bindings)
	fsys := inputfs.Dir(pkgDir)
	for _, path := range bindings {
		lb, ok := lock.Bindings[path]
		if !ok {
			add("PLAN.0018", "the lock has no binding entry "+quote(path)+" (J16)")
			continue
		}
		data, err := readBinding(p, fsys, path)
		if errors.Is(err, inputfs.ErrPath) {
			add("PLAN.0008", "the binding file "+quote(path)+" "+err.Error()+" (J3, G25)")
			continue
		}
		compare("the binding file "+quote(path), lb, func() (string, error) {
			if err != nil {
				return "", err
			}
			if bindingFiles != nil {
				bindingFiles[path] = data
			}
			return plan.FileDigest(data), nil
		})
	}
	result.verifyDependencyPins(lock, pkgDir, deps, bindingFiles)
	return result
}

func quote(s string) string { return fmt.Sprintf("%q", s) }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WriteLock returns the bytes of a new build.lock.json for p (J36): the
// plan's toolchain with its component digests and a "version" read from
// Root/VERSION (trimmed; "0" when absent), one descriptor per declared
// target, the bindings' file digests, no dependencies.
func WriteLock(p *plan.Plan, tc *Toolchain, pkgDir string) ([]byte, error) {
	return writeLock(p, tc, pkgDir, nil)
}

// WriteRootLock builds the same root-only lock as WriteLock, retaining each
// binding acquisition error separately (D6, J36, J38). As in WriteLock, p uses
// logical binding paths. A failure returns no candidate.
func WriteRootLock(p *plan.Plan, tc *Toolchain, pkgDir string) ([]byte, []error) {
	return buildLock(p, tc, pkgDir, nil, true)
}

func writeLock(p *plan.Plan, tc *Toolchain, pkgDir string, deps map[string]ResolvedDependency) ([]byte, error) {
	b, failures := buildLock(p, tc, pkgDir, deps, false)
	if len(failures) != 0 {
		return nil, failures[0]
	}
	return b, nil
}

func buildLock(p *plan.Plan, tc *Toolchain, pkgDir string, deps map[string]ResolvedDependency, collectBindingErrors bool) ([]byte, []error) {
	version := "0"
	if b, err := os.ReadFile(filepath.Join(tc.Root, "VERSION")); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			version = v
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, []error{err}
	}

	comps := map[string]string{}
	for _, name := range sortedKeys(tc.Components) {
		d, err := tc.ComponentDigest(name)
		if err != nil {
			return nil, []error{fmt.Errorf("component %q: %w", name, err)}
		}
		comps[name] = d
	}
	targets := map[string]string{}
	for _, t := range p.Targets {
		d, err := tc.DescriptorDigest(t.ID)
		if err != nil {
			return nil, []error{fmt.Errorf("descriptor of %q: %w", t.ID, err)}
		}
		targets[t.ID] = d
	}
	bindings := map[string]string{}
	fsys := inputfs.Dir(pkgDir)
	var failures []error
	for _, path := range p.Bindings {
		d, err := bindingDigest(p, fsys, path)
		if err != nil {
			failures = append(failures, fmt.Errorf("binding %q: %w", path, err))
			if !collectBindingErrors {
				break
			}
			continue
		}
		bindings[path] = d
	}
	if len(failures) != 0 {
		return nil, failures
	}
	dependencies := make(map[string]plan.LockDependency, len(deps))
	for _, name := range sortedKeys(deps) {
		dep := deps[name]
		digest, files, err := dependencyDigests(pkgDir, dep, nil)
		if err != nil {
			return nil, []error{fmt.Errorf("dependency %q: %w", name, err)}
		}
		dependencies[name] = plan.LockDependency{Path: dep.Path, Digest: digest}
		for path, digest := range files {
			bindings[path] = digest
		}
	}

	var w bytes.Buffer
	str := func(s string) string {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.Encode(s)
		return strings.TrimSuffix(b.String(), "\n")
	}
	// object writes sorted keys with entries at depth; val renders a value
	// for the given key.
	object := func(keys []string, depth int, val func(string) string) {
		if len(keys) == 0 {
			w.WriteString("{}")
			return
		}
		in := strings.Repeat("  ", depth+1)
		w.WriteString("{\n")
		for i, k := range keys {
			if i > 0 {
				w.WriteString(",\n")
			}
			w.WriteString(in + str(k) + ": " + val(k))
		}
		w.WriteString("\n" + strings.Repeat("  ", depth) + "}")
	}
	w.WriteString("{\n  \"schema\": \"1.0\",\n  \"toolchains\": {\n")
	w.WriteString("    " + str(p.Toolchain) + ": {\n")
	w.WriteString("      \"version\": " + str(version) + ",\n")
	w.WriteString("      \"components\": ")
	object(sortedKeys(comps), 3, func(name string) string { return str(comps[name]) })
	w.WriteString("\n    }\n  },\n  \"targets\": ")
	object(sortedKeys(targets), 1, func(id string) string {
		return "{\n      \"descriptor\": " + str(targets[id]) + "\n    }"
	})
	w.WriteString(",\n  \"dependencies\": ")
	object(sortedKeys(dependencies), 1, func(name string) string {
		dep := dependencies[name]
		return "{\n      \"path\": " + str(dep.Path) + ",\n      \"digest\": " + str(dep.Digest) + "\n    }"
	})
	w.WriteString(",\n  \"bindings\": ")
	object(sortedKeys(bindings), 1, func(path string) string { return str(bindings[path]) })
	w.WriteString("\n}\n")
	return w.Bytes(), nil
}
