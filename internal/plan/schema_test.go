package plan

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"pert/internal/targetfile"

	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/registry"
	"pert/internal/source"
)

// The schema files under schema/ encode the schema blocks of chapter 11 and
// the part of J1-J19 that a JSON Schema can express. These tests keep them
// honest against the loader: on every document that breaks no rule the files
// leave to the toolchain (schema/README.md), the files accept exactly what
// Parse and ParseLock accept, and on every document the files reject only
// what the loader rejects.

// --- a JSON Schema 2020-12 evaluator for the keywords the files use ---

// schemaKeywords are the keywords the evaluator implements; a schema file
// that uses another one fails TestSchemaKeywords.
var schemaKeywords = map[string]bool{
	"$schema": true, "$defs": true, "$ref": true, "title": true, "description": true,
	"type": true, "enum": true, "pattern": true, "not": true, "if": true, "then": true,
	"properties": true, "required": true, "additionalProperties": true, "propertyNames": true,
	"items": true, "minItems": true, "uniqueItems": true,
	"minimum": true, "maximum": true, "exclusiveMinimum": true,
}

type jsonSchema struct {
	root map[string]any
	res  map[string]*regexp.Regexp
}

func loadSchema(t *testing.T, name string) *jsonSchema {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "schema", name))
	if err != nil {
		t.Fatal(err)
	}
	v, err := decodeJSON(b)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return &jsonSchema{root: v.(map[string]any), res: map[string]*regexp.Regexp{}}
}

// decodeJSON reads one JSON value that spans b, numbers kept as text.
func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errMalformed
	}
	return v, nil
}

func rat(n json.Number) *big.Rat {
	r, ok := new(big.Rat).SetString(string(n))
	if !ok {
		panic("bad number " + string(n))
	}
	return r
}

// jsonEqual is equality of JSON values; numbers compare by value.
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		return ok && rat(x).Cmp(rat(y)) == 0
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	}
	return a == b
}

func typeIs(v any, typ string) bool {
	switch typ {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		return ok && rat(n).IsInt()
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	}
	panic("unknown type " + typ)
}

func (s *jsonSchema) valid(sch, v any) bool {
	if b, ok := sch.(bool); ok {
		return b
	}
	m := sch.(map[string]any)
	for k, kv := range m {
		if !schemaKeywords[k] {
			panic("unsupported keyword " + k)
		}
		if !s.keyword(m, k, kv, v) {
			return false
		}
	}
	return true
}

func (s *jsonSchema) keyword(m map[string]any, k string, kv, v any) bool {
	switch k {
	case "$ref":
		name, ok := strings.CutPrefix(kv.(string), "#/$defs/")
		if !ok {
			panic("unsupported $ref " + kv.(string))
		}
		def, ok := s.root["$defs"].(map[string]any)[name]
		if !ok {
			panic("unresolved $ref " + kv.(string))
		}
		return s.valid(def, v)
	case "type":
		return typeIs(v, kv.(string))
	case "enum":
		for _, e := range kv.([]any) {
			if jsonEqual(e, v) {
				return true
			}
		}
		return false
	case "pattern":
		str, ok := v.(string)
		if !ok {
			return true
		}
		re := s.res[kv.(string)]
		if re == nil {
			re = regexp.MustCompile(kv.(string))
			s.res[kv.(string)] = re
		}
		return re.MatchString(str)
	case "not":
		return !s.valid(kv, v)
	case "if":
		if s.valid(kv, v) {
			if th, ok := m["then"]; ok {
				return s.valid(th, v)
			}
		}
		return true
	case "properties":
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		for name, sub := range kv.(map[string]any) {
			if x, ok := obj[name]; ok && !s.valid(sub, x) {
				return false
			}
		}
		return true
	case "required":
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		for _, name := range kv.([]any) {
			if _, ok := obj[name.(string)]; !ok {
				return false
			}
		}
		return true
	case "additionalProperties":
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		props, _ := m["properties"].(map[string]any)
		for name, x := range obj {
			if _, ok := props[name]; !ok && !s.valid(kv, x) {
				return false
			}
		}
		return true
	case "propertyNames":
		obj, ok := v.(map[string]any)
		if !ok {
			return true
		}
		for name := range obj {
			if !s.valid(kv, name) {
				return false
			}
		}
		return true
	case "items":
		arr, ok := v.([]any)
		if !ok {
			return true
		}
		for _, x := range arr {
			if !s.valid(kv, x) {
				return false
			}
		}
		return true
	case "minItems":
		arr, ok := v.([]any)
		return !ok || big.NewRat(int64(len(arr)), 1).Cmp(rat(kv.(json.Number))) >= 0
	case "uniqueItems":
		arr, ok := v.([]any)
		if !ok || kv != true {
			return true
		}
		for i := range arr {
			for j := i + 1; j < len(arr); j++ {
				if jsonEqual(arr[i], arr[j]) {
					return false
				}
			}
		}
		return true
	case "minimum", "maximum", "exclusiveMinimum":
		n, ok := v.(json.Number)
		if !ok {
			return true
		}
		c := rat(n).Cmp(rat(kv.(json.Number)))
		return k == "minimum" && c >= 0 || k == "maximum" && c <= 0 || k == "exclusiveMinimum" && c > 0
	}
	return true // annotations, $schema, $defs and then
}

