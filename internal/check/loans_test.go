package check

import (
	"os"
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

func TestLoansMilestone(t *testing.T) {
	mods := make(map[string]string)
	for name, path := range map[string]string{
		"app::codec::hot":      "../syntax/testdata/hot.pert",
		"app::os::decoder_abi": "../syntax/testdata/abi.pert",
	} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		mods[name] = string(src)
	}
	if ds := Loans(ownershipProgram(t, mods)); len(ds) != 0 {
		t.Fatalf("milestone loans: %+v", ds)
	}
}

func TestLoans(t *testing.T) {
	const writer = "fn w(x: write u8) { _ = x; } "
	const pair = "fn ws(x: write u8, y: read u8) { _ = x; _ = y; } "
	const tempView = "fn from_array(x: read [u8; 1]) -> View<Bytes> from x { return x[..]; } "
	const view = "fn sub(x: read Bytes) -> Option<View<Bytes>> from x { return checked_slice(x, 0, len(x)); } "
	cases := []struct {
		name, src string
		want      []string
	}{
		{"missing origin", "fn f(v: View<Bytes>) -> View<Bytes> { return v; }", []string{"LOAN.0005"}},
		{"origin names callee storage", "fn f(v: [u8; 1]) -> View<Bytes> from v { return v[..]; }", []string{"LOAN.0007"}}, // O19, O21 (T162, VOTE10)
		{"misplaced origin", "fn f(v: View<Bytes> from static) { _ = v; }", []string{"LOAN.0005"}},
		{"duplicate origin", "fn f(v: View<Bytes>) -> Option<View<Bytes> from v> from v { return Some(v); }", []string{"LOAN.0005"}},
		{"wrong origin through a local",
			"fn f(x: read Bytes, y: read Bytes) -> Option<View<Bytes> from x> { _ = x; let v = checked_slice(y, 0, len(y)); return match v { Some(s) => Some(s), None => None }; }",
			[]string{"LOAN.0006"}},
		{"wrong origin after a join",
			"fn f(b: bool, x: View<Text>, y: View<Text>) -> View<Text> from x { var z = x; if b { z = y; } return z; }",
			[]string{"LOAN.0006"}},
		{"constant match only checks the reached arm",
			"fn f(y: View<Text>) -> View<Text> from static { return match true { true => \"static\", false => y }; }", nil},
		{"static or named origin", "fn f(b: bool, x: View<Text>) -> View<Text> from x { return if b { x } else { \"text\" }; }", nil},
		{"aggregate from annotation", view + "fn f(x: read Bytes) -> Option<View<Bytes> from x> { return sub(x); }", nil},
		{"indirect call origin",
			"fn f(cb: fn(x: read Bytes) -> Option<View<Bytes>> from x, y: read Bytes) -> Option<View<Bytes>> from y { return cb(y); }", nil},
		{"nominal result",
			"enum E { V(View<Text>), Empty } fn f(x: View<Text>) -> E from x { return E::V(x); }", nil},
		{"nominal payload projects its own variant",
			"enum E { A(View<Text>), B(View<Text>) } fn f(c: bool, x: View<Text>, y: View<Text>) -> View<Text> from x { let e = if c { E::A(x) } else { E::B(y) }; return match e { E::A(a) => a, E::B(_) => \"static\" }; }", nil},
		{"a shared binding preserves every alternative's origin",
			"enum E { A(View<Text>), B(View<Text>) } fn f(c: bool, x: View<Text>, y: View<Text>) -> View<Text> from x { let e = if c { E::A(x) } else { E::B(y) }; return match e { E::A(a) | E::B(a) => a }; }", []string{"LOAN.0006"}},
		{"a shared binding projects a known second alternative",
			"enum E { A(View<Text>), B(View<Text>) } fn f(x: View<Text>) -> View<Text> from x { return match E::B(x) { E::A(a) | E::B(a) => a }; }", nil},
		{"a shared return checks the selected second alternative's origin",
			"enum E { A(View<Text>), B(View<Text>) } fn f(x: View<Text>) -> View<Text> from static { return match E::B(x) { E::A(a) | E::B(a) => a }; }", []string{"LOAN.0006"}},
		{"inline payload storage cannot supply a returned view",
			"enum E { A([u8; 2]), B([u8; 2]) } fn f(e: read E) -> View<Bytes> from e { return match e { E::A(a) | E::B(a) => a[..] }; }", nil}, // T152: the payload is bound at its place in e
		{"inline payload view still cannot escape through a returning call",
			"enum E { A([u8; 2]), B([u8; 2]) } fn id(v: View<Bytes>) -> View<Bytes> from v { return v; } fn f(e: read E) -> View<Bytes> from e { return match e { E::A(a) | E::B(a) => id(a[..]) }; }", nil}, // T152: the payload is bound at its place in e
		{"inline payload view can be used in its arm",
			"enum E { A([u8; 2]), B([u8; 2]) } fn f(e: read E) -> usize { return match e { E::A(a) | E::B(a) => len(a[..]) }; }", nil},
		{"inline payload view cannot survive its arm in a loop",
			"enum E { A([u8; 2]), B([u8; 2]) } fn f(first: read E, second: read E, n: u8) { let base = [0u8]; var v = base[..]; for i in 0..n { match (if i == 0 { first } else { second }) { E::A(a) | E::B(a) => { if i == 0 { v = a[..]; } else { _ = len(v); } } } } }", nil}, // T152: the payload is bound at its place in e
		{"inline payload view cannot supply a raw address",
			`enum E { A([u8; 2]), B([u8; 2]) } @trusted("test") fn f(e: read E) { match e { E::A(a) | E::B(a) => { _ = raw_data(a[..]); } } }`, nil}, // T152: the payload is bound at its place in e
		{"result borrowed from an aggregate's contained view",
			writer + "fn unwrap(o: read Option<View<Bytes>>) -> View<Bytes> from o { return match o { Some(v) => v, None => return unwrap(o) }; } fn f() { var a = [0u8]; let o = Some(a[..]); let v = unwrap(o); w(write a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"indexing a view of views preserves the element origin",
			"fn f(x: View<Text>) -> View<Text> from x { let a = [x]; let v = a[..]; return v[0]; }", nil},
		{"valid raw pointer provenance",
			"@trusted(\"test\") fn f(v: View<Bytes>) -> View<Bytes> from v { let p = raw_data(v); return raw_read_bytes(p, len(v)); }", nil},
		{"trusted invocation escape",
			"@trusted(\"test\") fn f(p: RawPtr<u8>) -> View<Bytes> from static { return raw_read_bytes(p, 1); }", []string{"LOAN.0006"}},
		{"view buffered through an array",
			writer + "fn f() { var a = [0u8]; let v = [a[..]]; w(write a[0]); _ = len(v[0]); }",
			[]string{"LOAN.0001"}},
		{"unused copy ends before the write",
			writer + "fn f() { var a = [0u8]; let v = a[..]; let copy_v = v; _ = len(copy_v); w(write a[0]); }", nil},
		{"branch without surviving use",
			writer + "fn f(b: bool) { var a = [0u8]; let v = a[..]; if b { w(write a[0]); } else { _ = len(v); } }", nil},
		{"loop keeps iteration view live",
			writer + "fn f() { var a = [0u8]; let v = a[..]; for x in v { w(write a[0]); _ = x; } }",
			[]string{"LOAN.0001"}},
		{"replacement invalidates a live view",
			"fn f() { var a = [0u8]; let v = a[..]; a = [1u8]; _ = len(v); }", []string{"LOAN.0007"}},
		{"block origin expires",
			"fn f() { let a = [0u8]; var v = a[..]; if true { let b = [1u8]; v = b[..]; } _ = len(v); }", []string{"LOAN.0007"}},
		{"killed local view is dead",
			"fn f() { var a = [0u8]; let b = [1u8]; var v = a[..]; v = b[..]; a = [2u8]; _ = len(v); }", nil},
		{"temporary read loan ends at the call",
			"fn f() { _ = len([0u8]); }", nil},
		{"derived temporary view used after the call",
			tempView + "fn f() { _ = len(from_array([0u8])); }", []string{"LOAN.0007"}},
		{"derived temporary view outlives its expression",
			tempView + "fn f() { let v = from_array([0u8]); _ = len(v); }", []string{"LOAN.0007"}},
		{"returned temporary view is reported once",
			tempView + "fn f(y: read [u8; 1]) -> View<Bytes> from y { return from_array([0u8]); }", []string{"LOAN.0006"}},
		{"arm-returned temporary view is reported once",
			tempView + "fn f(y: read [u8; 1], b: bool) -> View<Bytes> from y { match b { true => { return from_array([0u8]); }, false => { return from_array(y); } } }",
			[]string{"LOAN.0006"}},
		{"derived temporary view used after the call in a return",
			tempView + "fn f() -> usize { return len(from_array([0u8])); }", []string{"LOAN.0007"}},
		{"only one arm borrows a temporary",
			tempView + "fn f(b: bool) { let a = [1u8]; let v = from_array(if b { a } else { [0u8] }); _ = len(v); }",
			[]string{"LOAN.0007"}},
		{"borrowed payload stored",
			"fn f(o: read Option<[u8; 1]>) { match o { Some(x) => { let y = x; _ = y; }, None => {} } }",
			[]string{"LOAN.0004"}},
		{"incompatible call loans", pair + "fn f() { var x = 0u8; ws(write x, x); }", []string{"LOAN.0010"}},
		{"structural equality holds a shared loan of the left operand",
			"struct P { a: u8 } fn w(x: write P) -> P { x.a = 2; return P(a: 3); } fn f() { var x = P(a: 1); _ = x == w(write x); }",
			[]string{"LOAN.0010"}},
		{"structural inequality permits disjoint writes and releases both loans",
			"struct P { a: u8 } struct Q { a: P, b: P } fn w(x: write P) -> P { x.a = 2; return P(a: 3); } fn f() { var x = Q(a: P(a: 1), b: P(a: 1)); _ = x.a != w(write x.b); _ = x.a == x.a; _ = w(write x.a); }", nil},
		{"scalar equality reads the left value before a write",
			"fn w(x: write u8) -> u8 { x = 2; return x; } fn f() { var x = 1u8; _ = x == w(write x); }", nil},
		{"read loans terminate between calls", writer + "fn f() { var x = [0u8]; _ = len(x); w(write x[0]); }", nil},
		{"reservation rejects an overlapping RHS mutation",
			"fn w(x: write u8) -> u8 { return x; } fn f() { var x = 0u8; x = w(write x); }",
			[]string{"LOAN.0010"}},
		{"incompatible call indices",
			pair + "fn f() { var x = [0u8, 1u8]; ws(write x[0], x[1]); }", []string{"LOAN.0010"}},
		{"recursive input keeps loop analysis finite",
			"enum E { Leaf(View<Text>), Nest(E) } fn f(it: View<Bytes>) { var e = E::Leaf(\"x\"); for b in it { _ = b; e = E::Nest(e); } _ = e; }", nil},
		{"shared RHS read is compatible", "fn f() { var x = 0u8; x = x + 1; _ = x; }", nil},
		// T66: a write in a loop body against a view used after the loop.
		{"write in a while body, view used after",
			writer + "fn f(buf: write [u8; 4]) -> usize { let v = buf[..]; var i = 0usize; while i < 1 { w(write buf[0]); i += 1; } return len(v); }",
			[]string{"LOAN.0001"}},
		{"write in a while body, view dead after",
			writer + "fn f(buf: write [u8; 4]) { let v = buf[..]; _ = len(v); var i = 0usize; while i < 1 { w(write buf[0]); i += 1; } }", nil},
		{"view replaced in a while body survives through the back edge",
			writer + "fn f(c: bool) { var a = [0u8]; let b = [1u8]; var v = b[..]; while c { w(write a[0]); _ = len(v); v = a[..]; } }",
			[]string{"LOAN.0001"}},
		{"while false body is unreachable",
			writer + "fn f() { var a = [0u8]; let v = a[..]; while false { w(write a[0]); } _ = len(v); }", nil},
		{"write before continue in a while body",
			writer + "fn f(c: bool) { var a = [0u8]; let v = a[..]; var i = 0usize; while i < 2 { i += 1; if c { w(write a[0]); continue; } } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write before break in a while body",
			writer + "fn f(c: bool) { var a = [0u8]; let v = a[..]; while true { if c { w(write a[0]); break; } } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"view taken before break in a while body",
			writer + "fn f(c: bool) { var a = [0u8]; let b = [1u8]; var v = b[..]; while c { v = a[..]; if c { break; } v = b[..]; } w(write a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"while true leaves only at a break",
			writer + "fn f() { var a = [0u8]; let b = [1u8]; var v = a[..]; while true { v = b[..]; break; } w(write a[0]); _ = len(v); }", nil},
		{"write in a for range body, view used after",
			writer + "fn f(n: usize) { var a = [0u8]; let v = a[..]; for i in 0usize..n { w(write a[0]); _ = i; } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write before continue in a for range body",
			writer + "fn f(n: usize, c: bool) { var a = [0u8]; let v = a[..]; for i in 0usize..n { _ = i; if c { w(write a[0]); continue; } } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"view taken before break in a for range body",
			writer + "fn f(n: usize, c: bool) { var a = [0u8]; let b = [1u8]; var v = b[..]; for i in 0usize..n { _ = i; v = a[..]; if c { break; } v = b[..]; } w(write a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write in a for view body, view used after",
			writer + "fn f(it: View<Bytes>) { var a = [0u8]; let v = a[..]; for x in it { w(write a[0]); _ = x; } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write before break in a for view body",
			writer + "fn f(it: View<Bytes>, c: bool) { var a = [0u8]; let v = a[..]; for x in it { _ = x; if c { w(write a[0]); break; } } _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"view taken before continue in a for view body",
			writer + "fn f(it: View<Bytes>, c: bool) { var a = [0u8]; let b = [1u8]; var v = b[..]; for x in it { _ = x; v = a[..]; if c { continue; } v = b[..]; } w(write a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"view taken before break in a for view body",
			writer + "fn f(it: View<Bytes>, c: bool) { var a = [0u8]; let b = [1u8]; var v = b[..]; for x in it { _ = x; v = a[..]; if c { break; } v = b[..]; } w(write a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write to a field while another field is borrowed",
			writer + "struct P { a: [u8; 1], b: u8 } fn f() { var p = P(a: [0], b: 0); let v = p.a[..]; w(write p.b); _ = len(v); }", nil},
		{"write to the struct while a field is borrowed",
			"struct P { a: [u8; 1], b: u8 } fn g(p: write P) { _ = p; } fn f() { var p = P(a: [0], b: 0); let v = p.a[..]; g(write p); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"write to a field's element while the field is borrowed",
			writer + "struct P { a: [u8; 1], b: u8 } fn f() { var p = P(a: [0], b: 0); let v = p.a[..]; w(write p.a[0]); _ = len(v); }",
			[]string{"LOAN.0001"}},
		{"reassigning an array while its element is borrowed",
			"fn f() { var a = [[0u8], [1u8]]; let v = a[0][..]; a = [[2u8], [3u8]]; _ = len(v); }",
			[]string{"LOAN.0007"}},
		{"returned field borrow of a parameter", "struct P { a: [u8; 1] } fn f(p: read P) -> View<Bytes> from p { return p.a[..]; }", nil},
		{"write after the loop with the view dead",
			writer + "fn f(c: bool) { var a = [0u8]; while c { let v = a[..]; _ = len(v); if c { break; } } w(write a[0]); }", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ds := Loans(ownershipSource(t, c.src))
			var got []string
			for _, d := range ds {
				got = append(got, d.Code)
				if (d.Code == "LOAN.0001" || d.Code == "LOAN.0007" || d.Code == "LOAN.0010") &&
					(len(d.Related) != 1 || d.Related[0].Role != "surviving_use" || d.Related[0].Span == (diag.Span{})) {
					t.Errorf("missing surviving use on %+v", d)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("codes %v, want %v: %+v", got, c.want, ds)
			}
		})
	}
}

