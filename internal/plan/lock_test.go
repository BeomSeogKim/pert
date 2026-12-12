package plan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

const minLock = `{"schema":"1.0","toolchains":{"m":{"version":"x","components":{}}},"targets":{}}`

func TestParseLockForms(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"null value", strings.Replace(minLock, `"version":"x"`, `"version":null`, 1), "PLAN.0005"},
		{"version not text", strings.Replace(minLock, `"version":"x"`, `"version":1`, 1), "PLAN.0005"},
		{"bad toolchain name", strings.Replace(minLock, `"m":`, `"M":`, 1), "PLAN.0005"},
		{"bad component name", strings.Replace(minLock, `"components":{}`, `"components":{"1c":"`+dA+`"}`, 1), "PLAN.0005"},
		{"bad component digest", strings.Replace(minLock, `"components":{}`, `"components":{"c":"x"}`, 1), "PLAN.0005"},
		{"missing version", strings.Replace(minLock, `"version":"x",`, ``, 1), "PLAN.0004"},
		{"missing descriptor", strings.Replace(minLock, `"targets":{}`, `"targets":{"aarch64-apple-darwin":{}}`, 1), "PLAN.0004"},
		{"key outside schema", strings.Replace(minLock, `"components"`, `"extra":"x","components"`, 1), "PLAN.0003"},
		{"section not object", strings.Replace(minLock, `"targets":{}`, `"targets":[]`, 1), "PLAN.0005"},
		{"binding path", strings.Replace(minLock, `"targets":{}`, `"targets":{},"bindings":{"../x":"`+dA+`"}`, 1), "PLAN.0008"},
		{"dependency path", strings.Replace(minLock, `"targets":{}`, `"targets":{},"dependencies":{"d":{"path":"a//b","digest":"`+dA+`"}}`, 1), "PLAN.0008"},
		{"repeated key", strings.Replace(minLock, `"targets":{}`, `"targets":{},"targets":{}`, 1), "PLAN.0002"},
		{"schema 1.1", strings.Replace(minLock, `"1.0"`, `"1.1"`, 1), "PLAN.0006"},
		{"schema 2.0 hides the rest", strings.Replace(minLock, `"1.0"`, `"2.0"`, 1), "PLAN.0006"},
		{"not JSON", `{`, "PLAN.0001"},
		{"not UTF-8", "{\"schema\":\"1.0\",\"x\":\"\xff\"}", "PLAN.0001"},
	}
	for _, c := range cases {
		if _, got := lockOf(c.src); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if l, _ := lockOf(`{"schema":"2.0","toolchains":{},"targets":{}}`); l != nil {
		t.Errorf("unsupported schema returned a lock")
	}
	if l, c := lockOf(`{"schema":"1.0","targets":{}}`); l == nil || c != "PLAN.0004" {
		t.Errorf("a missing key leaves the lock readable: %v %q", l, c)
	}
}

func TestParseLockOrder(t *testing.T) {
	src := `{"schema":"1.0","toolchains":{"m":{}},"targets":{"aarch64-apple-darwin":{"descriptor":"y"}},"extra":1,"extra":2}`
	_, ds := ParseLock(&source.File{Path: "build.lock.json", Bytes: []byte(src)})
	last := -1
	for _, d := range ds {
		s := d.Span.(diag.Span).Start
		if s < last {
			t.Errorf("diagnostics out of order: %v", ds)
		}
		last = s
	}
	if len(ds) < 5 {
		t.Errorf("expected several diagnostics, got %v", ds)
	}
}

func TestCheckLockSections(t *testing.T) {
	p := &Plan{Toolchain: "m", Targets: []Target{{ID: "aarch64-apple-darwin"}, {ID: "aarch64-apple-darwin"}}}
	// The sections dependencies and bindings are absent: each missing entry
	// is reported at the whole object, in name order.
	l, c := lockOf(`{"schema":"1.0","toolchains":{"m":{"version":"","components":{"compiler":"` + dA + `"}}},` +
		`"targets":{"aarch64-apple-darwin":{"descriptor":"` + dA + `"}}}`)
	if c != "" {
		t.Fatal(c)
	}
	ds := CheckLock(p, l, map[string]string{"b": "../b", "a": "../a"}, []string{"x/y", "p/q"})
	var msgs []string
	for _, d := range ds {
		if d.Code != "PLAN.0018" {
			t.Errorf("code %s", d.Code)
		}
		sp := d.Span.(diag.Span)
		if sp.Start != 0 || sp.End != len(l.f.Bytes) {
			t.Errorf("span %d-%d is not the whole lock", sp.Start, sp.End)
		}
		msgs = append(msgs, d.Msg)
	}
	if len(ds) != 4 || !strings.Contains(msgs[0], `"a"`) || !strings.Contains(msgs[1], `"b"`) ||
		!strings.Contains(msgs[2], `"p/q"`) || !strings.Contains(msgs[3], `"x/y"`) {
		t.Errorf("messages: %q", msgs)
	}
	if CheckLock(p, nil, nil, nil) != nil {
		t.Errorf("nil lock")
	}
}

