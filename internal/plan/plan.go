// Package plan reads build.plan.json and checks its form (G4, G5, J1-J14).
// What needs the file system or another file (J3 existence, J4-J6, J8-J11,
// J13 digest) is not checked here.
package plan

import (
	"bytes"
	"errors"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/source"
	"pert/internal/targetfile"
)

// Plan is the value of one build.plan.json with its defaults applied (G5).
type Plan struct {
	Schema          string
	Package         string
	SourceRoot      string // default "src"
	Products        []Product
	Targets         []Target
	Dependencies    map[string]Dependency
	Toolchain       string
	Bindings        []string
	Policy          []string
	Fixtures        map[string]RuleFixture
	CompileFixtures []CompileFixture
	Tests           Tests
	Benchmarks      []Benchmark
}

type Product struct{ Kind, Name, Entry string }

type Target struct {
	ID       string
	MinOS    string // the J7 default when absent
	MinLibc  string // Linux only; "2.35" when absent there, "" elsewhere
	Features []string
}

type Dependency struct{ Path string }

type RuleFixture struct{ Pass, Fail, Witness string }

type CompileFixture struct {
	Path     string
	Spanless []Spanless
}

type Spanless struct{ Code, Rule, Target string }

type Tests struct {
	MaxParallel int // default 1
	DeadlineMS  int // default 10000
	Deadlines   map[string]int
	Inputs      []string
}

type Benchmark struct {
	ID, Function, Fixture, FixtureDigest, Checksum, Unit string
	Units, Warmup, Samples, Batch                        int      // defaults 10, 100, 1 for the last three
	Margin                                               *float64 // nil when absent
}

// Parse reads the plan in f. It returns the plan (nil when the schema
// version or the top level is unusable) and the diagnostics in increasing
// offset order.
func Parse(f *source.File) (*Plan, []diag.Occurrence) {
	b := f.Bytes
	whole := func(msg string) (*Plan, []diag.Occurrence) {
		return nil, []diag.Occurrence{diag.At("PLAN.0001", diag.Error,
			source.Span{File: f, Start: 0, End: len(b)}, msg)}
	}
	if bytes.HasPrefix(b, []byte("\xEF\xBB\xBF")) {
		return whole("the plan starts with a byte-order mark")
	}
	if !utf8.Valid(b) {
		return whole("the plan is not UTF-8")
	}
	root, dups, err := parseJSON(f)
	if err != nil {
		return whole("the plan is not well-formed JSON")
	}
	if root.kind != kObj {
		return whole("the top level of the plan is not an object")
	}

	c := &checker{f: f, ds: dups}

	// J2: the schema is checked before any other key.
	schemaOK := false
	var schema string
	for _, m := range root.mems {
		if m.key != "schema" {
			continue
		}
		s, ok := c.form(m.val, isVersion, "a version such as \"1.0\"")
		if !ok {
			break
		}
		schema = s
		major, minor, _ := cutDot(s)
		if trimZeros(major) != "1" || trimZeros(minor) != "" {
			return nil, []diag.Occurrence{diag.At("PLAN.0006", diag.Error,
				source.Span{File: f, Start: m.val.start, End: m.val.end},
				"the schema "+quote(s)+" is not supported; this toolchain implements 1.0")}
		}
		schemaOK = true
	}

	p := &Plan{Schema: schema, SourceRoot: "src", Tests: Tests{MaxParallel: 1, DeadlineMS: 10000}}
	f2 := c.object(root, []string{"schema", "package", "source_root", "products", "targets",
		"dependencies", "toolchain", "bindings", "policy", "fixtures", "compile_fixtures",
		"tests", "benchmarks"}, []string{"schema", "package", "targets", "toolchain"})
	if v := f2["package"]; v != nil {
		p.Package, _ = c.form(v, lex.IsIdent, "an identifier")
	}
	if v := f2["source_root"]; v != nil {
		if s, ok := c.path(v, false); ok {
			p.SourceRoot = s
		}
	}
	if v := f2["products"]; v != nil {
		p.Products = c.products(v)
	}
	if v := f2["targets"]; v != nil {
		p.Targets = c.targets(v)
	}
	if v := f2["dependencies"]; v != nil {
		p.Dependencies = c.dependencies(v)
	}
	if v := f2["toolchain"]; v != nil {
		p.Toolchain, _ = c.form(v, isName, "a name")
	}
	if v := f2["bindings"]; v != nil {
		p.Bindings = c.paths(v)
	}
	if v := f2["policy"]; v != nil {
		p.Policy = c.paths(v)
	}
	if v := f2["fixtures"]; v != nil {
		p.Fixtures = c.fixtures(v)
	}
	if v := f2["compile_fixtures"]; v != nil {
		p.CompileFixtures = c.compileFixtures(v)
	}
	if v := f2["tests"]; v != nil {
		c.tests(v, &p.Tests)
	}
	if v := f2["benchmarks"]; v != nil {
		p.Benchmarks = c.benchmarks(v)
	}

	sort.SliceStable(c.ds, func(i, j int) bool {
		return c.ds[i].Span.(diag.Span).Start < c.ds[j].Span.(diag.Span).Start
	})
	if !schemaOK {
		return nil, c.ds
	}
	return p, c.ds
}