// Bodies does not accept explicit move syntax in T23. Exercise a typed
// move the same way the ownership pass does, without enlarging the subset.
func TestLoansTypedMove(t *testing.T) {
	prog := ownershipSource(t, "fn f() { let a = [0u8]; let v = a[..]; _ = ((a)); _ = len(v); }")
	for e, typ := range prog.Info.Types {
		outer, ok := e.(*syntax.ParenExpr)
		if !ok {
			continue
		}
		if inner, ok := outer.X.(*syntax.ParenExpr); ok {
			move := &syntax.MoveExpr{Place: inner.X, Sp: inner.Sp}
			outer.X = move
			prog.Info.Types[move] = typ
			break
		}
	}
	if ds := Loans(prog); len(ds) != 1 || ds[0].Code != "LOAN.0007" {
		t.Fatalf("typed move: %+v", ds)
	}
}

func TestLoansSkipUnsupportedBodies(t *testing.T) {
	prog := program(t, map[string]string{
		"app::a": unsupportedViewWorker + "fn f(t: read Threads) { var a = [0u8]; let v = a[..];" + unsupportedViewSplit + "_ = len(v); }",
	})
	for _, stage := range []func(*Program) []diag.Occurrence{Collect, Resolve, DeclTypes} {
		if ds := stage(prog); len(ds) != 0 {
			t.Fatalf("checking premises: %+v", ds)
		}
	}
	if ds := Bodies(prog, 64); len(ds) != 1 || ds[0].Code != "TOOL.0015" {
		t.Fatalf("subset diagnostics: %+v", ds)
	}
	if ds := Loans(prog); len(ds) != 0 {
		t.Fatalf("loan checker repeated subset diagnostics: %+v", ds)
	}
}
