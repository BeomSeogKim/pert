package driver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/check"
	"pert/internal/ir"
	"pert/internal/lower"
	"pert/internal/plan"
	"pert/internal/result"
)

const j43Library = `@export("leaf_f") pub fn f() -> u8 { return 1u8; }
pub fn ordinary() -> u8 { return 2u8; }
`

// J43, A25: the V332 cases and controls have the same source reach in both configurations.
func TestJ43V332Archives(t *testing.T) {
	xcrun := dependencyExportToolchain(t)
	for _, tc := range []struct {
		name, body string
		want       []string
	}{
		{"literal-false", "if false { return lib::f(); }\nreturn lib::ordinary();", []string{"root_entry"}},
		{"discarded-value", "let callback = lib::f;\n_ = callback;\nreturn lib::ordinary();", []string{"leaf_f", "root_entry"}},
		{"direct-call", "return lib::f();", []string{"leaf_f", "root_entry"}},
		{"ordinary-sibling", "return lib::ordinary();", []string{"root_entry"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := j43Package(t, j43Library, `{"kind":"static_library","name":"sample","entry":"app::entry"}`, false,
				map[string]string{"entry.pert": "import leaf::lib;\n@export(\"root_entry\") pub fn entry() -> u8 {\n" + tc.body + "\n}\n"})
			for _, config := range []string{"debug", "release"} {
				t.Run(config, func(t *testing.T) {
					record := j43BuildRecords(t, app, config, 1)[0]
					assertJ43Archive(t, xcrun, app, record, tc.want)
				})
			}
		})
	}
}

// G10, C33, I19, I2: two products select opposite paths on each target.
// The I19 if and short-circuit RHS each refer to a distinct export.
func TestJ43TargetProducts(t *testing.T) {
	fixtureToolchain(t)
	app := j43Package(t, j43Library+`
@export("leaf_i19") pub fn i19() -> u8 { return 3u8; }
@export("leaf_i2") pub fn i2() -> u8 { return 4u8; }
`, `
{"kind":"static_library","name":"mac","entry":"app::mac"},
{"kind":"static_library","name":"linux","entry":"app::linux"}`, true, map[string]string{
		"mac.pert": `import leaf::lib;
@export("root_mac") pub fn entry() -> u8 {
    if target::os == target::Os::Macos {
        if 1u8 == 2u8 { return lib::i19(); }
        if false && lib::i2() == 4u8 { return 0u8; }
        return lib::f();
    }
    return lib::ordinary();
}
`,
		"linux.pert": `import leaf::lib;
@export("root_linux") pub fn entry() -> u8 {
    if target::os == target::Os::Linux {
        if false || lib::f() == 1u8 { return 1u8; }
    }
    if 3u8 == 4u8 { return lib::f(); }
    return lib::ordinary();
}
`,
	})
	c := executionCheck(app)
	if outcome, findings := c.run(); outcome != "satisfied" || len(findings) != 0 {
		t.Fatalf("check: %s, %v", outcome, findings)
	}
	for _, target := range c.plan.Targets {
		for _, product := range c.plan.Products {
			t.Run(target.ID+"/"+product.Name, func(t *testing.T) {
				prog := c.programFor(target.ID)
				entry := moduleByPath(prog, product.Entry)
				var funcs, roots []*ir.Func
				for _, module := range productModules(entry) {
					unit := j43Lower(t, prog, module, target.ID)
					funcs = append(funcs, unit.Funcs...)
					if module == entry {
						for _, fn := range unit.Funcs {
							if fn.Exported != "" {
								roots = append(roots, fn)
							}
						}
					}
				}
				reached := productReferences(funcs, roots)
				got := make([]string, 0)
				for _, id := range []string{"f", "i19", "i2"} {
					if reached["leaf::lib::"+id] {
						got = append(got, id)
					}
				}
				want := []string{}
				if (product.Name == "mac") == (target.ID == darwinARM64) {
					want = []string{"f"}
				}
				t.Logf("checked dependency exports: %v", got)
				if !slices.Equal(got, want) {
					t.Errorf("reached dependency exports = %v, want %v", got, want)
				}
			})
		}
	}
	t.Run("native", func(t *testing.T) {
		xcrun := dependencyExportToolchain(t)
		for _, config := range []string{"debug", "release"} {
			t.Run(config, func(t *testing.T) {
				records := j43BuildRecords(t, app, config, 2)
				for _, record := range records {
					if record.Target != darwinARM64 {
						t.Fatalf("native artifact for check-only target: %+v", record)
					}
				}
				if records[0].Product != "linux" || records[1].Product != "mac" {
					t.Fatalf("products: %+v", records)
				}
				assertJ43Archive(t, xcrun, app, records[0], []string{"root_linux"})
				assertJ43Archive(t, xcrun, app, records[1], []string{"leaf_f", "root_mac"})
			})
		}
	})
}

