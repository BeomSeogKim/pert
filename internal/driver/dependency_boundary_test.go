package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

const boundaryTarget = "aarch64-apple-darwin"

type boundaryDiagnostic struct {
	code string
	span diag.Span
}

// S19–S27, S41–S42, G25–G26, S31/K22, A16: check ordinary
// standalone packages with a fresh real lock in every case.
func TestPackageDependencyBoundaries(t *testing.T) {
	fixtureToolchain(t)

	const (
		leaf        = `"leaf":{"path":"../leaf"}`
		relay       = `"relay":{"path":"../relay"}`
		leafImport  = "import leaf::api::lib as lib;\n"
		directUse   = "fn visible_probe() -> u8 { return lib::visible(); }\n"
		privateUse  = "fn private_probe() -> u8 { return lib::package_only(); }\n"
		cleanSpare  = "fn spare() {}\n"
		unknownAttr = "@fast\nfn probe() {}\n"
		rawPointer  = "fn probe(p: RawPtr<u8>) { _ = p; }\n"
		library     = "pub fn visible() -> u8 { return 1; }\n" +
			"pub(package) fn package_only() -> u8 { return 2; }\n"
	)
	missingImport := boundaryDiagnostic{"NAME.0001", diag.Span{Path: "app/src/main.pert", Start: 7, End: 21}}

	for _, tc := range []struct {
		name, dependencies, main string
		appSpare, leafSpare      string
		want                     boundaryDiagnostic
	}{
		{name: "same_package", main: "import app::api::lib as lib;\n" + privateUse},
		{name: "direct", dependencies: leaf + "," + relay, main: leafImport + directUse},
		{name: "transitive_used", dependencies: relay, main: leafImport + directUse, want: missingImport},
		{name: "transitive_unused", dependencies: relay, main: leafImport + cleanSpare, want: missingImport},
		{
			name: "cross_package_private", dependencies: leaf, main: leafImport + directUse + privateUse,
			want: boundaryDiagnostic{"NAME.0003", diag.Span{Path: "app/src/main.pert", Start: 121, End: 133}},
		},
		{
			name: "unreferenced_module", dependencies: leaf, main: leafImport + directUse,
			leafSpare: "fn probe() -> u8 { return true; }\n",
			want:      boundaryDiagnostic{"TYPE.0001", diag.Span{Path: "leaf/src/spare.pert", Start: 26, End: 30}},
		},
		{
			name: "attribute_root", dependencies: leaf, main: leafImport + directUse, appSpare: unknownAttr,
			want: boundaryDiagnostic{"ATTR.0001", diag.Span{Path: "app/src/spare.pert", Start: 0, End: 5}},
		},
		{
			name: "attribute_dependency", dependencies: leaf, main: leafImport + directUse, leafSpare: unknownAttr,
			want: boundaryDiagnostic{"ATTR.0001", diag.Span{Path: "leaf/src/spare.pert", Start: 0, End: 5}},
		},
		{
			name: "authority_root", dependencies: leaf, main: leafImport + directUse, appSpare: rawPointer,
			want: boundaryDiagnostic{"AUTH.0007", diag.Span{Path: "app/src/spare.pert", Start: 12, End: 22}},
		},
		{
			name: "authority_dependency", dependencies: leaf, main: leafImport + directUse, leafSpare: rawPointer,
			want: boundaryDiagnostic{"AUTH.0007", diag.Span{Path: "leaf/src/spare.pert", Start: 12, End: 22}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			appFiles := map[string]string{"main.pert": tc.main, "spare.pert": cleanSpare}
			if tc.appSpare != "" {
				appFiles["spare.pert"] = tc.appSpare
			}
			if tc.dependencies == "" {
				appFiles["api/lib.pert"] = library
			} else {
				leafSpare := cleanSpare
				if tc.leafSpare != "" {
					leafSpare = tc.leafSpare
				}
				writeBoundaryPackage(t, dir, "leaf", "", map[string]string{"api/lib.pert": library, "spare.pert": leafSpare})
			}
			if strings.Contains(tc.dependencies, relay) {
				writeBoundaryPackage(t, dir, "relay", leaf, map[string]string{"lib.pert": leafImport + directUse})
			}
			app := writeBoundaryPackage(t, dir, "app", tc.dependencies, appFiles)

			created := Plan(app, []string{"--write-lock"})
			assertBoundaryResult(t, "plan --write-lock", created, "resolved", 0, boundaryDiagnostic{})
			if info, err := os.Stat(filepath.Join(app, "build.lock.json")); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
				t.Fatalf("fresh lock was not written: %v (%v)", info, err)
			}

			checked := Check(app)
			if tc.want.code == "" {
				assertBoundaryResult(t, "check", checked, "satisfied", 0, tc.want)
			} else {
				assertBoundaryResult(t, "check", checked, "violated", 1, tc.want)
			}
		})
	}
}

func writeBoundaryPackage(t *testing.T, dir, name, dependencies string, files map[string]string) string {
	t.Helper()
	root := filepath.Join(dir, name)
	for path, contents := range files {
		file := filepath.Join(root, "src", path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, file, contents)
	}
	writeFile(t, filepath.Join(root, "build.plan.json"), fmt.Sprintf(
		`{"schema":"1.0","package":%q,"targets":[{"id":%q}],"toolchain":"test","dependencies":{%s}}`,
		name, boundaryTarget, dependencies))
	return root
}

func assertBoundaryResult(t *testing.T, command string, got *result.Result, outcome string, exit int, want boundaryDiagnostic) {
	t.Helper()
	count := 0
	if want.code != "" {
		count = 1
	}
	status := result.ExitStatus(got.Outcome)
	t.Logf("%s: %s (%d), errors=%d reports=%d omitted=%d, diagnostics=%+v",
		command, got.Outcome, status, got.End.Errors, got.End.Reports, got.End.Omitted, got.Diagnostics)
	if got.Outcome != outcome || status != exit || len(got.Diagnostics) != count ||
		got.End.Errors != count || got.End.Reports != 0 || got.End.Omitted != 0 {
		t.Fatalf("%s: want %s (%d) with %d errors, zero reports or omissions and diagnostic %+v", command, outcome, exit, count, want)
	}
	if count == 1 {
		d := got.Diagnostics[0]
		if d.Code != want.code || d.Sev != diag.Error || d.Target != boundaryTarget || d.Span != want.span {
			t.Fatalf("%s: want %s error for %s at %+v", command, want.code, boundaryTarget, want.span)
		}
	}
}
