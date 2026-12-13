package check

import (
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

// S41–S42, S23, S27, D6: only the importing package's plan grants
// access, and a denied import still binds its alias for suppression.
func TestDirectImports(t *testing.T) {
	const (
		leafImport = "import leaf::api::lib as lib;"
		leafCall   = "@noalloc pub fn f() -> u8 { return lib::visible(); }"
		leafSrc    = "@noalloc pub fn visible() -> u8 { return 1u8; }"
	)
	type finding struct {
		code string
		span diag.Span
	}
	appDenied := finding{"NAME.0001", diag.Span{Path: "app/src/main.pert", Start: 7, End: 21}}
	for _, tc := range []struct {
		name, appSrc, relaySrc   string
		appImports, relayImports string
		withoutPlan              bool
		want                     []finding
	}{
		{name: "same_package", appSrc: "import app::local; fn f() -> u8 { return local::visible(); }"},
		{name: "direct", appSrc: leafImport + leafCall, appImports: "leaf relay", relaySrc: leafImport + leafCall, relayImports: "leaf"},
		{name: "fixture_without_plan", appSrc: leafImport + leafCall, withoutPlan: true},
		{name: "transitive_used", appSrc: leafImport + leafCall, appImports: "relay", relaySrc: leafImport + leafCall, relayImports: "leaf", want: []finding{appDenied}},
		{name: "transitive_unused", appSrc: leafImport + "fn f() {}", appImports: "relay", relaySrc: leafImport + leafCall, relayImports: "leaf", want: []finding{appDenied}},
		{name: "non_root_without_edge", appSrc: leafImport + leafCall, appImports: "leaf relay", relaySrc: leafImport + leafCall,
			want: []finding{{"NAME.0001", diag.Span{Path: "relay/src/lib.pert", Start: 7, End: 21}}}},
		{name: "reverse", appSrc: "import relay::lib; pub fn f() -> u8 { return lib::back(); }", appImports: "relay",
			relaySrc: "import app::main as app; pub fn back() -> u8 { return app::f(); }",
			want:     []finding{{"NAME.0001", diag.Span{Path: "relay/src/lib.pert", Start: 7, End: 16}}}},
		{name: "undeclared_absent", appSrc: "import absent::lib as lib; fn f() {}",
			want: []finding{{"NAME.0001", diag.Span{Path: "app/src/main.pert", Start: 7, End: 18}}}},
		{name: "allowed_missing_module", appSrc: "import leaf::absent as lib; fn f() {}", appImports: "leaf",
			want: []finding{
				{"NAME.0001", diag.Span{Path: "app/src/main.pert", Start: 7, End: 19}},
				{"NAME.0008", diag.Span{Path: "app/src/main.pert", Start: 0, End: 27}},
			}},
		{name: "allowed_unused", appSrc: leafImport + "fn f() {}", appImports: "leaf",
			want: []finding{{"NAME.0008", diag.Span{Path: "app/src/main.pert", Start: 0, End: 29}}}},
		{name: "independent", appSrc: leafImport + leafCall + "fn bad() -> u8 { return true; }", appImports: "relay", relayImports: "leaf",
			want: []finding{appDenied, {"TYPE.0001", diag.Span{Path: "app/src/main.pert", Start: 105, End: 109}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog := program(t, map[string]string{"app::main": tc.appSrc, "app::local": leafSrc})
			addPackage := func(name, src string) *Package {
				pkg := program(t, map[string]string{name + "::lib": src}).Packages[0]
				pkg.Name = name
				pkg.Modules[0].Src.Path = name + "/src/lib.pert"
				prog.Packages = append(prog.Packages, pkg)
				return pkg
			}
			addPackage("relay", tc.relaySrc)
			leaf := addPackage("leaf", leafSrc)
			leaf.Modules[0].Path = "leaf::api::lib"
			leaf.Modules[0].Src.Path = "leaf/src/api/lib.pert"
			if !tc.withoutPlan {
				for i, deps := range []string{tc.appImports, tc.relayImports, ""} {
					direct := make(map[string]bool)
					for _, name := range strings.Fields(deps) {
						direct[name] = true
					}
					prog.Packages[i].DirectImports = direct
				}
			}

			ds := Collect(prog)
			ds = append(ds, Resolve(prog)...)
			ds = append(ds, DeclTypes(prog)...)
			ds = append(ds, Bodies(prog, 64)...)
			ds = Cascades(ds)
			prog.RecordCheckFailures(ds)
			_, costs := NoallocTarget(prog, macTarget)
			ds = append(ds, costs...)
			var got []finding
			for _, d := range ds {
				span, ok := d.Span.(diag.Span)
				if !ok || d.Sev != diag.Error {
					t.Fatalf("unexpected occurrence: %+v", d)
				}
				got = append(got, finding{d.Code, span})
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("findings %+v, want %+v", got, tc.want)
			}
		})
	}
}