// J6, S32, J43, H1, H2: main is the only executable root. An unrelated
// root export stays visible, and a worker reservation can retain an
// internal reference even when dispatch is unreachable.
func TestJ43ExecutableRootsAndDispatch(t *testing.T) {
	xcrun := dependencyExportToolchain(t)
	for _, tc := range []struct {
		name, arg           string
		dispatch, propagate bool
	}{
		{"dispatch", "4u8", true, false},
		{"argument-exit", "if true { return 0u8 } else { 4u8 }", false, false},
		{"argument-propagation", "Err(7u8)?", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spawn := `thread::spawn(t, lib::worker(` + tc.arg + `)) as task {
                _ = thread::join(move(task));
            } else (_) {}`
			helper := ""
			if tc.propagate {
				helper = "fn attempt(t: Threads) -> Result<u8, u8> {\n" + spawn + "\nreturn Ok(0u8);\n}\n"
				spawn = "match attempt(move(t)) { Ok(_) | Err(_) => {} }"
			}
			app := j43Package(t, `
@export("leaf_worker") pub fn worker(n: u8) -> u8 { return n; }
@export("leaf_main") pub fn called() -> u8 { return 0u8; }
@export("leaf_unrelated") pub fn unrelated() -> u8 { return 0u8; }
`, `{"kind":"executable","name":"sample","entry":"app::entry"}`, false, map[string]string{
				"entry.pert": `import leaf::lib;
@export("root_unrelated") pub fn unrelated() -> u8 { return lib::unrelated(); }
` + helper + `
fn main(grant: Option<Threads>) -> u8 {
    match move(grant) {
        Some(t) => { ` + spawn + ` },
        None => {},
    }
    return lib::called();
}
`,
			})
			c := executionCheck(app)
			if outcome, findings := c.run(); outcome != "satisfied" || len(findings) != 0 {
				t.Fatalf("check: %s, %v", outcome, findings)
			}
			target := c.plan.Targets[0]
			prog := c.programFor(target.ID)
			entry := moduleByPath(prog, "app::entry")
			main := findFunction(entry, "main")
			unit := j43Lower(t, prog, entry, target.ID)
			reserved := false
			for _, fn := range unit.Funcs {
				for _, block := range fn.Blocks {
					for _, op := range block.Ops {
						reserved = reserved || (op.Kind == ir.ThreadReserve && op.Callee == "leaf::lib::worker")
					}
				}
			}
			if !reserved {
				t.Fatal("checked executable has no worker reservation")
			}
			missing, findings := mainGrants(prog, main, target.ID)
			if missing != "" || len(findings) != 0 {
				t.Fatalf("main grants: %q, %v", missing, findings)
			}
			for _, config := range []string{"debug", "release"} {
				t.Run(config, func(t *testing.T) {
					run := Run(app, []string{"--config", config})
					assertBoundaryResult(t, "run", run, "exited_zero", 0, boundaryDiagnostic{})
					if observation := run.Evidence.(result.RunEvidence).Run; !observation.Launched || observation.Exit != 0 {
						t.Fatalf("run evidence: %+v", observation)
					}
					work := t.TempDir()
					const symbol = "__pert_main_73616d706c65"
					var stages result.Stages
					image, outcome, finding := c.linkExecutable(target, config, "none", symbol, work, &stages, func() (string, string, error) {
						return c.lowerExecutable(entry, main, "", symbol, target)
					})
					if finding != nil {
						t.Fatalf("link: %s, %+v", outcome, finding)
					}
					want := []string{"leaf_main", "root_unrelated"}
					if tc.dispatch {
						want = []string{"leaf_main", "leaf_worker", "root_unrelated"}
					}
					for _, path := range []string{filepath.Join(work, "program.o"), image.path} {
						var exports []string
						for _, name := range j43Globals(t, xcrun, path) {
							if strings.HasPrefix(name, "leaf_") || strings.HasPrefix(name, "root_") {
								exports = append(exports, name)
							}
						}
						t.Logf("%s digest=%s external=%v", filepath.Base(path), j43Digest(t, path), exports)
						if !slices.Equal(exports, want) {
							t.Errorf("%s external symbols = %v, want %v", filepath.Base(path), exports, want)
						}
					}
				})
			}
		})
	}
}

func j43Package(t *testing.T, leaf, products string, twoTargets bool, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	dep := writeBoundaryPackage(t, dir, "leaf", "", map[string]string{"lib.pert": leaf})
	app := writeBoundaryPackage(t, dir, "app", `"leaf":{"path":"../leaf"}`, files)
	targets := `[{"id":"aarch64-apple-darwin"}]`
	if twoTargets {
		targets = `[{"id":"aarch64-apple-darwin"},{"id":"x86_64-unknown-linux-gnu"}]`
	}
	writeFile(t, filepath.Join(dep, "build.plan.json"),
		`{"schema":"1.0","package":"leaf","toolchain":"test","targets":`+targets+`}`)
	writeFile(t, filepath.Join(app, "build.plan.json"),
		`{"schema":"1.0","package":"app","toolchain":"test","targets":`+targets+
			`,"products":[`+products+`],"dependencies":{"leaf":{"path":"../leaf"}}}`)
	assertBoundaryResult(t, "plan --write-lock", Plan(app, []string{"--write-lock"}), "resolved", 0, boundaryDiagnostic{})
	return app
}

