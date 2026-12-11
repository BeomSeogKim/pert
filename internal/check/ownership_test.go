package check

import (
	"os"
	"slices"
	"testing"

	"pert/internal/diag"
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
		{"shared arm borrows a named payload",
			"enum E { A([u8; 1]), B([u8; 1]) } fn f(x: E) -> [u8; 1] { return match x { E::A(a) | E::B(a) => move(a) }; }", []string{"OWN.0008"}},
		{"shared arm owns an explicitly moved payload",
			"enum E { A([u8; 1]), B([u8; 1]) } fn f(x: E) -> [u8; 1] { return match move(x) { E::A(a) | E::B(a) => move(a) }; }", nil},
		{"shared arm cannot discard its owned Result payload",
			"enum E { A, B(Result<u8, u8>) } fn f(x: E) { match move(x) { E::A | E::B(_) => {} } }", []string{"RESULT.0001"}},
		{"shared arm cannot discard a required Result field",
			"struct Payload { v: Result<u8, u8> } enum E { A, B(Payload) } fn f(x: E) { match move(x) { E::A | E::B(_) => {} } }", []string{"RESULT.0001"}},
		{"shared arm can ignore a borrowed Result payload",
			"enum E { A, B(Result<u8, u8>) } fn f(x: read E) { match x { E::A | E::B(_) => {} } }", nil},
		{"shared arm does not discard an inactive Result payload",
			"enum E { A, B(Result<u8, u8>) } fn f() { match E::A { E::A | E::B(_) => {} } }", nil},
		{"shared arm cannot discard an active temporary Result payload",
			"enum E { A, B(Result<u8, u8>) } fn f() { match E::B(Ok(1)) { E::A | E::B(_) => {} } }", []string{"RESULT.0001"}},
		{"shared arm can discard an empty Option of Result in a fresh variant",
			"enum E { A, B(Option<Result<u8, u8>>) } fn f() { match E::B(None) { E::A | E::B(_) => {} } }", nil},
		{"shared arm cannot discard a Result in a Some payload",
			"enum E { A, B(Option<Result<u8, u8>>) } fn f() { match E::B(Some(Ok(1))) { E::A | E::B(_) => {} } }", []string{"RESULT.0001"}},
		{"shared arm can discard an obligation discharged by an earlier match",
			"enum E { A, B(Result<u8, u8>) } fn f() { let r: Result<u8, u8> = Ok(1); match r { Ok(_) => {}, Err(_) => {} } match E::B(move(r)) { E::A | E::B(_) => {} } }", nil},
		// E4, E5: Result obligations end with their owner whether or not
		// the value needs O34 cleanup.
		{"scope exit abandons a nested pending Result",
			"fn f() { let r: Option<Result<u8, u8>> = Some(Ok(1)); _ = r; }", []string{"RESULT.0001"}},
		{"scope exit with an empty Option of Result",
			"fn f() { let r: Option<Result<u8, u8>> = None; _ = r; }", nil},
		{"projected store replaces a pending Result",
			"struct Pair { value: Result<u8, u8> } fn f() -> Pair { var p = Pair(value: Ok(1)); p.value = Ok(2); return move(p); }",
			[]string{"RESULT.0001"}},
		// R05-5: a field store replaces that field's obligation only.
		{"field store beside a sibling's pending Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } fn f() -> Pair { var p = Pair(a: None, b: Ok(1)); p.a = Some(Ok(2)); return move(p); }",
			nil},
		{"field store replaces the field's own pending Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } fn f() -> Pair { var p = Pair(a: None, b: Ok(1)); p.a = Some(Ok(2)); p.a = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"field store after a conditional field store",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } fn f(flag: bool) -> Pair { var p = Pair(a: None, b: Ok(1)); if flag { p.a = Some(Ok(2)); } p.a = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"field store after the whole value is replaced",
			"struct Pair { a: Option<Result<u8, u8>>, b: u8 } fn f() -> Pair { var p = Pair(a: None, b: 1); p = Pair(a: Some(Ok(2)), b: 2); p.a = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"field store after a write borrow of the field",
			"fn w(x: write Option<Result<u8, u8>>) { x = None; } struct Pair { a: Option<Result<u8, u8>>, b: u8 } fn f() -> Pair { var p = Pair(a: None, b: 1); w(write p.a); p.a = None; return move(p); }",
			[]string{"RESULT.0001"}}, // E31: overwriting a possibly pending Result
		{"scope exit after field stores keeps the sibling's Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } fn f() { var p = Pair(a: None, b: Ok(1)); p.a = None; }",
			[]string{"RESULT.0001"}},
		// R06-9, B-11: a store into a nested field or a constant-indexed
		// element replaces that part's obligation only.
		{"nested field store beside a sibling's pending Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = Some(Ok(2)); return move(p); }",
			nil},
		{"nested field store replaces its own pending Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = Some(Ok(2)); p.h.a = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"nested field store over a pending sibling",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.b = Ok(2); return move(p); }",
			[]string{"RESULT.0001"}},
		{"enclosing field store after a nested store",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = None; p.h = Pair(a: None, b: Ok(3)); return move(p); }",
			[]string{"RESULT.0001"}},
		{"scope exit after a nested store keeps the sibling's Result",
			"struct Pair { a: Option<Result<u8, u8>>, b: Result<u8, u8> } struct Outer { h: Pair } fn f() { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = None; }",
			[]string{"RESULT.0001"}},
		{"element store beside a pending element",
			"fn f() -> [Option<Result<u8, u8>>; 2] { var p: [Option<Result<u8, u8>>; 2] = [None, Some(Ok(1))]; p[0usize] = Some(Ok(2)); return move(p); }",
			nil},
		{"element store over a pending element",
			"fn f() -> [Option<Result<u8, u8>>; 2] { var p: [Option<Result<u8, u8>>; 2] = [None, Some(Ok(1))]; p[1usize] = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"element store at an unknown index",
			"fn f(i: usize) -> [Option<Result<u8, u8>>; 2] { var p: [Option<Result<u8, u8>>; 2] = [None, Some(Ok(1))]; p[i] = None; return move(p); }",
			[]string{"RESULT.0001"}},
		{"element store into a field array",
			"struct S { v: [Option<Result<u8, u8>>; 2] } fn f() -> S { var s = S(v: [Some(Ok(1)), None]); s.v[1] = Some(Ok(2)); s.v[1] = None; return move(s); }",
			[]string{"RESULT.0001"}},
		{"element store into a field array beside a pending element",
			"struct S { v: [Option<Result<u8, u8>>; 2] } fn f() -> S { var s = S(v: [Some(Ok(1)), None]); s.v[1] = Some(Ok(2)); return move(s); }",
			nil},
		// E30: matching a field discharges that field's obligation only.
		{"match discharges a field's Result",
			"fn g() -> Result<u8, bool> { return Ok(1); } struct H { r: Result<u8, bool> } fn f() { let h = H(r: g()); match h.r { Ok(_) => {}, Err(_) => {} } }",
			nil},
		{"match on one field keeps a sibling's Result",
			"fn g() -> Result<u8, bool> { return Ok(1); } struct H { r: Result<u8, bool>, s: Result<u8, bool> } fn f() { let h = H(r: g(), s: g()); match h.r { Ok(_) => {}, Err(_) => {} } }",
			[]string{"RESULT.0001"}},
		// R05-2, E4, O37: a temporary lent to a read parameter ends at
		// call return, with or without cleanup.
		{"read temporary with a nested pending Result",
			"fn observe(x: read Option<Result<u8, u8>>) { _ = x; } fn f() { observe(Some(Ok(1))); }", []string{"RESULT.0001"}},
		{"read temporary with a pending Result",
			"fn observe(x: read Result<u8, u8>) { match x { Ok(_) => {}, Err(_) => {} } } fn mk() -> Result<u8, u8> { return Ok(1); } fn f() { observe(mk()); }",
			[]string{"RESULT.0001"}},
		{"read temporary in one arm of a conditional",
			"fn observe(x: read Option<Result<u8, u8>>) { _ = x; } fn f(flag: bool) { let x: Option<Result<u8, u8>> = None; observe(if flag { x } else { Some(Ok(1)) }); }",
			[]string{"RESULT.0001"}},
		{"read temporary without a Result",
			"fn observe(x: read Option<Result<u8, u8>>) { _ = x; } fn f(flag: bool) { let x: Option<Result<u8, u8>> = None; observe(None); observe(x); observe(if flag { x } else { None }); }",
			nil},
		{"separate arm cannot discard its owned Result payload",
			"enum E { A, B(Result<u8, u8>) } fn f(x: E) { match move(x) { E::A => {}, E::B(_) => {} } }", []string{"RESULT.0001"}},
		// E4, F4: obligations fold over every payload of a variant.
		{"discarded later payload holds a pending Result",
			"enum Hold { Pair(Buffer, Result<u8, u8>) } fn f(x: Buffer) { _ = Hold::Pair(move(x), Ok(1)); }", []string{"RESULT.0001"}},
		// S16: a final `_` matches only values not matched earlier.
		{"wildcard after a known literal match does not reach the join",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); match 1u8 { 1 => {}, _ => { sink(move(p)); } } return p.x; }",
			nil},
		// R05-7, S16: nor does a loop exit the shadowed arm takes.
		{"shadowed wildcard break does not reach the loop exit",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); while true { match 1u8 { 1 => { break; }, _ => { sink(move(p)); break; } } } return p.x; }",
			nil},
		{"shadowed wildcard continue does not reach the loop head",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); while true { match 1u8 { 1 => { break; }, _ => { sink(move(p)); continue; } } } return p.x; }",
			nil},
		{"shadowed wildcard value arm break does not reach the loop exit",
			"fn f(b: Buffer) { while true { _ = match 1u8 { 1 => 0u8, _ => break }; drop(move(b)); break; } }",
			nil},
		{"loop inside a shadowed wildcard keeps its own exits",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); while true { match 1u8 { 1 => { break; }, _ => { while true { sink(move(p)); break; } _ = p.x; break; } } } return p.x; }",
			[]string{"OWN.0002"}},
		{"selected wildcard break reaches the loop exit",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); while true { match 2u8 { 1 => { break; }, _ => { sink(move(p)); break; } } } return p.x; }",
			[]string{"OWN.0002"}},
		{"wildcard selected by a known literal",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); match 2u8 { 1 => {}, _ => { sink(move(p)); } } return p.x; }",
			[]string{"OWN.0002"}},
		{"wildcard after a known literal match is still checked",
			"struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } fn f() -> u8 { let p = Pair(x: 5); match 1u8 { 1 => {}, _ => { sink(move(p)); sink(move(p)); } } return p.x; }",
			[]string{"OWN.0002"}},
		{"wildcard value after a known literal match",
			"struct Pair { x: u8 } fn sink(p: Pair) -> u8 { return p.x; } fn f() -> u8 { let p = Pair(x: 5); return match 1u8 { 1 => p.x, _ => sink(move(p)) } + p.x; }",
			nil},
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

