package plan

import (
	"math"
	"strings"
	"testing"

	"pert/internal/diag"
)

// full uses every key of the schema.
const full = `{
  "schema": "1.0",
  "package": "app",
  "source_root": "lib",
  "products": [{"kind":"executable","name":"tool","entry":"app::main"}],
  "targets": [
    {"id":"x86_64-unknown-linux-gnu","min_os":"5.15.1","min_libc":"2.36","features":["avx2","bmi2"]},
    {"id":"x86_64-pc-windows-msvc"}
  ],
  "dependencies": {"util": {"path": "../util"}},
  "toolchain": "m",
  "bindings": ["b/c.bind"],
  "policy": ["rules/a.rules"],
  "fixtures": {"r": {"pass":"p","fail":"f","witness":"w"}},
  "compile_fixtures": [{"path":"cf","spanless":[{"code":"PLAN.0001","rule":"r","target":"aarch64-apple-darwin"},{"code":"TYPE.0042"}]}],
  "tests": {"max_parallel":4,"deadline_ms":500,"deadlines":{"a::t":7},"inputs":["data/x"]},
  "benchmarks": [{"id":"b1","function":"app::bench::run","fixture":"fx/in",
    "fixture_digest":"sha256:` + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `",
    "checksum":"18446744073709551615","unit":"byte","units":4096,"margin":0.05}]
}`

func TestFullPlan(t *testing.T) {
	p, ds := parse(full)
	if len(ds) != 0 || p == nil {
		t.Fatalf("diags: %v", ds)
	}
	l, w := p.Targets[0], p.Targets[1]
	if p.SourceRoot != "lib" || l.MinOS != "5.15.1" || l.MinLibc != "2.36" || len(l.Features) != 2 ||
		w.MinOS != "10.0.19041" || w.MinLibc != "" ||
		p.Dependencies["util"].Path != "../util" ||
		len(p.Bindings) != 1 || p.Fixtures["r"] != (RuleFixture{"p", "f", "w"}) ||
		len(p.CompileFixtures) != 1 || len(p.CompileFixtures[0].Spanless) != 2 ||
		p.CompileFixtures[0].Spanless[0] != (Spanless{"PLAN.0001", "r", "aarch64-apple-darwin"}) ||
		p.Tests.MaxParallel != 4 || p.Tests.DeadlineMS != 500 || p.Tests.Deadlines["a::t"] != 7 ||
		len(p.Tests.Inputs) != 1 {
		t.Errorf("plan: %+v", p)
	}
	b := p.Benchmarks[0]
	if b.Warmup != 10 || b.Samples != 100 || b.Batch != 1 || b.Units != 4096 || b.Checksum != "18446744073709551615" ||
		b.Margin == nil || *b.Margin != 0.05 {
		t.Errorf("benchmark: %+v", b)
	}
}

