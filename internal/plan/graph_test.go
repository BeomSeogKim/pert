package plan

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pert/internal/diag"
)

const linuxGraphTarget = `"targets":[{"id":"x86_64-unknown-linux-gnu"}]`

func graphPlan(name, fields string) string {
	return `{"schema":"1.0","package":"` + name + `","toolchain":"local",` + fields + `}`
}

func graphPackage(t *testing.T, dir, plan string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build.plan.json"), []byte(plan), 0o644); err != nil {
		t.Fatal(err)
	}
}

func graphRoot(t *testing.T, fields string) *Plan {
	t.Helper()
	p, ds := parse(graphPlan("app", fields))
	if len(ds) != 0 {
		t.Fatal(ds)
	}
	return p
}

func assertGraphFailure(t *testing.T, p *Plan, root, outcome, wantCodes string) {
	t.Helper()
	packages, got, ds := ResolveGraph(p, root)
	if len(packages) != 0 || got != outcome || codes(ds) != wantCodes {
		t.Fatalf("ResolveGraph = %v, %q, %v; want %q, %s", packages, got, ds, outcome, wantCodes)
	}
}

func TestGraphDiamond(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	const rootTarget = `"targets":[{"id":"x86_64-unknown-linux-gnu","min_libc":"2.36"}]`
	p := graphRoot(t, rootTarget+`,"dependencies":{"right":{"path":"../right"},"left":{"path":"vendor/left"}}`)
	graphPackage(t, filepath.Join(root, "vendor/left"), graphPlan("left", linuxGraphTarget+`,"dependencies":{"shared":{"path":"../../../shared"}}`))
	graphPackage(t, filepath.Join(base, "right"), graphPlan("right", linuxGraphTarget+`,"dependencies":{"shared":{"path":"../shared"}}`))
	graphPackage(t, filepath.Join(base, "shared"), graphPlan("shared", rootTarget+`,"bindings":["include/api.bind"]`))
	absolute, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		packages, outcome, ds := ResolveGraph(p, root)
		if outcome != "" || len(ds) != 0 {
			t.Fatalf("ResolveGraph = %q, %v", outcome, ds)
		}
		want := []string{"app=.", "left=vendor/left", "right=../right", "shared=../shared"}
		var got []string
		for _, pkg := range packages {
			got = append(got, pkg.Plan.Package+"="+pkg.RelativePath)
			if pkg.Dir != filepath.Join(absolute, filepath.FromSlash(pkg.RelativePath)) {
				t.Errorf("%s has directory %s", pkg.Plan.Package, pkg.Dir)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order and paths = %v; want %v", got, want)
		}
		if packages[0].Plan != p || !reflect.DeepEqual(packages[3].Plan.Bindings, []string{"include/api.bind"}) {
			t.Fatalf("plans lost graph inputs: %+v", packages)
		}
	}
}