func j43Lower(t *testing.T, prog *check.Program, module *check.Module, target string) *ir.Module {
	t.Helper()
	unit, err := lower.Module(prog, module, target)
	if err != nil {
		t.Fatal(err)
	}
	return unit
}

func j43BuildRecords(t *testing.T, app, config string, count int) []result.Product {
	t.Helper()
	built := Build(app, []string{"--config", config})
	assertBoundaryResult(t, "build", built, "built", 0, boundaryDiagnostic{})
	records := built.Evidence.(result.BuildEvidence).Products
	if len(records) != count {
		t.Fatalf("expected %d products, got %+v", count, records)
	}
	return records
}

func assertJ43Archive(t *testing.T, xcrun, app string, record result.Product, want []string) {
	t.Helper()
	path := filepath.Join(app, record.Path)
	archive := j43Globals(t, xcrun, path)
	digest := j43Digest(t, path)
	a25, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s digest=%s globals=%v A25_digest=%s A25_external=%v", record.Path, digest, archive, plan.FileDigest(a25), record.ExternalSymbols)
	if digest != record.Digest {
		t.Errorf("archive digest = %s, A25 records %s", digest, record.Digest)
	}
	if !slices.Equal(archive, want) {
		t.Errorf("archive globals = %v, want %v", archive, want)
	}
	if !slices.Equal(record.ExternalSymbols, want) {
		t.Errorf("A25 external symbols = %v, want %v", record.ExternalSymbols, want)
	}
}

func j43Digest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return plan.FileDigest(data)
}

func j43Globals(t *testing.T, xcrun, path string) []string {
	t.Helper()
	var globals []string
	for _, symbol := range strings.Fields(runBuildTestCommand(t, xcrun, "nm", "-gUj", path)) {
		if !strings.HasSuffix(symbol, ":") {
			globals = append(globals, strings.TrimPrefix(symbol, "_"))
		}
	}
	slices.Sort(globals)
	return globals
}

// J43, A18: collisions are reported only for definitions exported by the executable.
func TestJ43ExecutableCollision(t *testing.T) {
	dependencyExportToolchain(t)
	for _, tc := range []struct {
		name, main, outcome, diagnostic string
	}{
		{"unreached", "lib::ordinary()", "exited_zero", ""},
		{"reached", "lib::f()", "build_failed", "ABI.0005"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := j43Package(t, `@export("same") pub fn f() -> u8 { return 0u8; }
pub fn ordinary() -> u8 { return 0u8; }`,
				`{"kind":"executable","name":"sample","entry":"app::entry"}`, false, map[string]string{
					"entry.pert": `import leaf::lib;
@export("same") pub fn root() -> u8 { return 0u8; }
fn main() -> u8 { return ` + tc.main + `; }
`,
				})
			for _, config := range []string{"debug", "release"} {
				t.Run(config, func(t *testing.T) {
					run := Run(app, []string{"--config", config})
					var codes []string
					for _, d := range run.Diagnostics {
						codes = append(codes, d.Code)
					}
					if run.Outcome != tc.outcome || strings.Join(codes, ",") != tc.diagnostic {
						t.Errorf("run outcome=%s diagnostics=%v, want %s %s", run.Outcome, codes, tc.outcome, tc.diagnostic)
					}
				})
			}
		})
	}
}

// #2396 and J43: removing external linkage keeps the emitted definition
// and its unresolved link reference even when no root reaches it.
func TestJ43ExecutableRetainsDefinition(t *testing.T) {
	dependencyExportToolchain(t)
	app := j43Package(t, `
@unsafe_call("The host provides the fixture symbol.")
@authority(none)
@assume_abi("The host declares j43_missing_native as uint8_t(void).")
extern(C, "j43_missing_native") fn missing() -> u8;
@export("leaf_spare") @trusted("The fixture observes the unresolved native symbol.")
pub fn spare() -> u8 { return missing(); }
pub fn ordinary() -> u8 { return 0u8; }
`, `{"kind":"executable","name":"sample","entry":"app::entry"}`, false, map[string]string{
		"entry.pert": "import leaf::lib;\nfn main() -> u8 { return lib::ordinary(); }\n",
	})
	for _, config := range []string{"debug", "release"} {
		t.Run(config, func(t *testing.T) {
			run := Run(app, []string{"--config", config})
			stages := run.Targets[0].(result.Target).Stages
			if run.Outcome != "build_failed" || stages.Emit.Outcome != "ok" || stages.Link.Outcome != "failed" ||
				len(run.Diagnostics) != 1 || run.Diagnostics[0].Code != "TARGET.0007" {
				t.Errorf("run outcome=%s stages=%+v diagnostics=%v", run.Outcome, stages, run.Diagnostics)
			}
		})
	}
}
