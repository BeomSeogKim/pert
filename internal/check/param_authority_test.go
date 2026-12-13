package check

import (
	"reflect"
	"slices"
	"testing"

	"pert/internal/facts"
)

// A1, A5, A6, F6, D29, P11, P14: collect grants through the checked
// shape, including the later payloads of a variant and recursive views.
func TestParamAuthorityResolvedTypes(t *testing.T) {
	prog := assembledFactsProgram(t, `import dep::lib;
fn inspect(grants: View<Slice<lib::Wrapped>>, out: read Stdout,
           buffer: read Buffer, callback: fn(a: read Allocator),
           empty: read [Network; 0]) {
    _ = grants; _ = out; _ = buffer; _ = callback; _ = empty;
}`, map[string]string{
		"dep::lib": `import dep::support;
pub struct Wrapped { hidden: support::Hidden }`,
		"dep::support": `pub(package) struct Hidden { value: Choice }
enum Choice { None, Output(u8, Stdout, Stdout), More(Link, Result<Clock, Option<FilesRead>>) }
struct Link { next: View<Slice<Link>>, alloc: [Allocator; 1] }`,
	})
	ds := Collect(prog)
	ds = append(ds, Resolve(prog)...)
	ds = append(ds, DeclTypesTarget(prog, macTarget)...)
	ds = append(ds, Bodies(prog, 64)...)
	if len(ds) != 0 {
		t.Fatalf("check findings: %+v", ds)
	}

	const owner = "app::a::inspect"
	want := []facts.Param{
		{Owner: owner, Index: 0, Authority: []string{"Allocator", "Stdout", "FilesRead", "Clock"}, ExposesIO: true},
		{Owner: owner, Index: 1, Authority: []string{"Stdout"}, ExposesIO: true},
		{Owner: owner, Index: 2},
		{Owner: owner, Index: 3},
		{Owner: owner, Index: 4},
	}
	set := Facts(prog, macTarget)
	if len(set.Incomplete) != 0 {
		t.Errorf("unexpected incomplete edges: %v", set.Incomplete)
	}
	for i := range set.Params {
		set.Params[i].Type = ""
	}
	if !reflect.DeepEqual(set.Params, want) {
		t.Errorf("params: got %+v, want %+v", set.Params, want)
	}
}

// P24, V24: an invalid leaf does not discard checked sibling fields or
// parameters, and a function with independent evidence stays complete.
func TestParamAuthorityIncompleteTypes(t *testing.T) {
	prog := program(t, map[string]string{"app::a": `
struct Partial { missing: Missing, out: Stdout }
fn broken(partial: read Partial, clock: read Clock) { _ = partial; _ = clock; }
fn malformed(out: read Stdout<u8>) { _ = out; }
fn sibling(alloc: read Allocator) { _ = alloc; }
`})
	ds := Collect(prog)
	ds = append(ds, Resolve(prog)...)
	ds = append(ds, DeclTypesTarget(prog, macTarget)...)
	ds = append(ds, Bodies(prog, 64)...)
	if codes := occurrenceCodes(ds); !slices.Equal(codes, []string{"NAME.0001@", "TYPE.0006@"}) {
		t.Fatalf("check findings: %+v", ds)
	}
	prog.RecordCheckFailures(ds)

	want := []facts.Param{
		{Owner: "app::a::broken", Index: 0, Authority: []string{"Stdout"}, ExposesIO: true},
		{Owner: "app::a::broken", Index: 1, Authority: []string{"Clock"}},
		{Owner: "app::a::malformed", Index: 0},
		{Owner: "app::a::sibling", Index: 0, Authority: []string{"Allocator"}},
	}
	set := Facts(prog, macTarget)
	for i := range set.Params {
		p := &set.Params[i]
		p.Type = ""
		incomplete := set.Incomplete[facts.EdgeKey{Edge: "params", Owner: p.Owner}]
		if incomplete != (p.Owner != "app::a::sibling") {
			t.Errorf("params completeness for %s: incomplete=%t", p.Owner, incomplete)
		}
	}
	if !reflect.DeepEqual(set.Params, want) {
		t.Errorf("params: got %+v, want %+v", set.Params, want)
	}
}