// --- the loader side ---

type subject struct {
	name   string // the schema file
	isPlan bool
}

var (
	planSubject = subject{"plan-1.0.schema.json", true}
	lockSubject = subject{"lock-1.0.schema.json", false}
)

func (sub subject) load(src []byte) []diag.Occurrence {
	f := &source.File{Path: "app/build.plan.json", Bytes: src}
	if sub.isPlan {
		_, ds := Parse(f)
		return ds
	}
	f.Path = "build.lock.json"
	_, ds := ParseLock(f)
	return ds
}

// unclaimed reports whether a document breaks a rule that the schema files
// leave to the toolchain and that a decoded value still shows: the
// uniqueness of product names (J6), target IDs (G4), compile fixture paths
// (J21) and benchmark IDs (J13).
func unclaimed(v any) bool {
	top, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for _, c := range []struct{ list, key string }{
		{"products", "name"}, {"targets", "id"}, {"compile_fixtures", "path"}, {"benchmarks", "id"},
	} {
		arr, _ := top[c.list].([]any)
		seen := map[string]bool{}
		for _, e := range arr {
			o, _ := e.(map[string]any)
			if s, ok := o[c.key].(string); ok {
				if seen[s] {
					return true
				}
				seen[s] = true
			}
		}
	}
	return false
}

// agree checks one document. The floors of J7 (PLAN.0012) are left to the
// toolchain and do not count as a rejection here.
func agree(t *testing.T, s *jsonSchema, sub subject, label string, src []byte) {
	t.Helper()
	ds := sub.load(src)
	v, err := decodeJSON(src)
	if err != nil {
		if len(ds) == 0 {
			t.Errorf("%s: not JSON, yet the loader accepts it", label)
		}
		return
	}
	free := true // the document breaks no rule left to the toolchain
	rejects := false
	for _, d := range ds {
		switch d.Code {
		case "PLAN.0001", "PLAN.0002":
			free = false
		case "PLAN.0012":
		default:
			rejects = true
		}
	}
	if unclaimed(v) {
		free = false
	}
	ok := s.valid(s.root, v)
	switch {
	case !ok && len(ds) == 0:
		t.Errorf("%s: the schema rejects what the loader accepts:\n%s", label, src)
	case free && ok == rejects:
		t.Errorf("%s: schema valid=%v, loader %s:\n%s", label, ok, codes(ds), src)
	}
}

// --- the corpus ---