func TestGraphAncestorLockPath(t *testing.T) {
	cases := []struct {
		name, root, wantPath, bridgePath string
	}{
		{"direct", "parent/apps/app", "../../../parent", ""},
		{"transitive", "parent/apps/app", "../../../parent", "../../../../../parent"},
		{"immediate ancestor", "parent/app", "../../parent", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			root, ancestor := filepath.Join(base, tc.root), filepath.Join(base, "parent")
			graphPackage(t, root, graphPlan("app", linuxGraphTarget))
			graphPackage(t, ancestor, graphPlan("ancestor", linuxGraphTarget))
			edges := `"ancestor":{"path":"` + tc.wantPath + `"}`
			count := 2
			if tc.bridgePath != "" {
				edges = `"bridge":{"path":"vendor/bridge"}`
				graphPackage(t, filepath.Join(root, "vendor/bridge"), graphPlan("bridge",
					linuxGraphTarget+`,"dependencies":{"ancestor":{"path":"`+tc.bridgePath+`"}}`))
				count++
			}
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{`+edges+`}`)
			packages, outcome, ds := ResolveGraph(p, root)
			if len(packages) != count || outcome != "" || len(ds) != 0 {
				t.Fatalf("ResolveGraph = %v, %q, %v", packages, outcome, ds)
			}
			pkg := packages[1]
			if pkg.Plan.Package != "ancestor" {
				t.Fatalf("got package %q; want ancestor", pkg.Plan.Package)
			}
			if !isDepPath(pkg.RelativePath) || pkg.RelativePath != tc.wantPath {
				t.Errorf("lock path %q is not the expected dep-path %q", pkg.RelativePath, tc.wantPath)
			}
			info, err := os.Stat(ancestor)
			if err != nil {
				t.Fatal(err)
			}
			fromRoot := filepath.Join(root, filepath.FromSlash(pkg.RelativePath))
			for _, dir := range []string{pkg.Dir, fromRoot} {
				got, err := os.Stat(dir)
				if err != nil {
					t.Fatal(err)
				}
				if !os.SameFile(info, got) {
					t.Errorf("%q does not identify ancestor directory %q", dir, ancestor)
				}
			}
		})
	}
}

func TestGraphIdentity(t *testing.T) {
	cases := []struct {
		name, edges, depName, depEdges, diagnostic string
	}{
		{"mismatch", `"alias":{"path":"dep"}`, "dep", "", "PLAN.0009"},
		{"directory alias", `"dep":{"path":"dep"},"other":{"path":"dep"}`, "dep", "", "PLAN.0009"},
		{"same name at two directories", `"dep":{"path":"dep"},"other":{"path":"other"}`, "dep", "", "PLAN.0009"},
		{"cycle to root", `"dep":{"path":"dep"}`, "dep", `,"dependencies":{"app":{"path":"../../app"}}`, "PLAN.0010"},
		{"cycle among dependencies", `"dep":{"path":"dep"}`, "dep", `,"dependencies":{"dep":{"path":"../dep"}}`, "PLAN.0010"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "app")
			graphPackage(t, filepath.Join(root, "dep"), graphPlan(tc.depName, linuxGraphTarget+tc.depEdges))
			if tc.name == "same name at two directories" {
				graphPackage(t, filepath.Join(root, "other"), graphPlan("other", linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"}}`))
				graphPackage(t, filepath.Join(root, "other/dep"), graphPlan("dep", linuxGraphTarget))
			}
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{`+tc.edges+`}`)
			assertGraphFailure(t, p, root, "invalid_invocation", tc.diagnostic)
		})
	}
}

func TestGraphReservedNames(t *testing.T) {
	for _, name := range []string{"target", "thread"} {
		for _, src := range []string{
			graphPlan(name, linuxGraphTarget),
			graphPlan("app", linuxGraphTarget+`,"dependencies":{"`+name+`":{"path":"dep"}}`),
		} {
			_, ds := parse(src)
			if len(ds) != 1 || ds[0].Code != "PLAN.0005" {
				t.Fatalf("Parse(%s) = %v; want PLAN.0005", src, ds)
			}
			s := ds[0].Span.(diag.Span)
			if got := src[s.Start:s.End]; got != `"`+name+`"` {
				t.Errorf("reserved-name span = %q", got)
			}
		}
		root := t.TempDir()
		graphPackage(t, filepath.Join(root, "dep"), graphPlan(name, linuxGraphTarget))
		p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"}}`)
		assertGraphFailure(t, p, root, "invalid_invocation", "PLAN.0005")
	}
}

