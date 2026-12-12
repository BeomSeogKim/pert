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
			g := ResolveGraphEvidence(p, root, GraphPins)
			written, gaps := g.WriterPackages()
			if len(written) != count || len(gaps) != 0 || written[1].RelativePath != tc.wantPath {
				t.Errorf("exact ancestor writer packages = %v, gaps %v", written, gaps)
			}
			l := evidenceLock(t, lockDep("ancestor", tc.wantPath), "")
			if outcome, ds := CheckDependencyLockPaths(l, g); outcome != "" || len(ds) != 0 {
				t.Errorf("ancestor lock verification = %q, %v", outcome, ds)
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

func TestGraphEvidenceFrontier(t *testing.T) {
	for _, open := range []bool{true, false} {
		t.Run(map[bool]string{true: "unread child", false: "closed"}[open], func(t *testing.T) {
			root := t.TempDir()
			graphPackage(t, filepath.Join(root, "relay"), graphPlan("relay", linuxGraphTarget+
				`,"dependencies":{"dep":{"path":"../available"}}`))
			fields := linuxGraphTarget + `,"bindings":["dep.bind"]`
			if open {
				fields += `,"dependencies":{"child":{"path":"child"}}`
			}
			graphPackage(t, filepath.Join(root, "available"), graphPlan("dep", fields))
			p := graphRoot(t, linuxGraphTarget+
				`,"dependencies":{"dep":{"path":"unavailable"},"relay":{"path":"relay"}}`)

			g := ResolveGraphEvidence(p, root, GraphPins)
			wantCodes := "PLAN.0020"
			if open {
				wantCodes += " PLAN.0020"
			}
			if g.Outcome != "missing_prerequisite" || codes(g.Diagnostics) != wantCodes {
				t.Fatalf("graph = %q, %v", g.Outcome, g.Diagnostics)
			}
			if g.Declaration("dep") == nil || g.Identity("dep") == nil {
				t.Fatal("independent route did not establish dep")
			}
			var want []GraphEdge
			if open {
				want = []GraphEdge{{From: "dep", Name: "child", Path: "child"}}
			}
			if !reflect.DeepEqual(g.Unresolved, want) {
				t.Errorf("frontier = %v, want %v", g.Unresolved, want)
			}
			l := evidenceLock(t, lockDep("dep", "available")+","+lockDep("relay", "relay")+","+lockDep("unknown", "nowhere"),
				`"dep/dep.bind":"`+dA+`","unknown/export.bind":"`+dA+`"`)
			ds := CheckLockInventory(l, g)
			wantSpans := ""
			if !open {
				wantSpans = `"unknown" "unknown/export.bind"`
			}
			if got := lockSpans(l, ds); got != wantSpans {
				t.Errorf("inventory = %v at %q, want %q", ds, got, wantSpans)
			}
			if pkgs, _ := g.PinPackages(); pkgs != nil {
				t.Errorf("partial pin packages = %v", pkgs)
			}
			if pkgs, _ := g.WriterPackages(); pkgs != nil {
				t.Errorf("partial writer packages = %v", pkgs)
			}
			legacy, _, _ := ResolveGraph(p, root)
			if legacy != nil {
				t.Errorf("legacy partial packages = %v", legacy)
			}
		})
	}
}

func TestGraphEvidenceConflict(t *testing.T) {
	root := t.TempDir()
	graphPackage(t, filepath.Join(root, "dep"), graphPlan("dep", linuxGraphTarget+
		`,"bindings":["first.bind"],"dependencies":{"private_dep":{"path":"private_dep"}}`))
	graphPackage(t, filepath.Join(root, "dep/private_dep"), graphPlan("private_dep", linuxGraphTarget))
	graphPackage(t, filepath.Join(root, "relay"), graphPlan("relay", linuxGraphTarget+
		`,"dependencies":{"dep":{"path":"other"}}`))
	graphPackage(t, filepath.Join(root, "relay/other"), graphPlan("dep", linuxGraphTarget+
		`,"bindings":["other.bind"]`))
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"},"relay":{"path":"relay"}}`)
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "invalid_invocation" || codes(g.Diagnostics) != "PLAN.0009" || len(g.Conflicts) != 1 {
		t.Fatalf("graph = %q, %v, conflicts %v", g.Outcome, g.Diagnostics, g.Conflicts)
	}
	conflict := g.Conflicts[0]
	if conflict.Edge != (GraphEdge{From: "relay", Name: "dep", Path: "other"}) ||
		conflict.Prior == nil || conflict.Found == nil || os.SameFile(conflict.Prior, conflict.Found) {
		t.Errorf("conflict lost identities: %+v", conflict)
	}
	if g.Declaration("dep") == nil || g.Identity("dep") != nil || g.Identity("private_dep") != nil || g.Identity("relay") == nil {
		t.Errorf("conflicting or independently established declarations lost")
	}
	l := evidenceLock(t, lockDep("dep", "does-not-exist"), `"dep/other.bind":"`+dA+`"`)
	if ds := CheckLockInventory(l, g); len(ds) != 1 || !strings.Contains(ds[0].Msg, `"relay"`) {
		t.Errorf("inventory chose a conflict winner or lost relay: %v", ds)
	}
	if outcome, ds := CheckDependencyLockPaths(l, g); outcome != "" || len(ds) != 0 {
		t.Errorf("verification chose a conflict winner: %q, %v", outcome, ds)
	}
}

func TestGraphEvidenceInputModes(t *testing.T) {
	root := t.TempDir()
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"}}`)
	for _, tc := range []struct {
		name, ordinary, pin string
	}{
		{"absent", "PLAN.0022", "PLAN.0020"},
		{"wrong kind", "PLAN.0008", "PLAN.0008"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "wrong kind" {
				if err := os.WriteFile(filepath.Join(root, "dep"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			for mode, want := range map[GraphMode]string{GraphOrdinary: tc.ordinary, GraphPins: tc.pin} {
				g := ResolveGraphEvidence(p, root, mode)
				if g.Outcome != "missing_prerequisite" || codes(g.Diagnostics) != want ||
					!reflect.DeepEqual(g.Unresolved, []GraphEdge{{From: "app", Name: "dep", Path: "dep"}}) {
					t.Errorf("mode %v = %q, %v, unresolved %v", mode, g.Outcome, g.Diagnostics, g.Unresolved)
				}
			}
		})
	}
}

func TestGraphEvidenceReusedRoute(t *testing.T) {
	root := filepath.Join(t.TempDir(), "app")
	graphPackage(t, filepath.Join(root, "vendor/dep"), graphPlan("dep", linuxGraphTarget))
	graphPackage(t, filepath.Join(root, "relay"), graphPlan("relay", linuxGraphTarget+
		`,"dependencies":{"dep":{"path":"../../app/vendor/dep"}}`))
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"vendor/dep"},"relay":{"path":"relay"}}`)
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "" || len(g.Diagnostics) != 0 {
		t.Fatal(g.Diagnostics)
	}
	pin, gaps := g.PinPackages()
	if len(pin) != 3 || len(gaps) != 0 || pin[1].Plan.Package != "dep" || pin[1].RelativePath != "../app/vendor/dep" {
		t.Errorf("reused pin route = %v, gaps %v", pin, gaps)
	}
	written, gaps := g.WriterPackages()
	if len(written) != 3 || len(gaps) != 0 || written[1].Plan.Package != "dep" || written[1].RelativePath != "vendor/dep" {
		t.Errorf("writer route = %v, gaps %v", written, gaps)
	}
}

func TestGraphEvidenceUnprovedRoute(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"dep", "other"} {
		graphPackage(t, filepath.Join(root, name), graphPlan("dep", linuxGraphTarget))
	}
	p := graphRoot(t, linuxGraphTarget+`,"dependencies":{"dep":{"path":"dep"}}`)
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "" || g.Identity("dep") == nil {
		t.Fatalf("graph = %q, %v", g.Outcome, g.Diagnostics)
	}
	// Simulate a route whose directory changed between observing the plan
	// and proving the root-relative path. It still has a legal spelling.
	node := g.byName["dep"]
	node.pinPath, node.writerPath = "", ""
	r := graphResolver{GraphEvidence: g}
	r.recordRoutes(node, graphPath{base: g.RootDir, name: "other"}, filepath.Join(g.RootDir, "other"))

	for _, view := range []struct {
		name     string
		packages func() ([]ResolvedPackage, []string)
	}{
		{"pin", g.PinPackages},
		{"writer", g.WriterPackages},
	} {
		if packages, gaps := view.packages(); packages != nil || !reflect.DeepEqual(gaps, []string{"dep"}) {
			t.Errorf("%s view used an unproved route: %v, gaps %v", view.name, packages, gaps)
		}
	}
	if g.Declaration("dep") == nil || g.Identity("dep") == nil {
		t.Fatal("failed route proof discarded the matched plan or identity")
	}
}

func TestDependencyPinInputGaps(t *testing.T) {
	root := t.TempDir()
	depPlan := graphPlan("dep", linuxGraphTarget)
	peerPlan := graphPlan("peer", linuxGraphTarget)
	graphPackage(t, filepath.Join(root, "dep"), depPlan)
	graphPackage(t, filepath.Join(root, "peer"), peerPlan)
	p := graphRoot(t, linuxGraphTarget+
		`,"dependencies":{"dep":{"path":"dep"},"peer":{"path":"peer"},"unread":{"path":"unread"}}`)
	lock := evidenceLock(t, lockDep("dep", "dep")+","+lockDep("peer", "peer"), "")
	g := ResolveGraphEvidence(p, root, GraphPins)
	if g.Outcome != "missing_prerequisite" || codes(g.Diagnostics) != "PLAN.0020" {
		t.Fatalf("graph = %q, %v", g.Outcome, g.Diagnostics)
	}
	// Model a route that could not be proved during traversal while the plan
	// and lock row still refer to an established identity.
	g.established["dep"].pinPath = ""
	outcome, ds, inputs, gaps := CheckDependencyPinInputs(lock, g)
	if outcome != "" || len(ds) != 0 || !reflect.DeepEqual(gaps, []string{"dep"}) {
		t.Fatalf("rows = %q, %v, route gaps %v", outcome, ds, gaps)
	}
	if len(inputs) != 1 || inputs[0].Plan.Package != "peer" || inputs[0].Path != "peer" ||
		!os.SameFile(inputs[0].Identity, g.Identity("peer")) ||
		inputs[0].PlanDigest != FileDigest([]byte(peerPlan)) || !inputs[0].SourceRootAvailable {
		t.Fatalf("peer pin evidence = %v", inputs)
	}
	ordinary := ResolveGraphEvidence(p, root, GraphOrdinary)
	if outcome, ds, inputs, gaps := CheckDependencyPinInputs(lock, ordinary); outcome != "" ||
		len(ds) != 0 || len(inputs) != 0 || len(gaps) != 0 {
		t.Fatalf("ordinary graph has pin evidence: %q, %v, %v, %v", outcome, ds, inputs, gaps)
	}
}