// TestSchemaFixtures checks every plan and lock file under internal/.
func TestSchemaFixtures(t *testing.T) {
	plan, lock := loadSchema(t, planSubject.name), loadSchema(t, lockSubject.name)
	n := 0
	err := filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		var s *jsonSchema
		var sub subject
		switch d.Name() {
		case "build.plan.json":
			s, sub = plan, planSubject
		case "build.lock.json":
			s, sub = lock, lockSubject
		default:
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		agree(t, s, sub, p, b)
		n++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 50 {
		t.Errorf("found %d plan and lock files; the walk missed testdata", n)
	}
}

const fullLock = `{
  "schema": "1.0",
  "toolchains": {"stable": {"version": "0.1 (dev)", "components": {"compiler": "` + dA + `", "linker-x": "` + dA + `"}}},
  "targets": {"aarch64-apple-darwin": {"descriptor": "` + dA + `"},
              "x86_64-unknown-linux-gnu": {"descriptor": "` + dA + `"}},
  "dependencies": {"util": {"path": "../util", "digest": "` + dA + `"}},
  "bindings": {"app/b/c.bind": "` + dA + `"}
}`

// fullPlan adds a darwin target and a second compile fixture to full.
var fullPlan = strings.Replace(full, `{"id":"x86_64-pc-windows-msvc"}`,
	`{"id":"x86_64-pc-windows-msvc","features":["sse4_2"]},{"id":"aarch64-apple-darwin","min_os":"14"}`, 1)

var stringProbes = []string{
	"", "x", "a", "A", "a1", "1a", "a-b", "a_b", "_", "_a", "fn", "Fn", "write", "writer",
	"a::b", "a::b::c", "a::", "::a", "a::fn", "a::_", "a:b",
	"1.0", "01.00", "1.00", "1.1", "2.0", "1", "1.", ".1", "13.0", "5.15", "2.35", "10.0.19041", "99.1.2", "1.a",
	".", "..", "a/b", "a//b", "/a", "a/", "./a", "a/.", "a/..", "../a", "../../a", "../..", "..a", "...", ".a", "a.",
	"a\u0085b", "a\u007fb", "a\u001fb", "a\u00a0b", "a b", "a\\b", "\u00e9", "a\U0001F600",
	"sha256:" + strings.Repeat("0a", 32), "sha256:" + strings.Repeat("0A", 32), "sha256:" + strings.Repeat("a", 63),
	"sha1:" + strings.Repeat("a", 64),
	"PLAN.0001", "TOOL.9999", "NOPE.0001", "PLAN.001", "plan.0001", "PLAN.00010",
	"aarch64-apple-darwin", "x86_64-unknown-linux-gnu", "x86_64-pc-windows-msvc", "x86",
	"0", "01", "18446744073709551615", "18446744073709551616", "18446744073709551599", "99999999999999999999",
	"9223372036854775808", "100000000000000000000",
	"executable", "static_library", "library", "src",
}

var valueProbes = func() []any {
	out := []any{nil, true, false, []any{}, map[string]any{}, []any{"a"}, map[string]any{"a": "b"},
		json.Number("0"), json.Number("1"), json.Number("-1"), json.Number("1.5"), json.Number("0.5"),
		json.Number("2147483647"), json.Number("2147483648")}
	for _, s := range stringProbes {
		out = append(out, s)
	}
	return out
}()

func clone(v any) any {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, e := range x {
			m[k] = clone(e)
		}
		return m
	case []any:
		a := make([]any, len(x))
		for i, e := range x {
			a[i] = clone(e)
		}
		return a
	}
	return v
}

// mutants returns copies of v, each changed once below its top: a member
// or element removed, added, renamed, duplicated or replaced by a probe.
func mutants(v any) []any {
	var out []any
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		add := clone(x).(map[string]any)
		add["zz"] = "x"
		out = append(out, add)
		for _, k := range keys {
			del := clone(x).(map[string]any)
			delete(del, k)
			out = append(out, del)
			for _, p := range stringProbes {
				if _, ok := x[p]; ok {
					continue
				}
				ren := clone(x).(map[string]any)
				ren[p] = ren[k]
				delete(ren, k)
				out = append(out, ren)
			}
			for _, p := range valueProbes {
				rep := clone(x).(map[string]any)
				rep[k] = clone(p)
				out = append(out, rep)
			}
			for _, m := range mutants(x[k]) {
				rep := clone(x).(map[string]any)
				rep[k] = m
				out = append(out, rep)
			}
		}
	case []any:
		for i := range x {
			del := append(clone(x).([]any)[:i:i], clone(x).([]any)[i+1:]...)
			out = append(out, del, append(clone(x).([]any), clone(x[i])))
			for _, p := range valueProbes {
				rep := clone(x).([]any)
				rep[i] = clone(p)
				out = append(out, rep)
			}
			for _, m := range mutants(x[i]) {
				rep := clone(x).([]any)
				rep[i] = m
				out = append(out, rep)
			}
		}
	}
	return out
}

