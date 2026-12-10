package plan

import (
	"sort"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

func parse(s string) (*Plan, []diag.Occurrence) {
	return Parse(&source.File{Path: "app/build.plan.json", Bytes: []byte(s)})
}

func codes(ds []diag.Occurrence) string {
	var c []string
	for _, d := range ds {
		c = append(c, d.Code)
	}
	sort.Strings(c)
	return strings.Join(c, " ")
}

const milestone = `{
  "schema": "1.0",
  "package": "app",
  "source_root": "src",
  "products": [
    { "kind": "static_library", "name": "record",
      "entry": "app::os::decoder_abi" }
  ],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone",
  "policy": ["rules/decoder.rules"],
  "fixtures": {
    "layers": { "pass": "fixtures/layers/pass",
                "fail": "fixtures/layers/fail", "witness": "bad_import" },
    "hot":    { "pass": "fixtures/hot/pass",
                "fail": "fixtures/hot/fail", "witness": "missing_contract" },
    "trust":  { "pass": "fixtures/trust/pass",
                "fail": "fixtures/trust/fail", "witness": "trusted_site" }
  }
}`

func TestMilestonePlan(t *testing.T) {
	p, ds := parse(milestone)
	if len(ds) != 0 || p == nil {
		t.Fatalf("diags: %v", ds)
	}
	if p.Package != "app" || p.SourceRoot != "src" || p.Toolchain != "milestone" ||
		len(p.Products) != 1 || p.Products[0] != (Product{"static_library", "record", "app::os::decoder_abi"}) ||
		len(p.Targets) != 1 || p.Targets[0].ID != "aarch64-apple-darwin" || p.Targets[0].MinOS != "13.0" ||
		len(p.Policy) != 1 || p.Fixtures["hot"].Witness != "missing_contract" ||
		p.Tests.MaxParallel != 1 || p.Tests.DeadlineMS != 10000 {
		t.Errorf("plan: %+v", p)
	}
}

func TestDefaults(t *testing.T) {
	p, ds := parse(`{"schema":"1.0","package":"app","targets":[{"id":"x86_64-unknown-linux-gnu"},{"id":"aarch64-apple-darwin"}],"toolchain":"m"}`)
	if len(ds) != 0 || p.SourceRoot != "src" || p.Targets[0].MinOS != "5.15" ||
		p.Targets[0].MinLibc != "2.35" || p.Targets[1].MinOS != "13.0" || p.Targets[1].MinLibc != "" {
		t.Errorf("plan: %+v, diags %v", p, ds)
	}
}

const base = `"schema":"1.0","package":"app","toolchain":"m"`
const tgt = `"targets":[{"id":"aarch64-apple-darwin"}]`

func TestErrors(t *testing.T) {
	cases := []struct{ src, want string }{
		{"\xEF\xBB\xBF{" + base + "," + tgt + "}", "PLAN.0001"},
		{`[]`, "PLAN.0001"},
		{`{"schema":`, "PLAN.0001"},
		{`{"schema":"1.0","schema":"1.0","package":"app","toolchain":"m",` + tgt + `}`, "PLAN.0002"},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","id":"aarch64-apple-darwin"}]}`, "PLAN.0002"},
		{`{` + base + `,` + tgt + `,"extra":1}`, "PLAN.0003"},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_libc":"2.35"}]}`, "PLAN.0003"},
		{`{"schema":"1.0","package":"app",` + tgt + `}`, "PLAN.0004"},
		{`{"schema":"1.0","package":null,"toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{`{"schema":"1.0","package":"1app","toolchain":"m",` + tgt + `}`, "PLAN.0005"},
		{`{` + base + `,"targets":[]}`, "PLAN.0005"},
		{`{` + base + `,"targets":[{"id":"riscv64-linux"}]}`, "PLAN.0005"},
		{`{` + base + `,` + tgt + `,"products":[{"kind":"dylib","name":"r","entry":"app::x"}]}`, "PLAN.0005"},
		{`{"bogus":1,"schema":"2.0"}`, "PLAN.0006"},
		{`{"schema":"1.1",` + `"package":"app","toolchain":"m",` + tgt + `}`, "PLAN.0006"},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin"},{"id":"aarch64-apple-darwin"}]}`, "PLAN.0007"},
		{`{` + base + `,` + tgt + `,"policy":["r.rules","r.rules"]}`, "PLAN.0007"},
		{`{` + base + `,` + tgt + `,"products":[{"kind":"executable","name":"r","entry":"app::a"},{"kind":"static_library","name":"r","entry":"app::b"}]}`, "PLAN.0007"},
		{`{` + base + `,` + tgt + `,"source_root":"../src"}`, "PLAN.0008"},
		{`{` + base + `,` + tgt + `,"policy":["a//b.rules"]}`, "PLAN.0008"},
		{`{` + base + `,` + tgt + `,"policy":["a/./b.rules"]}`, "PLAN.0008"},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_os":"12.6"}]}`, "PLAN.0012"},
		{`{` + base + `,"targets":[{"id":"aarch64-apple-darwin","min_os":"13"}]}`, ""}, // J7: "13" reads as 13.0, not below the floor
		{`{"schema":"1.0","package":"1app",` + tgt + `,"extra":1}`, "PLAN.0003 PLAN.0004 PLAN.0005"},
	}
	for _, c := range cases {
		_, ds := parse(c.src)
		if got := codes(ds); got != c.want {
			t.Errorf("%s\n got  %s\n want %s", c.src, got, c.want)
		}
	}
}

func TestSpan(t *testing.T) {
	_, ds := parse(`{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"m","extra":1}`)
	if len(ds) != 1 || ds[0].Span != (diag.Span{Path: "app/build.plan.json", Start: 90, End: 97}) ||
		ds[0].At != "app/build.plan.json:1:91" {
		t.Errorf("got %+v", ds)
	}
}
