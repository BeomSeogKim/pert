package check

import (
	"os"
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

func TestOwnershipMilestone(t *testing.T) {
	hot, err := os.ReadFile("../syntax/testdata/hot.pert")
	if err != nil {
		t.Fatal(err)
	}
	abi, err := os.ReadFile("../syntax/testdata/abi.pert")
	if err != nil {
		t.Fatal(err)
	}
	prog := ownershipProgram(t, map[string]string{
		"app::codec::hot":      string(hot),
		"app::os::decoder_abi": string(abi),
	})
	if ds := Ownership(prog); len(ds) != 0 {
		t.Fatalf("milestone ownership: %+v", ds)
	}
}

func TestOwnershipCopyClasses(t *testing.T) {
	cases := []struct {
		name, decl, typ string
	}{
		{name: "integer", typ: "u8"},
		{name: "float", typ: "f64"},
		{name: "bool", typ: "bool"},
		{name: "char", typ: "char"},
		{name: "unit", typ: "()"},
		{name: "fieldless enum", decl: "enum Tag { First, Second }", typ: "Tag"},
		{name: "function", typ: "fn(u8) -> u8"},
		{name: "C callback", typ: "extern(C) fn(u8) -> u8"},
		{name: "raw pointer", typ: "RawPtr<RawPtr<u8>>"},
		{name: "view", typ: "View<Bytes>"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			src := test.decl + "\nfn take(x: " + test.typ + ") { _ = x; }\n" +
				"fn copy_twice(x: read " + test.typ + ") { let a = x; take(x); take(a); }"
			if ds := Ownership(ownershipSource(t, src)); len(ds) != 0 {
				t.Fatalf("copy ownership: %+v", ds)
			}
		})
	}
}

func TestOwnershipUses(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"named array initializer", "fn f(x: [u8; 1]) { let a = x; _ = a; }", []string{"OWN.0001"}},
		{"named option assignment", "fn f(a: Option<u8>) { var x: Option<u8> = None; x = a; _ = x; }", []string{"OWN.0001"}},
		{"named result return", "fn f(a: Result<u8, bool>) -> Result<u8, bool> { return a; }", []string{"OWN.0001"}},
		{"named payload enum call",
			"enum E { N, Y(u8) } fn take(x: E) { _ = x; } fn f(x: E) { take(x); }",
			[]string{"OWN.0001"}},
		{"named constructor payload", "fn f(x: [u8; 1]) -> Option<[u8; 1]> { return Some(x); }", []string{"OWN.0001"}},
		{"named array element", "fn f(x: [u8; 1]) -> [[u8; 1]; 1] { return [x]; }", []string{"OWN.0001"}},
		{"if arm retains its place", "fn f(b: bool, x: [u8; 1]) -> [u8; 1] { return (if b { (x) } else { [1u8] }); }", []string{"OWN.0001"}},
		{"match arm retains its place", "fn f(b: bool, x: [u8; 1]) -> [u8; 1] { return match b { true => x, false => [1u8] }; }", []string{"OWN.0001"}},
		{"fresh constructions",
			"fn make() -> [u8; 1] { return [0u8]; } fn f(b: bool) -> Option<[u8; 1]> { return if b { Some(make()) } else { None }; }", nil},
		{"owned projection", "fn f(x: [[u8; 1]; 1]) -> [u8; 1] { return x[0]; }", []string{"OWN.0004"}},
		{"shared parameter", "fn f(x: read [u8; 1]) -> [u8; 1] { return x; }", []string{"OWN.0008"}},
		{"exclusive parameter", "fn f(x: write [u8; 1]) -> [u8; 1] { return x; }", []string{"OWN.0008"}},
		{"view projection", "fn f(x: View<Slice<[u8; 1]>>) -> [u8; 1] { return x[0]; }", []string{"OWN.0008"}},
		{"borrowed match payload",
			"fn f(x: Option<[u8; 1]>) -> [u8; 1] { return match (x) { Some(a) => a, None => [0u8] }; }", []string{"OWN.0008"}},
		{"owned match payload",
			"fn f() -> u8 { return match Some([3u8]) { Some(a) => a[0], None => 0 }; }", nil},
		{"borrowed iteration binding",
			"fn take(x: [u8; 1]) { _ = x; } fn f(x: View<Slice<[u8; 1]>>) { for a in x { take(a); } }",
			[]string{"OWN.0008"}},
		{"mode mismatch",
			"fn r(x: read u8) { _ = x; } fn w(x: write u8) { _ = x; } fn v(x: u8) { _ = x; } fn f() { var x = 1u8; r(write x); w(x); v(write x); }",
			[]string{"LOAN.0003", "LOAN.0003", "LOAN.0003"}},
		{"intrinsic mode mismatch",
			"fn f(x: read Bytes, n: usize) { match load_be<u32>(write x, n) { Ok(_) => {}, Err(_) => {} } _ = len(write x); }",
			[]string{"LOAN.0003", "LOAN.0003"}},
		{"immutable write argument",
			"fn w(x: write u8) { _ = x; } fn f(p: u8, q: read u8, v: View<Bytes>) { let x = 1u8; w(write x); w(write p); w(write q); w(write v[0]); }",
			[]string{"LOAN.0002", "LOAN.0002", "LOAN.0002", "LOAN.0002"}},
		{"valid argument modes",
			"fn w(x: write u8) { _ = x; } fn r(x: read u8) { _ = x; } fn f(p: write u8) { var a = [1u8]; let h: fn(write u8) = w; h(write a[0]); w(write p); r(1u8); }",
			nil},
		{"read borrows an aggregate temporary", "fn r(x: read [u8; 1]) { _ = x[0]; } fn f() { r([1u8]); }", nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, test.src), test.want)
		})
	}
}

