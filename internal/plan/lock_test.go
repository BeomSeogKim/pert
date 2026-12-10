package plan

import (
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
	l, c := lockOf(`{"schema":"1.0","toolchains":{"m":{"version":"","components":{}}},` +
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
