package plan

import (
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

const (
	dA = "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	dB = "sha256:" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

const goodLock = `{
  "schema": "1.0",
  "toolchains": { "milestone": { "version": "0.1",
                                 "components": { "compiler": "` + dA + `" } } },
  "targets": { "aarch64-apple-darwin": { "descriptor": "` + dB + `" } },
  "dependencies": { "core": { "path": "../core", "digest": "` + dA + `" } },
  "bindings": { "app/os/sys.bindings": "` + dB + `" }
}`

func lockOf(s string) (*Lock, string) {
	l, ds := ParseLock(&source.File{Path: "app/build.lock.json", Bytes: []byte(s)})
	return l, codes(ds)
}

func TestGivenParseLock(t *testing.T) {
	l, c := lockOf(goodLock)
	if c != "" || l == nil {
		t.Fatalf("good lock: %q", c)
	}
	if l.Toolchains["milestone"].Components["compiler"] != dA ||
		l.Targets["aarch64-apple-darwin"] != dB ||
		l.Dependencies["core"] != (LockDependency{Path: "../core", Digest: dA}) ||
		l.Bindings["app/os/sys.bindings"] != dB {
		t.Errorf("good lock decoded as %+v", l)
	}
	min := `{"schema":"1.0","toolchains":{"m":{"version":"x","components":{}}},"targets":{}}`
	if l, c := lockOf(min); c != "" || len(l.Dependencies) != 0 || len(l.Bindings) != 0 {
		t.Errorf("minimal lock: %q %+v", c, l)
	}
	bad := []struct{ src, want string }{
		{"\uFEFF" + min, "PLAN.0001"},
		{`[]`, "PLAN.0001"},
		{`{"schema":"2.0","toolchains":{},"targets":{}}`, "PLAN.0006"},
		{strings.Replace(min, `"targets":{}`, `"targets":{},"extra":1`, 1), "PLAN.0003"},
		{`{"schema":"1.0","targets":{}}`, "PLAN.0004"},
		{strings.Replace(goodLock, `"descriptor": "`+dB, `"descriptor": "sha256:B`, 1), "PLAN.0005"},
		{strings.Replace(goodLock, `"../core"`, `"/core"`, 1), "PLAN.0008"},
		{strings.Replace(goodLock, `"aarch64-apple-darwin"`, `"riscv64-linux"`, 1), "PLAN.0005"},
		{strings.Replace(goodLock, `"core": {`, `"1core": {`, 1), "PLAN.0005"},
		{strings.Replace(goodLock, `"version": "0.1",`, `"version": "0.1", "version": "0.2",`, 1), "PLAN.0002"},
	}
	for _, b := range bad {
		if _, c := lockOf(b.src); c != b.want {
			t.Errorf("%s\ngot %q, want %q", b.src, c, b.want)
		}
	}
}

func TestGivenCheckLock(t *testing.T) {
	p := &Plan{Toolchain: "milestone", Targets: []Target{{ID: "aarch64-apple-darwin"}}}
	deps := map[string]string{"core": "../core"}
	binds := []string{"app/os/sys.bindings"}
	l, _ := lockOf(goodLock)
	if ds := CheckLock(p, l, deps, binds); len(ds) != 0 {
		t.Errorf("good lock: %v", ds)
	}
	cases := []struct {
		src   string
		deps  map[string]string
		binds []string
		want  []string // the text at each PLAN.0018 span, in order
	}{
		{strings.Replace(goodLock, `"milestone"`, `"other"`, 1), deps, binds,
			[]string{`{ "other": { "version": "0.1",
                                 "components": { "compiler": "` + dA + `" } } }`, `"other"`}},
		{goodLock, map[string]string{"core": "../core", "util": "../util"}, binds,
			[]string{`{ "core": { "path": "../core", "digest": "` + dA + `" } }`}},
		{goodLock, map[string]string{}, binds, []string{`"core"`}},
		{goodLock, map[string]string{"core": "../../core"}, binds, []string{`"../core"`}},
		{goodLock, deps, nil, []string{`"app/os/sys.bindings"`}},
		{strings.Replace(goodLock, `"aarch64-apple-darwin"`, `"x86_64-unknown-linux-gnu"`, 1), deps, binds,
			[]string{`{ "x86_64-unknown-linux-gnu": { "descriptor": "` + dB + `" } }`, `"x86_64-unknown-linux-gnu"`}},
	}
	for i, c := range cases {
		l, _ := lockOf(c.src)
		var got []string
		for _, d := range CheckLock(p, l, c.deps, c.binds) {
			sp := d.Span.(diag.Span)
			got = append(got, c.src[sp.Start:sp.End])
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
}

func TestGivenDigest(t *testing.T) {
	if got := FileDigest(nil); got != "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("empty file: %s", got)
	}
	if got := FileDigest([]byte("abc")); got != "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("abc: %s", got)
	}
	tree := map[string]string{"b.pert": FileDigest([]byte("b")), "a/x.pert": FileDigest([]byte("x"))}
	if got := TreeDigest(tree); got != "sha256:8a63129e23bae7781c30b7b1e4c83c60f298db9269275f406c248da98d12c7f9" {
		t.Errorf("tree: %s", got)
	}
	if got := TreeDigest(nil); got != FileDigest(nil) {
		t.Errorf("empty tree: %s", got)
	}
	x := FileDigest([]byte("x"))
	if got := TreeDigest(map[string]string{"a": x, "B": x}); got != "sha256:ae375835d51ca1a63e1e51b51fa3b8e8be4d0f34a7d281f3cfcced07f2078f0d" {
		t.Errorf("bytewise order: %s", got)
	}
}