func TestCheckLockNoToolchainEntry(t *testing.T) {
	l, _ := lockOf(`{"schema":"1.0","toolchains":{},"targets":{}}`)
	ds := CheckLock(&Plan{Toolchain: "m"}, l, nil, nil)
	if len(ds) != 1 {
		t.Fatalf("got %v", ds)
	}
	sp := ds[0].Span.(diag.Span)
	if got := string(l.f.Bytes[sp.Start:sp.End]); got != "{}" || ds[0].Code != "PLAN.0018" {
		t.Errorf("span text %q", got)
	}
}

func TestTreeDigestLines(t *testing.T) {
	x, y := FileDigest([]byte("x")), FileDigest([]byte("y"))
	got := TreeDigest(map[string]string{"a": y, "b": x})
	// The lines, not the paths, are sorted: the line with the lower digest
	// comes first whatever its path.
	first, second := "file "+x+" b\n", "file "+y+" a\n"
	if y < x {
		first, second = second, first
	}
	if want := FileDigest([]byte(first + second)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestLockOperationForms(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{"single", "PLAN.0008"},
		{"invalid-prefix/file", "PLAN.0008"},
		{"dep/", "PLAN.0008"},
		{"dep/../file", "PLAN.0008"},
		{"dep/include/file", ""},
		{"target/include/file", ""}, // J47 is a supplier rule, separate from G25.
	} {
		t.Run(tc.key, func(t *testing.T) {
			src := evidenceLockHeader + `,"bindings":{"` + tc.key + `":"` + dA + `"}}`
			l, ds := ParseLockForOperation(&source.File{Bytes: []byte(src)})
			if got := codes(ds); got != tc.want {
				t.Errorf("diagnostics = %v, want %s", ds, tc.want)
			} else if got != "" && lockSpans(l, ds) != `"`+tc.key+`"` {
				t.Errorf("binding form span = %s", lockSpans(l, ds))
			}
		})
	}
}

func operationLockOf(s string) (*Lock, string) {
	l, ds := ParseLockForOperation(&source.File{Path: "app/build.lock.json", Bytes: []byte(s)})
	return l, codes(ds)
}

const evidenceLockHeader = `{"schema":"1.0","toolchains":{"local":{"version":"","components":{"compiler":"` + dA + `"}}},"targets":{"x86_64-unknown-linux-gnu":{"descriptor":"` + dA + `"}}`

func evidenceLock(t *testing.T, deps, binds string) *Lock {
	t.Helper()
	l, c := operationLockOf(evidenceLockHeader + `,"dependencies":{` + deps + `},"bindings":{` + binds + `}}`)
	if c != "" {
		t.Fatal(c)
	}
	return l
}

func lockDep(name, path string) string {
	return `"` + name + `":{"path":"` + path + `","digest":"` + dA + `"}`
}

func lockSpans(l *Lock, ds []diag.Occurrence) string {
	var spans []string
	for _, d := range ds {
		s := d.Span.(diag.Span)
		spans = append(spans, string(l.f.Bytes[s.Start:s.End]))
	}
	return strings.Join(spans, " ")
}

func TestLockEvidenceInventory(t *testing.T) {
	root := t.TempDir()
	graphPackage(t, filepath.Join(root, "good"), graphPlan("good", linuxGraphTarget+`,"bindings":["missing.bind"]`))
	graphPackage(t, filepath.Join(root, "unread"), graphPlan("unread", linuxGraphTarget))
	for _, file := range []string{"good/src", "unread/build.plan.json"} {
		if err := os.Remove(filepath.Join(root, file)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, extra, graphCodes, inventorySpans string
	}{
		{"unread sibling", `,"unread":{"path":"unread"}`, "PLAN.0020 PLAN.0020", `"app" "target" {} "good/extra.bind" "thread/unknown.bind"`},
		{"missing source only", "", "PLAN.0020", `"app" "target" "unknown" {} "good/extra.bind" "thread/unknown.bind" "unknown/export.bind"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"good":{"path":"good"}`+tc.extra+`}`)
			g := ResolveGraphEvidence(p, root, GraphPins)
			if g.Outcome != "missing_prerequisite" || codes(g.Diagnostics) != tc.graphCodes || g.Identity("good") == nil {
				t.Fatalf("graph = %q, %v, identity %v", g.Outcome, g.Diagnostics, g.Identity("good"))
			}
			extra := lockDep("app", "unused") + "," + lockDep("target", "unused") + "," + lockDep("unknown", "unused")
			l := evidenceLock(t, lockDep("good", "good")+","+extra,
				`"good/extra.bind":"`+dA+`","thread/unknown.bind":"`+dA+`","unknown/export.bind":"`+dA+`"`)
			ds := CheckLockInventory(l, g)
			// An absent required binding is reported at the whole bindings section.
			section := l.sections["bindings"]
			at := string(l.f.Bytes[section.start:section.end])
			want := strings.Replace(tc.inventorySpans, "{}", at, 1)
			if got := lockSpans(l, ds); got != want || codes(ds) != strings.TrimSpace(strings.Repeat("PLAN.0018 ", len(ds))) {
				t.Errorf("inventory = %v at %q, want %q", ds, got, want)
			}
			missing := evidenceLock(t, extra, `"good/missing.bind":"`+dA+`"`)
			if ds := CheckLockInventory(missing, g); len(ds) == 0 || !strings.Contains(ds[0].Msg, `no dependency entry "good"`) {
				t.Errorf("lost the established missing dependency: %v", ds)
			}
		})
	}
}