func TestGraphTargets(t *testing.T) {
	const rootTargets = `"targets":[{"id":"x86_64-unknown-linux-gnu","min_os":"5.15.1","min_libc":"2.36","features":["avx2","bmi2"]}]`
	cases := []struct{ name, targets, code string }{
		{"missing target", `{"id":"aarch64-apple-darwin"}`, "PLAN.0011"},
		{"higher OS floor", `{"id":"x86_64-unknown-linux-gnu","min_os":"5.15.2"}`, "PLAN.0012"},
		{"higher libc floor", `{"id":"x86_64-unknown-linux-gnu","min_libc":"2.36.1"}`, "PLAN.0012"},
		{"extra feature", `{"id":"x86_64-unknown-linux-gnu","features":["avx"]}`, "PLAN.0012"},
		{"compatible", `{"id":"x86_64-unknown-linux-gnu","min_os":"5.15.01.0","features":["bmi2"]},{"id":"aarch64-apple-darwin"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			graphPackage(t, filepath.Join(root, "dep"), graphPlan("dep", `"targets":[`+tc.targets+`]`))
			p := graphRoot(t, rootTargets+`,"dependencies":{"dep":{"path":"dep"}}`)
			if tc.code != "" {
				assertGraphFailure(t, p, root, "invalid_invocation", tc.code)
			} else if pkgs, outcome, ds := ResolveGraph(p, root); len(pkgs) != 2 || outcome != "" || len(ds) != 0 {
				t.Fatalf("ResolveGraph = %v, %q, %v", pkgs, outcome, ds)
			}
		})
	}
}

func TestGraphOverlap(t *testing.T) {
	cases := []struct{ name, rootDir, depPath, rootFields, depFields, depSource string }{
		{"package below source", "app", "src/dep", "", "", "src"},
		{"package equals source", "app", "src", "", "", "src"},
		{"package below rule fixture", "app", "fixtures/pass/dep", `,"fixtures":{"r":{"pass":"fixtures/pass","fail":"fixtures/fail","witness":"w"}}`, "", "src"},
		{"package equals compile fixture", "app", "fixtures/dep", `,"compile_fixtures":[{"path":"fixtures/dep"}]`, "", "src"},
		{"dependency source contains root package", "parent/apps/app", "../../../parent", "", `,"source_root":"apps"`, "apps"},
		{"source below source", "parent/apps/app", "../../../parent", "", `,"source_root":"apps/app/src/sub"`, "apps/app/src/sub"},
		{"source above fixture", "app", "vendor", `,"compile_fixtures":[{"path":"vendor/src/case"}]`, "", "src"},
		{"source below fixture", "app", "vendor", `,"compile_fixtures":[{"path":"vendor/src"}]`, "", "src"},
		{"fixture in dependency overlaps root source", "parent/apps/app", "../../../parent", "", `,"compile_fixtures":[{"path":"apps/app/src/case"}]`, "src"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), tc.rootDir)
			dep := filepath.Join(root, tc.depPath)
			graphPackage(t, dep, graphPlan("dep", linuxGraphTarget+tc.depFields))
			if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dep, tc.depSource), 0o755); err != nil {
				t.Fatal(err)
			}
			p := graphRoot(t, linuxGraphTarget+tc.rootFields+`,"dependencies":{"dep":{"path":"`+tc.depPath+`"}}`)
			assertGraphFailure(t, p, root, "invalid_invocation", "PLAN.0008")
		})
	}
}

func TestGraphOverlapWithRootSpellingAlias(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	graphPackage(t, filepath.Join(root, "src/dep"), graphPlan("dep", linuxGraphTarget))
	alias := filepath.Join(base, "APP")
	if _, err := os.Stat(alias); os.IsNotExist(err) {
		t.Skip("filesystem requires exact case for the caller's root directory")
	} else if err != nil {
		t.Fatal(err)
	}
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"../app/src/dep"}}`)
	assertGraphFailure(t, p, alias, "invalid_invocation", "PLAN.0008")
}

func TestGraphIgnoredFields(t *testing.T) {
	const ignored = `,"toolchain":"Not a root toolchain",
	  "products":[{"kind":"other","name":"!","entry":"?"},{"kind":"other","name":"!","entry":"?"}],
	  "policy":["absent.rules","absent.rules","../unused"],
	  "fixtures":{"unbound":{"pass":"absent/pass","fail":"absent/fail","witness":"!"}},
	  "compile_fixtures":[{"path":"absent/compile","spanless":[{"code":"unused"}]}],
	  "tests":{"max_parallel":0,"inputs":["missing"]},
	  "benchmarks":[{"id":"!","function":"?","fixture":"../not-read","fixture_digest":"unused","checksum":"-1","unit":"!","units":0,"margin":-1}]`
	const valid = `{"schema":"1.0","package":"dep",` + linuxGraphTarget + ignored + `}`
	cases := []struct{ name, src, code string }{
		{"ignored values", valid, ""},
		{"wrong type", strings.Replace(valid, `"policy":[`, `"policy":[3,`, 1), "PLAN.0005"},
		{"unknown nested key", strings.Replace(valid, `"kind":"other"`, `"extra":1,"kind":"other"`, 1), "PLAN.0003"},
		{"duplicate nested key", strings.Replace(valid, `"kind":"other"`, `"kind":"other","kind":"other"`, 1), "PLAN.0002"},
		{"null in ignored field", strings.Replace(valid, `"margin":-1`, `"margin":null`, 1), "PLAN.0005"},
		{"unsupported schema", strings.Replace(valid, `"1.0"`, `"1.1"`, 1), "PLAN.0006"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			graphPackage(t, filepath.Join(root, "dep"), tc.src)
			p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"}}`)
			if tc.code != "" {
				assertGraphFailure(t, p, root, "invalid_invocation", tc.code)
			} else if pkgs, outcome, ds := ResolveGraph(p, root); len(pkgs) != 2 || outcome != "" || len(ds) != 0 {
				t.Fatalf("ResolveGraph = %v, %q, %v", pkgs, outcome, ds)
			}
		})
	}
}