func encode(t *testing.T, v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestSchemaMutants compares the schema files with the loader on every
// single change of a full plan, a minimal plan and a full lock.
func TestSchemaMutants(t *testing.T) {
	plan, lock := loadSchema(t, planSubject.name), loadSchema(t, lockSubject.name)
	for _, c := range []struct {
		s    *jsonSchema
		sub  subject
		base string
	}{
		{plan, planSubject, fullPlan},
		{plan, planSubject, `{` + base + `,` + tgt + `}`},
		{plan, planSubject, `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_libc":"2.36"}]}`},
		{lock, lockSubject, fullLock},
	} {
		v, err := decodeJSON([]byte(c.base))
		if err != nil {
			t.Fatal(err)
		}
		if ds := c.sub.load([]byte(c.base)); len(ds) != 0 || !c.s.valid(c.s.root, v) {
			t.Fatalf("base not valid: %v\n%s", ds, c.base)
		}
		for _, m := range mutants(v) {
			agree(t, c.s, c.sub, c.sub.name+" mutant", encode(t, m))
		}
	}
}

// TestSchemaLeavesToToolchain pins the rules that schema/README.md lists as
// left to the toolchain: the loader rejects each case and the files accept it.
func TestSchemaLeavesToToolchain(t *testing.T) {
	plan, lock := loadSchema(t, planSubject.name), loadSchema(t, lockSubject.name)
	ok := `{` + base + `,` + tgt
	d := `"fixture_digest":"sha256:` + strings.Repeat("a", 64) + `"`
	bench := `{"id":"b","function":"app::f","fixture":"x",` + d + `,"checksum":"0","unit":"u","units":1}`
	cases := []struct {
		s    *jsonSchema
		sub  subject
		name string
		src  string
	}{
		{plan, planSubject, "J1 repeated key", `{` + base + `,` + tgt + `,"package":"app"}`},
		{lock, lockSubject, "J1 repeated key", strings.Replace(minLock, `"targets":{}`, `"targets":{},"targets":{}`, 1)},
		{plan, planSubject, "int with a fraction", ok + `,"tests":{"max_parallel":1.0}}`},
		{plan, planSubject, "int with an exponent", ok + `,"tests":{"deadline_ms":1e3}}`},
		{plan, planSubject, "J14 margin rounding to zero", ok + `,"benchmarks":[` + strings.Replace(bench, `}`, `,"margin":1e-999}`, 1) + `]}`},
		{plan, planSubject, "J14 margin rounding to infinity", ok + `,"benchmarks":[` + strings.Replace(bench, `}`, `,"margin":1e999}`, 1) + `]}`},
		{plan, planSubject, "G4 repeated target", `{` + base + `,"targets":[{"id":"aarch64-apple-darwin"},{"id":"aarch64-apple-darwin"}]}`},
		{plan, planSubject, "J6 repeated product name", ok + `,"products":[{"kind":"executable","name":"a","entry":"app"},{"kind":"static_library","name":"a","entry":"app::b"}]}`},
		{plan, planSubject, "J21 repeated compile fixture", ok + `,"compile_fixtures":[{"path":"a"},{"path":"a","spanless":[]}]}`},
		{plan, planSubject, "J13 repeated benchmark ID", ok + `,"benchmarks":[` + bench + `,` + strings.Replace(bench, `"units":1`, `"units":2`, 1) + `]}`},
		{plan, planSubject, "J7 min_os floor", `{` + base + `,"targets":[{"id":"x86_64-pc-windows-msvc","min_os":"10.0.19040"}]}`},
		{plan, planSubject, "J7 min_libc floor", `{` + base + `,"targets":[{"id":"x86_64-unknown-linux-gnu","min_libc":"2.9"}]}`},
	}
	for _, c := range cases {
		v, err := decodeJSON([]byte(c.src))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if ds := c.sub.load([]byte(c.src)); len(ds) == 0 {
			t.Errorf("%s: the loader accepts it", c.name)
		}
		if !c.s.valid(c.s.root, v) {
			t.Errorf("%s: the schema rejects it", c.name)
		}
	}
}

// TestSchemaKeywords checks that the files use only the keywords the
// evaluator implements and that each table they copy matches the source.
func TestSchemaKeywords(t *testing.T) {
	plan, lock := loadSchema(t, planSubject.name), loadSchema(t, lockSubject.name)
	var walk func(where string, v any)
	walk = func(where string, v any) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		for k, kv := range m {
			if !schemaKeywords[k] {
				t.Errorf("%s: keyword %q", where, k)
			}
			switch k {
			case "properties", "$defs":
				for name, sub := range kv.(map[string]any) {
					walk(where+"/"+k+"/"+name, sub)
				}
			case "not", "if", "then", "additionalProperties", "propertyNames", "items":
				walk(where+"/"+k, kv)
			case "pattern":
				p := kv.(string)
				if _, err := regexp.Compile(p); err != nil {
					t.Errorf("%s: %v", where, err)
				}
				// The subset of ECMA-262 that RE2 reads the same way.
				for _, bad := range []string{`(?`, `\d`, `\w`, `\s`, `\b`, `\u`, `\x`} {
					if strings.Contains(p, bad) {
						t.Errorf("%s: pattern uses %s", where, bad)
					}
				}
			}
		}
	}
	walk(planSubject.name, plan.root)
	walk(lockSubject.name, lock.root)

	pd := plan.root["$defs"].(map[string]any)
	for name, def := range lock.root["$defs"].(map[string]any) {
		if !reflect.DeepEqual(def, pd[name]) {
			t.Errorf("$defs/%s differs between the plan and the lock schema", name)
		}
	}
	var ids []string
	for _, e := range pd["target-id"].(map[string]any)["enum"].([]any) {
		ids = append(ids, e.(string))
	}
	sort.Strings(ids)
	if want := targetfile.IDs(); !reflect.DeepEqual(ids, want) {
		t.Errorf("target IDs %v, want %v", ids, want)
	}
	p := pd["code"].(map[string]any)["pattern"].(string)
	doms := strings.Split(strings.TrimSuffix(strings.TrimPrefix(p, "^("), `)\.[0-9]{4}$`), "|")
	if !reflect.DeepEqual(doms, registry.Domains) {
		t.Errorf("code domains %v, want %v", doms, registry.Domains)
	}
	// S2, J1: each exclusion is exactly "_" and the lexer's reserved
	// words, and every reserved word is rejected as a name and as a
	// path segment.
	excluded := append([]string{"_"}, lex.ReservedWords()...)
	var words []string
	for _, w := range pd["ident"].(map[string]any)["not"].(map[string]any)["enum"].([]any) {
		words = append(words, w.(string))
	}
	sort.Strings(words)
	if !slices.Equal(words, excluded) {
		t.Errorf("ident excludes %v, want %v", words, excluded)
	}
	for _, def := range []string{"mpath", "dpath"} {
		p := pd[def].(map[string]any)["not"].(map[string]any)["pattern"].(string)
		words := strings.Split(strings.TrimSuffix(strings.TrimPrefix(p, "(^|::)("), ")(::|$)"), "|")
		sort.Strings(words)
		if !slices.Equal(words, excluded) {
			t.Errorf("%s excludes %v, want %v", def, words, excluded)
		}
	}
	for _, w := range excluded {
		for def, v := range map[string]string{"ident": w, "mpath": "app::" + w, "dpath": "app::" + w} {
			if plan.valid(pd[def], v) {
				t.Errorf("%s accepts %q", def, v)
			}
		}
	}
}
