package driver

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCleanupReleaseQuery(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), `@noalloc
fn a(first: Buffer, second: Buffer, old: Buffer, new: Buffer) {
    var slot = move(old);
    slot = move(new);
    drop(move(first));
    _ = second;
    _ = slot;
}
`)
	r := Query(dir, []string{"releases", "app::a::a"})
	e := r.Evidence.(queryEvidence)
	if r.Outcome != "answered" || !r.End.Complete || len(e.Rows) != 5 {
		t.Fatalf("outcome %s, rows %+v, diagnostics %v", r.Outcome, e.Rows, r.Diagnostics)
	}
	want := []map[string]any{
		{"type": "Buffer", "implicit": true},
		{"type": "Buffer", "implicit": false},
		{"type": "Buffer", "implicit": true, "binding": "slot"},
		{"type": "Buffer", "implicit": true, "binding": "second"},
		{"implicit_release_sites": 3, "evidence_class": "static_estimate"},
	}
	for i, row := range e.Rows {
		if !reflect.DeepEqual(row.Data, want[i]) {
			t.Fatalf("row %d: %+v, want %+v", i, row.Data, want[i])
		}
	}
}

func TestCleanupAllocatorGrant(t *testing.T) {
	dir := copyTestPackage(t, filepath.Join(testsDir, "failing"))
	// The rewritten source no longer declares the original deadline's test.
	path := filepath.Join(dir, "build.plan.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, strings.ReplaceAll(string(data), "app::cases::passes", "app::cases::allocates"))
	writeFile(t, filepath.Join(dir, "src", "cases.pert"), `@noalloc
fn zero(a: read Allocator) {
    match alloc_bytes(a, 0, 7) {
        Ok(b) => { assert(len(b) == 0); },
        Err(_) => { unreachable(); },
    }
}

fn allocate_positive(a: read Allocator) {
    zero(a);
    match alloc_bytes(a, 8, 7) {
        Ok(b) => { assert(len(b) == 8); },
        Err(_) => { unreachable(); },
    }
}

@test
fn allocates(threads: read Threads, a: read Allocator) {
    _ = threads;
    allocate_positive(a);
}

@test
fn allocates_optional(a: Option<Allocator>) {
    match move(a) {
        Some(grant) => { allocate_positive(grant); },
        None => { unreachable(); },
    }
}

@test
fn allocates_through_write(a: write Allocator) {
    allocate_positive(a);
}
`)
	for _, config := range []string{"debug", "release"} {
		r := Test(dir, []string{"--config", config, "app::cases::allocates", "app::cases::allocates_optional", "app::cases::allocates_through_write"})
		if r.Outcome != "passed" {
			t.Fatalf("%s: outcome %s, evidence %+v, diagnostics %v", config, r.Outcome, r.Evidence, r.Diagnostics)
		}
	}
}