// O4, O36: explicit moves written in source.
func TestOwnershipMoveFlow(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"definite move", "fn f(x: [u8; 1]) { _ = move(x); _ = x; }", []string{"OWN.0002"}},
		{"parenthesized place", "fn f(x: [u8; 1]) { _ = move((x)); _ = x; }", []string{"OWN.0002"}},
		{"mixed if", "fn f(b: bool, x: [u8; 1]) { if b { _ = move(x); } _ = x; }", []string{"OWN.0003"}},
		{"all arms move",
			"fn f(b: bool, x: [u8; 1]) { _ = match b { true => move(x), false => move(x) }; _ = x; }",
			[]string{"OWN.0002"}},
		{"mixed match",
			"fn f(b: bool, x: [u8; 1]) { _ = match b { true => move(x), false => x }; _ = x; }",
			[]string{"OWN.0003"}},
		{"whole reinitialization", "fn f() { var x = [1u8]; _ = move(x); x = [2u8]; _ = x[0]; }", nil},
		{"return path excluded",
			"fn f(b: bool, x: [u8; 1]) -> [u8; 1] { if b { return move(x); } return move(x); }",
			nil},
		{"left-to-right arguments",
			"fn take(a: [u8; 1], b: read [u8; 1]) { _ = a; _ = b; } fn f(x: [u8; 1]) { take(move(x), x); }",
			[]string{"OWN.0002"}},
		{"short circuit joins the skipped path",
			"fn take(a: [u8; 1]) -> bool { _ = a; return true; } fn f(b: bool, x: [u8; 1]) { _ = b && take(move(x)); _ = x; }",
			[]string{"OWN.0003"}},
		{"known short circuit skips the move",
			"fn take(a: [u8; 1]) -> bool { _ = a; return true; } fn f(x: [u8; 1]) { _ = false && take(move(x)); _ = x; }",
			nil},
		{"loop back edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = move(x); } _ = x; }",
			[]string{"OWN.0003", "OWN.0003"}},
		{"continue edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = move(x); _ = if true { continue } else { () }; } _ = x; }",
			[]string{"OWN.0003", "OWN.0003"}},
		{"break edge",
			"fn f(a: View<Bytes>, x: [u8; 1]) { for y in a { _ = y; _ = move(x); _ = if true { break } else { () }; } _ = x; }",
			[]string{"OWN.0003"}},
		{"loop reinitialization",
			"fn f(a: View<Bytes>) { var x = [1u8]; for y in a { _ = move(x); x = [y]; } _ = x; }",
			nil},
		{"move out of aggregate", "fn f(a: [[u8; 1]; 1]) { _ = move(a[0]); }", []string{"OWN.0004"}},
		{"move out of borrowed parameter", "fn f(a: read [u8; 1]) { _ = move(a); }", []string{"OWN.0008"}},
		{"move whole match subject",
			"fn f(a: Option<[u8; 1]>) -> [u8; 1] { return match move(a) { Some(x) => move(x), None => [0u8] }; }", nil},
		{"move payload from a fresh match subject",
			"fn f() -> [u8; 1] { return match Some([1u8]) { Some(x) => move(x), None => [0u8] }; }", nil},
		{"moved local restored by assignment",
			"fn f() { var x = [1u8]; _ = move(x); x = [2u8]; _ = move(x); x = [3u8]; _ = x[0]; }", nil},
		{"branch move restored by assignment",
			"fn f(b: bool) { var x = [1u8]; if b { _ = move(x); x = [2u8]; } _ = x[0]; }", nil},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, test.src), test.want)
		})
	}
}