func TestGraphPinInputs(t *testing.T) {
	for _, input := range []string{"parent", "parent/dep", "parent/dep/build.plan.json", "parent/dep/src"} {
		for _, action := range []string{"remove", "rename-case", "wrong-kind", "symlink"} {
			t.Run(input+"/"+action, func(t *testing.T) {
				base := t.TempDir()
				root, dep := filepath.Join(base, "app"), filepath.Join(base, "parent/dep")
				if err := os.Mkdir(root, 0o755); err != nil {
					t.Fatal(err)
				}
				graphPackage(t, dep, graphPlan("dep", linuxGraphTarget))
				pin := filepath.Join(base, input)
				moved := filepath.Join(base, "moved")
				if err := os.Rename(pin, moved); err != nil {
					t.Fatal(err)
				}
				code := "PLAN.0020"
				var err error
				switch action {
				case "rename-case":
					err = os.Rename(moved, filepath.Join(filepath.Dir(pin), strings.ToUpper(filepath.Base(pin))))
				case "wrong-kind":
					code = "PLAN.0008"
					if strings.HasSuffix(input, "build.plan.json") {
						err = os.Mkdir(pin, 0o755)
					} else {
						err = os.WriteFile(pin, nil, 0o644)
					}
				case "symlink":
					code = "PLAN.0008"
					err = os.Symlink(moved, pin)
				}
				if err != nil {
					t.Fatal(err)
				}
				p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"../parent/dep"}}`)
				assertGraphFailure(t, p, root, "missing_prerequisite", code)
			})
		}
	}
}

func TestGraphInvalidTakesPrecedence(t *testing.T) {
	root := t.TempDir()
	graphPackage(t, filepath.Join(root, "wrong"), graphPlan("mismatch", linuxGraphTarget))
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"absent":{"path":"absent"},"wrong":{"path":"wrong"}}`)
	assertGraphFailure(t, p, root, "invalid_invocation", "PLAN.0009 PLAN.0020")
	_, ds := parse(graphPlan("app", linuxGraphTarget+`,"dependencies":{"dep":{"path":"vendor/../dep"}}`))
	if got := codes(ds); got != "PLAN.0008" {
		t.Fatalf("interior .. diagnostics = %q", got)
	}
}