func TestMore(t *testing.T) {
	ok := `{` + base + `,` + tgt
	cases := []struct{ name, src, want string }{
		{"empty", ``, "PLAN.0001"},
		{"trailing", `{` + base + `,` + tgt + `} x`, "PLAN.0001"},
		{"bad utf8", "{\"schema\":\"1.0\xff\"}", "PLAN.0001"},
		{"control in string", "{\"schema\":\"1.0\n\"}", "PLAN.0001"},
		{"schema missing", `{"package":"app","toolchain":"m",` + tgt + `}`, "PLAN.0004"},
		{"schema number", `{"schema":1,"package":"app","toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{"schema form", `{"schema":"1","package":"app","toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{"schema 01.00", `{"schema":"01.00","package":"app","toolchain":"m",` + tgt + `}`, ""},
		{"null in unknown key", ok + `,"extra":[null]}`, "PLAN.0003 PLAN.0005"},
		{"null in repeated key", `{` + base + `,` + tgt + `,"package":null}`, "PLAN.0002 PLAN.0005"},
		{"null deadline", ok + `,"tests":{"deadlines":{"a":null}}}`, "PLAN.0005"},
		{"null targets", `{` + base + `,"targets":null}`, "PLAN.0005"},
		{"null in dependency", ok + `,"dependencies":{"d":null}}`, "PLAN.0005"},
		{"escaped dup", `{` + base + `,` + tgt + `,"package":"x"}`, "PLAN.0002"},
		{"null", ok + `,"policy":null}`, "PLAN.0005"},
		{"keyword package", `{"schema":"1.0","package":"fn","toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{"underscore package", `{"schema":"1.0","package":"_","toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{"toolchain upper", `{"schema":"1.0","package":"app","toolchain":"M",` + tgt + `}`, "PLAN.0005"},
		{"min_libc off linux", `{` + base + `,"targets":[{"id":"x86_64-pc-windows-msvc","min_libc":"2.35"}]}`, "PLAN.0003"},
		{"min_libc on linux", `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_libc":"2.35"}]}`, ""},
		{"min_libc low", `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_libc":"2.34.9"}]}`, "PLAN.0012"},
		{"min_os low linux", `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_os":"5.4"}]}`, "PLAN.0012"},
		{"min_os padded", `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_os":"5.15.0.0"}]}`, ""},
		{"min_os form", `{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_os":"13."}]}`, "PLAN.0005"},
		{"target missing id", `{` + base + `,"targets":[{}]}`, "PLAN.0004"},
		{"target not object", `{` + base + `,"targets":["x"]}`, "PLAN.0005"},
		{"feature dup", `{` + base + `,"targets":[{"id":"aarch64-apple-darwin","features":["a","a"]}]}`, "PLAN.0007"},
		{"feature form", `{` + base + `,"targets":[{"id":"aarch64-apple-darwin","features":["A"]}]}`, "PLAN.0005"},
		{"product key missing", ok + `,"products":[{"kind":"executable","name":"r"}]}`, "PLAN.0004"},
		{"product entry", ok + `,"products":[{"kind":"executable","name":"r","entry":"app::"}]}`, "PLAN.0005"},
		{"dep path up", ok + `,"dependencies":{"d":{"path":"../../d"}}}`, ""},
		{"dep path bad", ok + `,"dependencies":{"d":{"path":"../.."}}}`, "PLAN.0008"},
		{"dep path key", ok + `,"dependencies":{"1d":{"path":"d"}}}`, "PLAN.0005"},
		{"dep missing path", ok + `,"dependencies":{"d":{}}}`, "PLAN.0004"},
		{"path absolute", ok + `,"bindings":["/a"]}`, "PLAN.0008"},
		{"path trailing slash", ok + `,"bindings":["a/"]}`, "PLAN.0008"},
		{"path empty", ok + `,"bindings":[""]}`, "PLAN.0008"},
		{"path control", ok + `,"bindings":["a\u0085b"]}`, "PLAN.0008"},
		{"path type", ok + `,"bindings":[1]}`, "PLAN.0005"},
		{"source_root dotdot", ok + `,"source_root":".."}`, "PLAN.0008"},
		{"fixture key", ok + `,"fixtures":{"a-b":{"pass":"p","fail":"f","witness":"w"}}}`, "PLAN.0005"},
		{"fixture witness", ok + `,"fixtures":{"a":{"pass":"p","fail":"f","witness":"W"}}}`, "PLAN.0005"},
		{"fixture witness keyword", ok + `,"fixtures":{"a":{"pass":"p","fail":"f","witness":"fn"}}}`, ""},
		{"fixture short", ok + `,"fixtures":{"a":{"pass":"p","fail":"f"}}}`, "PLAN.0004"},
		{"fixture extra", ok + `,"fixtures":{"a":{"pass":"p","fail":"f","witness":"w","x":1}}}`, "PLAN.0003"},
		{"compile fixture dup", ok + `,"compile_fixtures":[{"path":"a"},{"path":"a"}]}`, "PLAN.0007"},
		{"spanless code", ok + `,"compile_fixtures":[{"path":"a","spanless":[{"code":"NOPE.0001"}]}]}`, "PLAN.0005"},
		{"spanless code digits", ok + `,"compile_fixtures":[{"path":"a","spanless":[{"code":"PLAN.001"}]}]}`, "PLAN.0005"},
		{"spanless empty", ok + `,"compile_fixtures":[{"path":"a","spanless":[{}]}]}`, "PLAN.0004"},
		{"spanless target", ok + `,"compile_fixtures":[{"path":"a","spanless":[{"code":"PLAN.0001","target":"x"}]}]}`, "PLAN.0005"},
		{"max_parallel zero", ok + `,"tests":{"max_parallel":0}}`, "PLAN.0005"},
		{"max_parallel float", ok + `,"tests":{"max_parallel":1.0}}`, "PLAN.0005"},
		{"deadline too big", ok + `,"tests":{"deadline_ms":2147483648}}`, "PLAN.0005"},
		{"deadline max", ok + `,"tests":{"deadline_ms":2147483647}}`, ""},
		{"deadlines type", ok + `,"tests":{"deadlines":{"a":"1"}}}`, "PLAN.0005"},
		{"tests extra", ok + `,"tests":{"x":1}}`, "PLAN.0003"},
		{"inputs dup", ok + `,"tests":{"inputs":["a","a"]}}`, "PLAN.0007"},
	}
	for _, c := range cases {
		_, ds := parse(c.src)
		if got := codes(ds); got != c.want {
			t.Errorf("%s: %s\n got  %s\n want %s", c.name, c.src, got, c.want)
		}
	}
}

func TestBenchmarkForms(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	bench := func(extra string) string {
		return `{` + base + `,` + tgt + `,"benchmarks":[{"id":"b","function":"app::f","fixture":"x","fixture_digest":"` + d +
			`","checksum":"0","unit":"u","units":1` + extra + `}]}`
	}
	cases := []struct{ name, src, want string }{
		{"ok", bench(``), ""},
		{"digest upper", strings.Replace(bench(``), "aaaa", "AAAA", 1), "PLAN.0005"},
		{"digest short", strings.Replace(bench(``), d, d[:70], 1), "PLAN.0005"},
		{"checksum number", strings.Replace(bench(``), `"checksum":"0"`, `"checksum":0`, 1), "PLAN.0005"},
		{"checksum zero lead", strings.Replace(bench(``), `"checksum":"0"`, `"checksum":"01"`, 1), "PLAN.0005"},
		{"checksum overflow", strings.Replace(bench(``), `"checksum":"0"`, `"checksum":"18446744073709551616"`, 1), "PLAN.0005"},
		{"function not dpath", strings.Replace(bench(``), "app::f", "f", 1), "PLAN.0005"},
		{"margin zero", bench(`,"margin":0`), "PLAN.0005"},
		{"margin negative", bench(`,"margin":-1`), "PLAN.0005"},
		{"margin string", bench(`,"margin":"1"`), "PLAN.0005"},
		{"margin exp", bench(`,"margin":1e-3`), ""},
		{"warmup zero", bench(`,"warmup":0`), "PLAN.0005"},
		{"missing units", strings.Replace(bench(``), `,"units":1`, ``, 1), "PLAN.0004"},
		{"extra key", bench(`,"x":1`), "PLAN.0003"},
		{"duplicate id", strings.Replace(bench(``), `"benchmarks":[`, `"benchmarks":[`+`{"id":"b","function":"app::f","fixture":"x","fixture_digest":"`+d+`","checksum":"0","unit":"u","units":1},`, 1), "PLAN.0007"},
	}
	for _, c := range cases {
		_, ds := parse(c.src)
		if got := codes(ds); got != c.want {
			t.Errorf("%s: %s\n got  %s\n want %s", c.name, c.src, got, c.want)
		}
	}
}

// spans checks the span of the single diagnostic against a quoted piece of
// the source.
func TestSpans(t *testing.T) {
	cases := []struct{ src, code, text string }{
		{`{"schema":"1.0","package":"app","package":"x","toolchain":"m",` + tgt + `}`, "PLAN.0002", `"package"`},
		{`{` + base + `,` + tgt + `,"extra":1}`, "PLAN.0003", `"extra"`},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_libc":"2.35"}]}`, "PLAN.0003", `"min_libc"`},
		{`{"schema":"1.0","package":"app",` + tgt + `}`, "PLAN.0004", `{`},
		{`{` + base + `,"targets":[{}]}`, "PLAN.0004", `{`},
		{`{"schema":"1.0","package":[1],"toolchain":"m",` + tgt + `}`, "PLAN.0005", `[1]`},
		{`{"schema":"2.0"}`, "PLAN.0006", `"2.0"`},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin"},{"id":"aarch64-apple-darwin"}]}`, "PLAN.0007", `"aarch64-apple-darwin"`},
		{`{` + base + `,` + tgt + `,"policy":["a//b"]}`, "PLAN.0008", `"a//b"`},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_os":"1.0"}]}`, "PLAN.0012", `"1.0"`},
	}
	for _, c := range cases {
		_, ds := parse(c.src)
		if len(ds) != 1 || ds[0].Code != c.code {
			t.Errorf("%s: got %v", c.src, ds)
			continue
		}
		sp := ds[0].Span.(diag.Span)
		got := c.src[sp.Start:sp.End]
		// For the code that points at "{", the span is one byte.
		if got != c.text {
			t.Errorf("%s %s: span text %q, want %q", c.src, c.code, got, c.text)
		}
		if c.code == "PLAN.0004" && sp.End-sp.Start != 1 {
			t.Errorf("PLAN.0004 span is %d bytes", sp.End-sp.Start)
		}
	}
	// PLAN.0001 spans the whole file.
	src := `{"schema":`
	_, ds := parse(src)
	if sp := ds[0].Span.(diag.Span); len(ds) != 1 || sp.Start != 0 || sp.End != len(src) {
		t.Errorf("PLAN.0001 span: %+v", ds)
	}
}

func TestOrderAndNilPlan(t *testing.T) {
	// Diagnostics come in increasing offset order, whatever the order of
	// discovery (the PLAN.0004 at "{" follows the key it is reported after).
	p, ds := parse(`{"schema":"1.0","package":"1app","package":"x","extra":1,"targets":[{"id":"aarch64-apple-darwin"}]}`)
	if p == nil {
		t.Fatal("nil plan")
	}
	last := -1
	for _, d := range ds {
		if s := d.Span.(diag.Span).Start; s < last {
			t.Errorf("out of order: %v", ds)
		} else {
			last = s
		}
	}
	if got := codes(ds); got != "PLAN.0002 PLAN.0003 PLAN.0004 PLAN.0005" {
		t.Errorf("codes %s", got)
	}
	// The schema decides before anything else is read (J2).
	if p, ds := parse(`{"package":1,"schema":"1.1","x":1,"x":2}`); p != nil || codes(ds) != "PLAN.0006" {
		t.Errorf("got %v %v", p, ds)
	}
	// A missing schema is reported and leaves no plan.
	if p, ds := parse(`{"package":"app","toolchain":"m",` + tgt + `}`); p != nil || codes(ds) != "PLAN.0004" {
		t.Errorf("got %v %v", p, ds)
	}
}

func TestDeepNesting(t *testing.T) {
	_, ds := parse(strings.Repeat("[", 100000))
	if codes(ds) != "PLAN.0001" {
		t.Errorf("got %v", ds)
	}
}

func TestCmpDotted(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"13", "13.0", 0}, {"13.0.0.1", "13", 1}, {"5.4", "5.15", -1}, {"05.015", "5.15", 0}, {"9", "10", -1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// J14: the margin is the binary64 rounding of the decimal value, which must
// be finite and greater than zero; int is digits only (chapter 11 Notation),
// so an integral value spelled with a fraction or an exponent is PLAN.0005.
func TestNumberTokens(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	bench := func(field string) string {
		return `{` + base + `,` + tgt + `,"benchmarks":[{"id":"b","function":"app::f","fixture":"x","fixture_digest":"` + d +
			`","checksum":"0","unit":"u","units":1` + field + `}]}`
	}
	cases := []struct{ name, src, want string }{
		{"margin least subnormal", bench(`,"margin":5e-324`), ""},
		{"margin exponent", bench(`,"margin":1e-3`), ""},
		{"margin rounds to zero", bench(`,"margin":1e-999`), "PLAN.0005"},
		{"margin rounds to infinity", bench(`,"margin":1e999`), "PLAN.0005"},
	}
	ints := map[string]func(string) string{
		"units":        func(v string) string { return strings.Replace(bench(``), `"units":1`, `"units":`+v, 1) },
		"warmup":       func(v string) string { return bench(`,"warmup":` + v) },
		"samples":      func(v string) string { return bench(`,"samples":` + v) },
		"batch":        func(v string) string { return bench(`,"batch":` + v) },
		"max_parallel": func(v string) string { return `{` + base + `,` + tgt + `,"tests":{"max_parallel":` + v + `}}` },
		"deadline_ms":  func(v string) string { return `{` + base + `,` + tgt + `,"tests":{"deadline_ms":` + v + `}}` },
		"deadlines":    func(v string) string { return `{` + base + `,` + tgt + `,"tests":{"deadlines":{"a":` + v + `}}}` },
	}
	if p, ds := parse(bench(`,"margin":5e-324`)); len(ds) != 0 || *p.Benchmarks[0].Margin != math.SmallestNonzeroFloat64 {
		t.Errorf("margin 5e-324: %v %v", p.Benchmarks[0].Margin, ds)
	}
	for field, src := range ints {
		for v, want := range map[string]string{
			"1": "", "1000": "", "2147483647": "",
			"1.0": "PLAN.0005", "1e3": "PLAN.0005", "1E3": "PLAN.0005", "1000e0": "PLAN.0005",
			"0": "PLAN.0005", "-1": "PLAN.0005", "2147483648": "PLAN.0005",
		} {
			cases = append(cases, struct{ name, src, want string }{field + " " + v, src(v), want})
		}
	}
	for _, c := range cases {
		_, ds := parse(c.src)
		if got := codes(ds); got != c.want {
			t.Errorf("%s: %s\n got  %s\n want %s", c.name, c.src, got, c.want)
		}
	}
}

// J14, T3: a margin is the binary64 rounding of the exact decimal value of
// its JSON number, also when the exponent offsets a long run of digits.
func TestMarginExactScale(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	bench := func(margin string) string {
		return `{` + base + `,` + tgt + `,"benchmarks":[{"id":"b","function":"app::f","fixture":"x","fixture_digest":"` + d +
			`","checksum":"0","unit":"u","units":1,"margin":` + margin + `}]}`
	}
	for _, c := range []struct {
		name, margin string
		want         float64 // 0: rejected
	}{
		{"infinite", "0." + strings.Repeat("0", 9999) + "1e100001", 0},
		{"zero", "1" + strings.Repeat("0", 10000) + "e-100001", 0},
		{"one", "0." + strings.Repeat("0", 99999) + "1e100000", 1},
		{"long one", "1." + strings.Repeat("0", 20000), 1},
		{"tie to even", "1.00000000000000011102230246251565404236316680908203125", 1},
		{"above tie", "1.00000000000000011102230246251565404236316680908203125" + strings.Repeat("0", 900) + "1", 1.0000000000000002},
		{"smallest", "5e-324", 5e-324},
		{"below smallest half", "2.4e-324", 0},
		{"largest", "1.7976931348623157e308", 1.7976931348623157e308},
		{"overflow", "1.8e308", 0},
		{"exponent sign", "25E-2", 0.25},
	} {
		p, ds := parse(bench(c.margin))
		switch {
		case c.want == 0 && (len(ds) != 1 || ds[0].Code != "PLAN.0005"):
			t.Errorf("%s: want PLAN.0005, got %v", c.name, ds)
		case c.want != 0 && (len(ds) != 0 || p.Benchmarks[0].Margin == nil || *p.Benchmarks[0].Margin != c.want):
			t.Errorf("%s: want %v, got %v", c.name, c.want, ds)
		}
	}
}