// O38, SYN.0009: a move operand of place syntax must be stored in a local
// or parameter, and a[..] lends storage instead; the operand of the error
// is the place. move(a) moves the whole array and move(a[0]) stays O5.
func TestBodiesMovePlaceForms(t *testing.T) {
	for _, tc := range []struct{ src, operand string }{
		{"const K: [u8; 1] = [1u8]; fn f() { _ = move(K); }", "K"},
		{"fn g() {} fn f() { _ = move(g); }", "g"},
		{"fn f() { var x = [1u8]; _ = move(x[..]); }", "x[..]"},
		{"fn f() { var x = [1u8]; _ = move((x[..])); }", "(x[..])"},
	} {
		prog := program(t, map[string]string{"app::a": tc.src})
		Collect(prog)
		Resolve(prog)
		DeclTypes(prog)
		ds := Bodies(prog, 64)
		if len(ds) != 1 || ds[0].Code != "SYN.0009" {
			t.Errorf("%s: expected SYN.0009, got %+v", tc.src, ds)
			continue
		}
		if sp := ds[0].Span.(diag.Span); tc.src[sp.Start:sp.End] != tc.operand {
			t.Errorf("%s: the error spans %q", tc.src, tc.src[sp.Start:sp.End])
		}
		assertOwnershipCodes(t, prog, nil)
	}
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"fn f() { var x = [1u8]; _ = move(x); }", nil},
		{"fn f() { var x = [[1u8]]; _ = move(x[0]); }", []string{"OWN.0004"}},
	} {
		assertOwnershipCodes(t, ownershipSource(t, tc.src), tc.want)
	}
}

// O5: moving a field out of its owner is an error, also through grouping,
// an element or another field, and of a copying field.
func TestOwnershipFieldMove(t *testing.T) {
	for _, src := range []string{
		"struct S { a: [u8; 1] } fn f(s: S) { _ = move(s.a); }",
		"struct S { a: u8 } fn f() -> u8 { let s = S(a: 1); return move((s).a); }",
		"struct T { b: [u8; 1] } struct S { t: T } fn f(s: S) -> T { return move(s.t); }",
		"struct S { a: [u8; 1] } fn f(s: [S; 1]) -> [u8; 1] { return move(s[0].a); }",
	} {
		assertOwnershipCodes(t, ownershipSource(t, src), []string{"OWN.0004"})
	}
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
