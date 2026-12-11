package targetfile

import (
	"encoding/json"
	"path"
	"reflect"
	"testing"

	"pert/internal/testutil"
)

func FuzzDecodeDescriptor(f *testing.F) {
	for _, id := range IDs() {
		data, err := defaultsFS.ReadFile("targets/" + id + "/descriptor.json")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(id, data)
	}
	testutil.FuzzFixtures(f, "descriptor.json", func(p string, data []byte) {
		f.Add(path.Base(path.Dir(p)), data)
	})
	f.Fuzz(func(t *testing.T, id string, data []byte) {
		want, err := DecodeDescriptor(data, id)
		if err != nil {
			return
		}
		encoded, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeDescriptor(encoded, id)
		if err != nil || got != want {
			t.Fatalf("descriptor round trip changed the value: got %+v, want %+v, error %v", got, want, err)
		}
	})
}

func FuzzDecodeBindings(f *testing.F) {
	add := func(_ string, data []byte) { f.Add(data) }
	testutil.FuzzFixtures(f, "bindings.json", add)
	testutil.FuzzFixtures(f, "*.bindings.json", add)
	f.Fuzz(func(t *testing.T, data []byte) {
		want, err := DecodeBindings(data)
		if err != nil {
			return
		}
		var value any = struct {
			Schema  string   `json:"schema"`
			Targets Bindings `json:"targets"`
		}{"1.0", want}
		for _, id := range IDs() {
			if _, err := want.For(id); err != nil {
				// G28: the envelope can still decode when a section is
				// invalid. Preserve field presence in that wire value.
				var wire map[string]json.RawMessage
				if err := json.Unmarshal(data, &wire); err != nil {
					t.Fatal(err)
				}
				value = wire
			}
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeBindings(encoded)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("catalog round trip changed the value: got %+v, want %+v, error %v", got, want, err)
		}
	})
}
