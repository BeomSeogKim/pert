package driver

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// J43, A18, A25: retaining a private dependency export preserves C names.
func TestJ43RetentionSymbol(t *testing.T) {
	xcrun := dependencyExportToolchain(t)
	const importLeaf = "import leaf::lib;\n"
	const declaration = `@unsafe_call("The host supplies this symbol.")
@authority(none)
@assume_abi("The host declares this symbol as uint8_t(void).")
extern(C, "llvm.used") fn foreign() -> u8;
`
	const alternate = `@unsafe_call("The host supplies this symbol.")
@authority(none)
@assume_abi("The host declares this symbol as uint8_t(void).")
extern(C, "llvm.compiler.used") fn other() -> u8;
`
	const retentionName = `@unsafe_call("The host supplies this symbol.")
@authority(none)
@assume_abi("The host declares this symbol as uint8_t(void).")
extern(C, ".pert.retained.0") fn retained() -> u8;
`
	const entry = `@export("root_entry") pub fn entry() -> u8 { return `
	const trustedEntry = `@export("root_entry") @trusted("The host supplies the ABI.") pub fn entry() -> u8 { return `
	for _, tc := range []struct {
		name, source     string
		globals, foreign []string
	}{
		{"extern", declaration + entry + "lib::ordinary(); }\n", []string{"root_entry"}, nil},
		{"extern-called", declaration + trustedEntry + "foreign() + lib::ordinary(); }\n",
			[]string{"root_entry"}, []string{"_llvm.used"}},
		{"extern-reached-control", declaration + entry + "lib::f(); }\n",
			[]string{"leaf_f", "root_entry"}, nil},
		{"assigned-name-control", `@export(".pert.private.1") pub fn entry() -> u8 { return lib::ordinary(); }` + "\n",
			[]string{".pert.private.1"}, nil},
		{"both-externs-called", declaration + alternate + trustedEntry + "foreign() + other() + lib::ordinary(); }\n",
			[]string{"root_entry"}, []string{"_llvm.compiler.used", "_llvm.used"}},
		{"retention-name-control", retentionName + trustedEntry + "retained() + lib::ordinary(); }\n",
			[]string{"root_entry"}, []string{"_.pert.retained.0"}},
		{"both-retention-names-called", declaration + retentionName + trustedEntry + "foreign() + retained() + lib::ordinary(); }\n",
			[]string{"root_entry"}, []string{"_.pert.retained.0", "_llvm.used"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := j43Package(t, j43Library, `{"kind":"static_library","name":"sample","entry":"app::entry"}`, false,
				map[string]string{"entry.pert": importLeaf + tc.source})
			for _, config := range []string{"debug", "release"} {
				t.Run(config, func(t *testing.T) {
					record := j43BuildRecords(t, app, config, 1)[0]
					assertJ43Archive(t, xcrun, app, record, tc.globals)
					path := filepath.Join(app, record.Path)
					var foreign []string
					for _, name := range strings.Fields(runBuildTestCommand(t, xcrun, "nm", "-uj", path)) {
						if strings.HasPrefix(strings.TrimPrefix(name, "_"), "llvm.") ||
							strings.HasPrefix(name, "_.pert.retained.") {
							foreign = append(foreign, name)
						}
					}
					slices.Sort(foreign)
					t.Logf("undefined C symbols matching retention names: %v", foreign)
					if !slices.Equal(foreign, tc.foreign) {
						t.Errorf("undefined C symbols matching retention names = %v, want %v", foreign, tc.foreign)
					}
				})
			}
		})
	}
}
