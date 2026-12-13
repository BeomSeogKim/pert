package driver

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

// J6, J43, A18, A25: a shared dependency and a preserved root export
// do not make a dependency export public in every product. The root
// export also checks that internalization cannot take its C symbol.
func TestBuildDependencyExportsPerProduct(t *testing.T) {
	xcrun := dependencyExportToolchain(t)
	app := dependencyExportPlan(t, `"products":[
		{"kind":"static_library","name":"reached","entry":"app::reached"},
		{"kind":"static_library","name":"unreached","entry":"app::unreached"}
	]`, "leaf_f", map[string]string{
		"reached.pert": `import app::bridge;
@export("root_reached") pub fn entry() -> u8 { return bridge::reach(); }
`,
		"unreached.pert": `import app::bridge;
@export("root_unreached") pub fn entry() -> u8 { return bridge::ordinary(); }
`,
		"bridge.pert": `import leaf::lib;
pub fn reach() -> u8 { let callback = lib::f; return callback(); }
pub fn ordinary() -> u8 { return lib::ordinary(); }
@export("leaf::lib::f") pub fn export_bridge() -> u8 { return lib::f(); }
`,
	})
	built := Build(app, nil)
	assertBoundaryResult(t, "build", built, "built", 0, boundaryDiagnostic{})
	products := built.Evidence.(result.BuildEvidence).Products
	if len(products) != 2 || products[0].Product != "reached" || products[1].Product != "unreached" {
		t.Fatalf("products: %+v", products)
	}
	assertDependencyExportSymbols(t, xcrun, app, products[0], []string{"leaf::lib::f", "leaf_f", "root_reached"})
	assertDependencyExportSymbols(t, xcrun, app, products[1], []string{"leaf::lib::f", "root_unreached"})
}

// J43, A18: the same name is a duplicate only when both definitions
// are external in this link.
func TestBuildDependencyExportCollision(t *testing.T) {
	xcrun := dependencyExportToolchain(t)
	for _, tc := range []struct {
		name, callee string
		duplicate    bool
	}{
		{"unreached", "ordinary", false},
		{"reached", "f", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := dependencyExportPlan(t, `"products":[{"kind":"static_library","name":"sample","entry":"app::main"}]`,
				"same", map[string]string{"main.pert": `import leaf::lib;
@export("same") pub fn entry() -> u8 { return lib::` + tc.callee + `(); }
`})
			built := Build(app, nil)
			products := built.Evidence.(result.BuildEvidence).Products
			if tc.duplicate {
				if built.Outcome != "build_failed" || result.ExitStatus(built.Outcome) != 1 || len(built.Diagnostics) != 1 ||
					built.Diagnostics[0].Code != "ABI.0005" || built.Diagnostics[0].Target != boundaryTarget ||
					built.Diagnostics[0].Sev != diag.Error || len(products) != 0 {
					t.Fatalf("build: %s diagnostics=%+v products=%+v", built.Outcome, built.Diagnostics, products)
				}
				if _, err := os.Stat(filepath.Join(app, "build", boundaryTarget, "debug", "libsample.a")); !os.IsNotExist(err) {
					t.Fatalf("duplicate definitions published an archive: %v", err)
				}
				return
			}
			assertBoundaryResult(t, "build", built, "built", 0, boundaryDiagnostic{})
			if len(products) != 1 {
				t.Fatalf("products: %+v", products)
			}
			assertDependencyExportSymbols(t, xcrun, app, products[0], []string{"same"})
		})
	}
}

func dependencyExportToolchain(t *testing.T) string {
	t.Helper()
	fixtureToolchain(t)
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		t.Skip("xcrun not found")
	}
	return xcrun
}

func dependencyExportPlan(t *testing.T, products, symbol string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeBoundaryPackage(t, dir, "leaf", "", map[string]string{"lib.pert": `@export("` + symbol + `")
pub fn f() -> u8 { return 1u8; }
pub fn ordinary() -> u8 { return 2u8; }
`})
	app := writeBoundaryPackage(t, dir, "app", `"leaf":{"path":"../leaf"}`, files)
	path := filepath.Join(app, "build.plan.json")
	plan, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.TrimSuffix(string(plan), "}")+","+products+"}")
	assertBoundaryResult(t, "plan --write-lock", Plan(app, []string{"--write-lock"}), "resolved", 0, boundaryDiagnostic{})
	return app
}

func assertDependencyExportSymbols(t *testing.T, xcrun, app string, product result.Product, want []string) {
	t.Helper()
	out := runBuildTestCommand(t, xcrun, "nm", "-gUj", filepath.Join(app, product.Path))
	var archive []string
	for _, symbol := range strings.Fields(out) {
		if !strings.HasSuffix(symbol, ":") {
			archive = append(archive, strings.TrimPrefix(symbol, "_"))
		}
	}
	slices.Sort(archive)
	if !slices.Equal(archive, want) || !slices.Equal(product.ExternalSymbols, want) {
		t.Errorf("%s external symbols: archive=%v product=%v want=%v", product.Product, archive, product.ExternalSymbols, want)
	}
}