// Bodies does not yet type MoveExpr. These fixtures use nested parentheses
// as test markers for an explicit move, then attach the already checked
// place type to the inserted move node.
func TestOwnershipMoveFlow(t *testing.T) {
	cases := []struct {
		name, src string
		moves     int
		want      []string
	}{
		{"definite move", "fn f(x: [u8; 1]) { _ = ((x)); _ = x; }", 1, []string{"OWN.0002"}},
		{"mixed if", "fn f(b: bool, x: [u8; 1]) { if b { _ = ((x)); } _ = x; }", 1, []string{"OWN.0003"}},
		{"all arms move",
			"fn f(b: bool, x: [u8; 1]) { _ = match b { true => ((x)), false => ((x)) }; _ = x; }",
			2, []string{"OWN.0002"}},
		{"mixed match",
			"fn f(b: bool, x: [u8; 1]) { _ = match b { true => ((x)), false => x }; _ = x; }",
			1, []string{"OWN.0003"}},
		{"whole reinitialization", "fn f() { var x = [1u8]; _ = ((x)); x = [2u8]; _ = x[0]; }", 1, nil},
		{"return path excluded",
			"fn f(b: bool, x: [u8; 1]) -> [u8; 1] { if b { return ((x)); } return ((x)); }",
			2, nil},
		{"left-to-right arguments",
			"fn take(a: [u8; 1], b: read [u8; 1]) { _ = a; _ = b; } fn f(x: [u8; 1]) { take(((x)), x); }",
			1, []string{"OWN.0002"}},
		{"short circuit joins the skipped path",
			"fn take(a: [u8; 1]) -> bool { _ = a; return true; } fn f(b: bool, x: [u8; 1]) { _ = b && take(((x))); _ = x; }",
			1, []string{"OWN.0003"}},
		{"known short circuit skips the move",
			"fn take(a: [u8; 1]) -> bool { _ = a; return true; } fn f(x: [u8; 1]) { _ = false && take(((x))); _ = x; }",
			1, nil},
		{"loop back edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = ((x)); } _ = x; }",
			1, []string{"OWN.0003", "OWN.0003"}},
		{"continue edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = ((x)); _ = if true { continue } else { () }; } _ = x; }",
			1, []string{"OWN.0003", "OWN.0003"}},
		{"break edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = ((x)); _ = if true { break } else { () }; } _ = x; }",
			1, []string{"OWN.0003"}},
		{"loop reinitialization",
			"fn f(a: View<Bytes>) { var x = [1u8]; for y in a { _ = ((x)); x = [y]; } _ = x; }",
			1, nil},
		{"move out of aggregate", "fn f(a: [[u8; 1]; 1]) { _ = ((a[0])); }", 1, []string{"OWN.0004"}},
		{"move out of borrowed parameter", "fn f(a: read [u8; 1]) { _ = ((a)); }", 1, []string{"OWN.0008"}},
		{"move whole match subject",
			"fn f(a: Option<[u8; 1]>) -> [u8; 1] { return match ((a)) { Some(x) => ((x)), None => [0u8] }; }", 2, nil},
		{"move payload from a fresh match subject",
			"fn f() -> [u8; 1] { return match Some([1u8]) { Some(x) => ((x)), None => [0u8] }; }", 1, nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			prog := ownershipSource(t, test.src)
			count := 0
			for expr, typ := range prog.Info.Types {
				if outer, ok := expr.(*syntax.ParenExpr); ok {
					if marker, ok := outer.X.(*syntax.ParenExpr); ok {
						move := &syntax.MoveExpr{Place: marker.X, Sp: marker.Sp}
						outer.X = move
						prog.Info.Types[move] = typ
						count++
					}
				}
			}
			if count != test.moves {
				t.Fatalf("typed %d move markers, want %d", count, test.moves)
			}
			assertOwnershipCodes(t, prog, test.want)
		})
	}
}

func TestOwnershipSkipsRejectedMove(t *testing.T) {
	prog := program(t, map[string]string{"app::a": "fn f(x: [u8; 1]) { _ = move(x); _ = x; }"})
	Collect(prog)
	Resolve(prog)
	DeclTypes(prog)
	if ds := Bodies(prog, 64); len(ds) != 1 || ds[0].Code != "TOOL.0011" {
		t.Fatalf("expected Bodies to reject untyped move, got %+v", ds)
	}
	assertOwnershipCodes(t, prog, nil)
}

func ownershipSource(t *testing.T, src string) *Program {
	t.Helper()
	return ownershipProgram(t, map[string]string{"app::a": src})
}

func ownershipProgram(t *testing.T, modules map[string]string) *Program {
	t.Helper()
	prog := program(t, modules)
	for _, stage := range []func(*Program) []diag.Occurrence{
		Collect, Resolve, DeclTypes, func(p *Program) []diag.Occurrence { return Bodies(p, 64) },
	} {
		if ds := stage(prog); len(ds) != 0 {
			t.Fatalf("checking premises: %+v", ds)
		}
	}
	return prog
}

func assertOwnershipCodes(t *testing.T, prog *Program, want []string) {
	t.Helper()
	ds := Ownership(prog)
	got := make([]string, 0, len(ds))
	for _, d := range ds {
		got = append(got, d.Code)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("codes %v, want %v; diagnostics: %+v", got, want, ds)
	}
}