func TestLockEvidenceCompilerField(t *testing.T) {
	root := t.TempDir()
	p := graphRoot(t, linuxGraphTarget)
	g := ResolveGraphEvidence(p, root, GraphOrdinary)
	valid := evidenceLockHeader + "}"
	for _, tc := range []struct{ name, replacement, parseCode, inventoryCode string }{
		{"complete", `,"components":{"compiler":"` + dA + `"}`, "", ""},
		{"missing compiler", `,"components":{}`, "", "PLAN.0018"},
		{"missing field", "", "PLAN.0004", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(valid, `,"components":{"compiler":"`+dA+`"}`, tc.replacement, 1)
			l, c := operationLockOf(src)
			if c != tc.parseCode {
				t.Fatalf("parse = %s, want %s", c, tc.parseCode)
			}
			ds := CheckLockInventory(l, g)
			if got := codes(ds); got != tc.inventoryCode {
				t.Errorf("inventory = %s, want %s", got, tc.inventoryCode)
			} else if got != "" && lockSpans(l, ds) != "{}" {
				t.Errorf("missing compiler span = %s", lockSpans(l, ds))
			}
			if c == "" && codes(CheckLock(p, l, nil, nil)) != tc.inventoryCode {
				t.Errorf("legacy structural check differs")
			}
		})
	}
}

