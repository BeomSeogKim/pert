package plan

import (
	"encoding/json"
	"reflect"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
	"pert/internal/testutil"
)

func FuzzParsePlan(f *testing.F) {
	f.Add([]byte(fullPlan))
	fuzzPlanJSON(f, "build.plan.json", planSubject.name, Parse)
}

func FuzzParseLock(f *testing.F) {
	f.Add([]byte(fullLock))
	fuzzPlanJSON(f, "build.lock.json", lockSubject.name, func(file *source.File) (*Lock, []diag.Occurrence) {
		lock, ds := ParseLock(file)
		if len(ds) != 0 {
			return nil, ds
		}
		// Compare the lock value without its source file and diagnostic spans.
		return &Lock{
			Schema: lock.Schema, Toolchains: lock.Toolchains, Targets: lock.Targets,
			Dependencies: lock.Dependencies, Bindings: lock.Bindings,
		}, nil
	})
}

func fuzzPlanJSON[T any](f *testing.F, name, schemaName string, parse func(*source.File) (T, []diag.Occurrence)) {
	f.Helper()
	testutil.FuzzFixtures(f, name, func(_ string, data []byte) { f.Add(data) })
	schema := loadSchema(f, schemaName)
	f.Fuzz(func(t *testing.T, data []byte) {
		want, ds := parse(&source.File{Path: name, Bytes: data})
		if len(ds) != 0 {
			return
		}
		value, err := decodeJSON(data)
		if err != nil {
			t.Fatalf("loader accepted malformed JSON: %v", err)
		}
		if !schema.valid(schema.root, value) {
			t.Fatalf("%s rejects JSON accepted by the loader: %q", schemaName, data)
		}
		// Plans and locks have no value encoder. Re-encode their JSON
		// values with number tokens preserved (J1, J14).
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		got, ds := parse(&source.File{Path: name, Bytes: encoded})
		if len(ds) != 0 || !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip changed the loaded value: diagnostics %v, JSON %q", codes(ds), encoded)
		}
	})
}