func cutDot(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

// checker collects diagnostics while the tree is walked.
type checker struct {
	f  *source.File
	ds []diag.Occurrence
}

func (c *checker) report(code string, start, end int, msg string) {
	c.ds = append(c.ds, diag.At(code, diag.Error, source.Span{File: c.f, Start: start, End: end}, msg))
}

func (c *checker) at(code string, n *node, msg string) { c.report(code, n.start, n.end, msg) }

// mismatch reports a value of the wrong JSON type (PLAN.0005). A null is
// reported once, where the reader meets it (J1), not again here.
func (c *checker) mismatch(n *node, msg string) {
	if n.kind != kNull {
		c.at("PLAN.0005", n, msg)
	}
}

// object checks that n is an object, reports each key outside known
// (PLAN.0003) and each missing required key (PLAN.0004), and returns the
// values of the known keys present. It returns nil for a non-object.
func (c *checker) object(n *node, known, required []string) map[string]*node {
	if n.kind != kObj {
		c.mismatch(n, "expected an object, found "+n.kind.String())
		return nil
	}
	isKnown := map[string]bool{}
	for _, k := range known {
		isKnown[k] = true
	}
	got := map[string]*node{}
	for _, m := range n.mems {
		if !isKnown[m.key] {
			c.report("PLAN.0003", m.ks, m.ke, "the key "+quote(m.key)+" is not in the schema of this object")
			continue
		}
		got[m.key] = m.val
	}
	for _, k := range required {
		if got[k] == nil {
			c.report("PLAN.0004", n.start, n.start+1, "the required key "+quote(k)+" is missing")
		}
	}
	return got
}

// str returns the text of a string node (PLAN.0005 otherwise).
func (c *checker) str(n *node) (string, bool) {
	if n.kind != kStr {
		c.mismatch(n, "expected a string, found "+n.kind.String())
		return "", false
	}
	return n.s, true
}

// form returns a string that has the form ok (PLAN.0005 otherwise).
func (c *checker) form(n *node, ok func(string) bool, what string) (string, bool) {
	s, good := c.str(n)
	if !good {
		return "", false
	}
	if !ok(s) {
		c.at("PLAN.0005", n, quote(s)+" is not "+what)
		return "", false
	}
	return s, true
}

// path returns a path, or a dep-path when dep is set (PLAN.0008 when its
// spelling breaks G25 or J3, PLAN.0005 when it is no string).
func (c *checker) path(n *node, dep bool) (string, bool) {
	s, ok := c.str(n)
	if !ok {
		return "", false
	}
	if dep && !isDepPath(s) || !dep && !isPath(s) {
		c.at("PLAN.0008", n, quote(s)+" breaks the constraints on a path (G25, J3)")
		return "", false
	}
	return s, true
}

// list returns the elements of an array (PLAN.0005 otherwise).
func (c *checker) list(n *node) ([]*node, bool) {
	if n.kind != kArr {
		c.mismatch(n, "expected an array, found "+n.kind.String())
		return nil, false
	}
	return n.elems, true
}

// unique reports PLAN.0007 at n when s is already in seen.
func (c *checker) unique(seen map[string]bool, s string, n *node, what string) {
	if seen[s] {
		c.at("PLAN.0007", n, what+" "+quote(s)+" is listed twice")
	}
	seen[s] = true
}

// paths reads an array of paths, each listed once.
func (c *checker) paths(n *node) []string {
	els, ok := c.list(n)
	if !ok {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range els {
		if s, ok := c.path(e, false); ok {
			c.unique(seen, s, e, "the path")
			out = append(out, s)
		}
	}
	return out
}

// integer reads an int of the notation (PLAN.0005 otherwise).
func (c *checker) integer(n *node) (int, bool) {
	if n.kind != kNum {
		c.mismatch(n, "expected an integer, found "+n.kind.String())
		return 0, false
	}
	v, ok := parseInt(n.s)
	if !ok {
		c.at("PLAN.0005", n, n.s+" is not an integer from 1 to 2147483647")
		return 0, false
	}
	return v, true
}

func (c *checker) products(n *node) []Product {
	els, ok := c.list(n)
	if !ok {
		return nil
	}
	var out []Product
	names := map[string]bool{}
	for _, e := range els {
		m := c.object(e, []string{"kind", "name", "entry"}, []string{"kind", "name", "entry"})
		if m == nil {
			continue
		}
		var p Product
		if v := m["kind"]; v != nil {
			p.Kind, _ = c.form(v, func(s string) bool { return s == "executable" || s == "static_library" },
				"a product kind (\"executable\" or \"static_library\")")
		}
		if v := m["name"]; v != nil {
			var ok bool
			if p.Name, ok = c.form(v, isName, "a name"); ok {
				c.unique(names, p.Name, v, "the product name")
			}
		}
		if v := m["entry"]; v != nil {
			p.Entry, _ = c.form(v, isMPath, "a module path")
		}
		out = append(out, p)
	}
	return out
}

func (c *checker) targets(n *node) []Target {
	els, ok := c.list(n)
	if !ok {
		return nil
	}
	if len(els) == 0 {
		c.at("PLAN.0005", n, "the plan lists no target")
		return nil
	}
	var out []Target
	ids := map[string]bool{}
	for _, e := range els {
		if t, ok := c.target(e, ids); ok {
			out = append(out, t)
		}
	}
	return out
}

func (c *checker) target(n *node, ids map[string]bool) (Target, bool) {
	if n.kind != kObj {
		c.object(n, nil, nil)
		return Target{}, false
	}
	// min_libc is a key of the Linux target only (J7).
	id := ""
	for _, m := range n.mems {
		if m.key == "id" && m.val.kind == kStr && isTargetID(m.val.s) {
			id = m.val.s
		}
	}
	known := []string{"id", "min_os", "min_libc", "features"}
	defaults := targetfile.Default(id)
	if id != "" && defaults.MinLibc == "" {
		known = []string{"id", "min_os", "features"}
	}
	m := c.object(n, known, []string{"id"})
	var t Target
	if v := m["id"]; v != nil {
		if s, ok := c.form(v, isTargetID, "a target ID (G1)"); ok {
			t.ID = s
			c.unique(ids, s, v, "the target")
		}
	}
	t.MinOS = defaults.MinOS
	if v := m["min_os"]; v != nil {
		if s, ok := c.form(v, isDotted, "a dotted version"); ok {
			if t.ID != "" && CompareVersions(s, defaults.MinOS) < 0 {
				c.at("PLAN.0012", v, quote(s)+" is below the floor "+quote(defaults.MinOS)+" of "+t.ID+" (J7)")
			} else if t.ID != "" {
				t.MinOS = s
			}
		}
	}
	if defaults.MinLibc != "" {
		t.MinLibc = defaults.MinLibc
	}
	if v := m["min_libc"]; v != nil {
		if s, ok := c.form(v, isDotted, "a dotted version"); ok {
			if CompareVersions(s, defaults.MinLibc) < 0 {
				c.at("PLAN.0012", v, quote(s)+" is below the floor "+quote(defaults.MinLibc)+" of min_libc (J7)")
			} else if defaults.MinLibc != "" {
				t.MinLibc = s
			}
		}
	}
	if v := m["features"]; v != nil {
		if els, ok := c.list(v); ok {
			seen := map[string]bool{}
			for _, e := range els {
				if s, ok := c.form(e, isName, "a name"); ok {
					c.unique(seen, s, e, "the feature")
					t.Features = append(t.Features, s)
				}
			}
		}
	}
	return t, true
}

func (c *checker) dependencies(n *node) map[string]Dependency {
	if n.kind != kObj {
		c.mismatch(n, "expected an object, found "+n.kind.String())
		return nil
	}
	out := map[string]Dependency{}
	for _, m := range n.mems {
		if !lex.IsIdent(m.key) {
			c.report("PLAN.0005", m.ks, m.ke, quote(m.key)+" is not an identifier")
			continue
		}
		v := c.object(m.val, []string{"path"}, []string{"path"})
		if v == nil {
			continue
		}
		var d Dependency
		if pv := v["path"]; pv != nil {
			d.Path, _ = c.path(pv, true)
		}
		out[m.key] = d
	}
	return out
}

func (c *checker) fixtures(n *node) map[string]RuleFixture {
	if n.kind != kObj {
		c.mismatch(n, "expected an object, found "+n.kind.String())
		return nil
	}
	out := map[string]RuleFixture{}
	for _, m := range n.mems {
		if !lex.IsIdent(m.key) {
			c.report("PLAN.0005", m.ks, m.ke, quote(m.key)+" is not an identifier")
			continue
		}
		v := c.object(m.val, []string{"pass", "fail", "witness"}, []string{"pass", "fail", "witness"})
		if v == nil {
			continue
		}
		var r RuleFixture
		if x := v["pass"]; x != nil {
			r.Pass, _ = c.path(x, false)
		}
		if x := v["fail"]; x != nil {
			r.Fail, _ = c.path(x, false)
		}
		if x := v["witness"]; x != nil {
			r.Witness, _ = c.form(x, isAnchor, "an anchor (J30)")
		}
		out[m.key] = r
	}
	return out
}

func (c *checker) compileFixtures(n *node) []CompileFixture {
	els, ok := c.list(n)
	if !ok {
		return nil
	}
	var out []CompileFixture
	seen := map[string]bool{}
	for _, e := range els {
		m := c.object(e, []string{"path", "spanless"}, []string{"path"})
		if m == nil {
			continue
		}
		var cf CompileFixture
		if v := m["path"]; v != nil {
			var ok bool
			if cf.Path, ok = c.path(v, false); ok {
				c.unique(seen, cf.Path, v, "the path")
			}
		}
		if v := m["spanless"]; v != nil {
			if sl, ok := c.list(v); ok {
				for _, s := range sl {
					if x := c.object(s, []string{"code", "rule", "target"}, []string{"code"}); x != nil {
						var sp Spanless
						if y := x["code"]; y != nil {
							sp.Code, _ = c.form(y, isCode, "a diagnostic code")
						}
						if y := x["rule"]; y != nil {
							sp.Rule, _ = c.form(y, lex.IsIdent, "an identifier")
						}
						if y := x["target"]; y != nil {
							sp.Target, _ = c.form(y, isTargetID, "a target ID (G1)")
						}
						cf.Spanless = append(cf.Spanless, sp)
					}
				}
			}
		}
		out = append(out, cf)
	}
	return out
}

func (c *checker) tests(n *node, t *Tests) {
	m := c.object(n, []string{"max_parallel", "deadline_ms", "deadlines", "inputs"}, nil)
	if v := m["max_parallel"]; v != nil {
		if x, ok := c.integer(v); ok {
			t.MaxParallel = x
		}
	}
	if v := m["deadline_ms"]; v != nil {
		if x, ok := c.integer(v); ok {
			t.DeadlineMS = x
		}
	}
	if v := m["deadlines"]; v != nil {
		if v.kind != kObj {
			c.mismatch(v, "expected an object, found "+v.kind.String())
		} else {
			t.Deadlines = map[string]int{}
			for _, d := range v.mems {
				if x, ok := c.integer(d.val); ok {
					t.Deadlines[d.key] = x
				}
			}
		}
	}
	if v := m["inputs"]; v != nil {
		t.Inputs = c.paths(v)
	}
}

func (c *checker) benchmarks(n *node) []Benchmark {
	els, ok := c.list(n)
	if !ok {
		return nil
	}
	required := []string{"id", "function", "fixture", "fixture_digest", "checksum", "unit", "units"}
	known := append([]string{"warmup", "samples", "batch", "margin"}, required...)
	var out []Benchmark
	ids := map[string]bool{}
	for _, e := range els {
		m := c.object(e, known, required)
		if m == nil {
			continue
		}
		b := Benchmark{Warmup: 10, Samples: 100, Batch: 1}
		if v := m["id"]; v != nil {
			var ok bool
			if b.ID, ok = c.form(v, isName, "a name"); ok {
				c.unique(ids, b.ID, v, "the benchmark ID")
			}
		}
		if v := m["function"]; v != nil {
			b.Function, _ = c.form(v, isDPath, "a declaration path")
		}
		if v := m["fixture"]; v != nil {
			b.Fixture, _ = c.path(v, false)
		}
		if v := m["fixture_digest"]; v != nil {
			b.FixtureDigest, _ = c.form(v, isDigest, "a digest of the form sha256:<64 hex digits>")
		}
		if v := m["checksum"]; v != nil {
			b.Checksum, _ = c.form(v, isU64, "decimal text of 0 to 18446744073709551615")
		}
		if v := m["unit"]; v != nil {
			b.Unit, _ = c.form(v, isName, "a name")
		}
		for _, f := range []struct {
			key string
			dst *int
		}{{"units", &b.Units}, {"warmup", &b.Warmup}, {"samples", &b.Samples}, {"batch", &b.Batch}} {
			if v := m[f.key]; v != nil {
				if x, ok := c.integer(v); ok {
					*f.dst = x
				}
			}
		}
		if v := m["margin"]; v != nil {
			if v.kind != kNum {
				c.mismatch(v, "expected a number, found "+v.kind.String())
			} else if x, ok := binary64(v.s); !ok || x <= 0 {
				c.at("PLAN.0005", v, v.s+" is not a number greater than zero (J14)")
			} else {
				b.Margin = &x
			}
		}
		out = append(out, b)
	}
	return out
}

// binary64 rounds the decimal value of the JSON number s to binary64, to
// nearest with ties to even (J14, T3), and reports whether the result is
// finite. strconv.ParseFloat alone saturates a long exponent before it adds
// the position of the first significant digit, so the scale is computed
// exactly here and only a number of bounded scale reaches ParseFloat.
func binary64(s string) (float64, bool) {
	mantissa, exp, _ := strings.Cut(strings.ToLower(s), "e")
	neg := strings.HasPrefix(mantissa, "-")
	mantissa = strings.TrimPrefix(mantissa, "-")
	whole, frac, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(whole+frac, "0")
	if digits == "" {
		return 0, true
	}
	// The value is 0.<digits> * 10^scale.
	scale, ok := new(big.Int).SetString(strings.TrimPrefix(exp, "+"), 10)
	if exp == "" {
		scale, ok = new(big.Int), true
	}
	if !ok {
		return 0, false
	}
	leadingZeros := len(whole+frac) - len(digits)
	scale.Add(scale, big.NewInt(int64(len(whole)-leadingZeros)))
	switch {
	case scale.Cmp(big.NewInt(400)) > 0:
		return 0, false // at least 10^399: beyond the largest finite binary64
	case scale.Cmp(big.NewInt(-400)) < 0:
		return 0, true // below 10^-400: rounds to zero
	}
	x, err := strconv.ParseFloat("0."+digits+"e"+scale.String(), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) || math.IsInf(x, 0) {
		return 0, false
	}
	if neg {
		x = -x
	}
	return x, true
}