func TestLockEvidenceExactPaths(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	desc := graphPlan("dep", linuxGraphTarget)
	graphPackage(t, filepath.Join(root, "vendor/dep"), desc)
	graphPackage(t, filepath.Join(root, "other"), desc)
	for link, target := range map[string]string{
		filepath.Join(base, "root-alias"): root,
		filepath.Join(root, "link"):       filepath.Join(root, "vendor/dep"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"../app/vendor/dep"}}`)
	g := ResolveGraphEvidence(p, filepath.Join(base, "root-alias"), GraphOrdinary)
	if g.Outcome != "" || len(g.Diagnostics) != 0 {
		t.Fatal(g.Diagnostics)
	}
	absolute, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if g.RootDir != absolute {
		t.Errorf("canonical root = %q, want %q", g.RootDir, absolute)
	}
	pkgs, gaps := g.WriterPackages()
	if len(pkgs) != 2 || len(gaps) != 0 || pkgs[1].RelativePath != "vendor/dep" {
		t.Errorf("writer packages = %v, gaps %v", pkgs, gaps)
	}
	pins, gaps := g.PinPackages()
	if len(pins) != 2 || len(gaps) != 0 {
		t.Errorf("pin packages = %v, gaps %v", pins, gaps)
	}
	suffix := strings.TrimLeft(filepath.ToSlash(filepath.Join(absolute, "vendor/dep")), "/")
	above := strings.Repeat("../", strings.Count(suffix, "/")+2) + suffix
	for _, tc := range []struct{ path, outcome, code string }{
		{"vendor/dep", "", ""},
		{"../app/vendor/dep", "", ""},
		{"vendor/DEP", "missing_prerequisite", "PLAN.0020"},
		{above, "missing_prerequisite", "PLAN.0020"},
		{"link", "missing_prerequisite", "PLAN.0008"},
		{"file", "missing_prerequisite", "PLAN.0008"},
		{"file/dep", "missing_prerequisite", "PLAN.0008"},
		{"other", "invalid_invocation", "PLAN.0018"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			l := evidenceLock(t, lockDep("dep", tc.path), "")
			if ds := CheckLockInventory(l, g); len(ds) != 0 {
				t.Errorf("inventory used lock path: %v", ds)
			}
			outcome, ds := CheckDependencyLockPaths(l, g)
			if outcome != tc.outcome || codes(ds) != tc.code {
				t.Errorf("verification = %q, %v, want %q, %s", outcome, ds, tc.outcome, tc.code)
			} else if tc.code != "" && lockSpans(l, ds) != `"`+tc.path+`"` {
				t.Errorf("verification span = %s", lockSpans(l, ds))
			}
			legacy := CheckLock(p, l, map[string]string{"dep": "vendor/dep"}, nil)
			if (tc.path == "vendor/dep") != (len(legacy) == 0) {
				t.Errorf("legacy lexical contract = %v", legacy)
			}
		})
	}
	l, c := operationLockOf(evidenceLockHeader + `,"dependencies":{` + lockDep("dep", "vendor/../dep") + "}}")
	if c != "PLAN.0008" {
		t.Errorf("written form = %s", c)
	}
	if outcome, ds := CheckDependencyLockPaths(l, g); outcome != "" || len(ds) != 0 {
		t.Errorf("unclean lock used for path verification: %q, %v", outcome, ds)
	}
}

func TestLockEvidenceRootInventory(t *testing.T) {
	root := t.TempDir()
	p := graphRoot(t, linuxGraphTarget+`,"bindings":["declared.bind"],"dependencies":{"unread":{"path":"unread"}}`)
	g := ResolveGraphEvidence(p, root, GraphOrdinary)
	src := strings.Replace(evidenceLockHeader, `"local"`, `"other"`, 1)
	src = strings.Replace(src, `"x86_64-unknown-linux-gnu"`, `"aarch64-apple-darwin"`, 1)
	l, c := operationLockOf(src + `,"bindings":{"app/extra.bind":"` + dA + `"}}`)
	if c != "" {
		t.Fatal(c)
	}
	ds := CheckLockInventory(l, g)
	if len(ds) != 6 || codes(ds) != strings.TrimSpace(strings.Repeat("PLAN.0018 ", 6)) {
		t.Fatalf("root inventory was not fully known: %v", ds)
	}
	for i, key := range []string{`"local"`, `"other"`, `"x86_64-unknown-linux-gnu"`, `"aarch64-apple-darwin"`, `"app/declared.bind"`, `"app/extra.bind"`} {
		if !strings.Contains(ds[i].Msg, key) {
			t.Errorf("inventory[%d] = %v, want %s", i, ds[i], key)
		}
	}
}

func TestLockEvidenceUnavailableParent(t *testing.T) {
	base := t.TempDir()
	root, dep := filepath.Join(base, "app"), filepath.Join(base, "dep")
	graphPackage(t, root, graphPlan("app", linuxGraphTarget))
	graphPackage(t, dep, graphPlan("dep", linuxGraphTarget))
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"../dep"}}`)
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "" || g.Identity("dep") == nil {
		t.Fatalf("graph = %q, %v", g.Outcome, g.Diagnostics)
	}
	if err := os.Rename(root, filepath.Join(base, "moved")); err != nil {
		t.Fatal(err)
	}
	l := evidenceLock(t, lockDep("dep", "../dep"), "")
	if outcome, ds := CheckDependencyLockPaths(l, g); outcome != "missing_prerequisite" || codes(ds) != "PLAN.0020" {
		t.Errorf("verification accepted a lexical parent: %q, %v", outcome, ds)
	}
}
