package check

import (
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
	"pert/internal/types"
)

// H9, O15: stage 0 cannot pass a whole view-bearing half to a worker.
const unsupportedViewWorker = "fn worker(xs: read Slice<View<Bytes>>) { _ = len(xs); } "
const unsupportedViewSplit = `
	let bytes = [0u8];
	var views = [bytes[..]];
	split_write(write views[..], 0usize) as left, _ {
		thread::spawn(t, worker(left)) as h { thread::join(move(h)); } else (_) {}
	} else {}
`

func TestBodiesStatementsAndValues(t *testing.T) {
	src := `
const count: usize = 2;
const step: usize = 1;
const selected: usize = if true { convert<usize>(2u8) } else { 0 - 1 };
enum Tag { A, B(u16) }
fn identity(x: u16) -> u16 { return x; }
fn borrow(xs: read Slice<u16>) -> usize { return len(xs); }
fn exercise(flag: bool, tag: Tag) -> u16 {
	let pick: fn(u16) -> u16 = identity;
	let a: [u16; 3] = [4; count + step];
	let b = [3, pick(4)];
	let c: [u8; 2] = [0; match true { true => selected, false => 7 }];
	_ = c;
	let index: usize = borrow(a[..]);
	var n: u16 = a[0] + b[1];
	if !flag || flag && true { n = 1 + pick(2) * n - 1; }
	else { n = match tag { Tag::A => 1, Tag::B(v) => v }; }
	match flag {
		true => { _ = Tag::A; _ = Tag::B(n); },
		false => { (); }
	}
	for x in a[..] {
		n = if x < n { break } else if x >= n { continue } else { x };
	}
	return if flag { return 4 } else { n };
}
fn peer_inference(x: Option<u16>, flag: bool) {
	let y = 1 + match x { Some(v) => v, None => 0 };
	let z = if flag { 1 } else { match x { Some(v) => v, None => 0 } };
	_ = y + z;
}
fn literal_patterns(x: i8) -> u8 {
	return match x { -128 => 1, 0x0i8 => 2, _ => 3 };
}
fn options(x: u16) -> Option<u16> {
	let o = if x != 0 { None } else { Some(x) };
	return o;
}
fn text_and_scalars() -> bool {
	let ch = 'x';
	let t = "abc";
	_ = len(t);
	let r: f32 = -2.5;
	return (ch <= 'y') && r == -2.5f32;
}
fn completion(flag: bool) -> u8 {
	if flag { return 1; } else { return 2; }
}
`
	if got := bodyCodes(t, map[string]string{"app::a": src}); got != "" {
		t.Errorf("valid statements and expressions: %s", got)
	}
}

func TestBodiesDiagnosticCoverage(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"initializer", "const x: u32 = true;", "TYPE.0001"},
		{"arm type", "fn f(x: bool) { let a = if x { 1u8 } else { false }; }", "TYPE.0001"},
		{"nominal identity", "enum A { V } enum B { V } fn f() -> bool { return A::V == B::V; }", "TYPE.0001"},
		{"array identity", "fn f(a: [u8; 1], b: [u8; 2]) -> bool { return a == b; }", "TYPE.0001"},
		{"unconstrained arithmetic", "fn f() { let a = 1; }", "TYPE.0002"},
		{"unconstrained constructor", "fn f() { _ = None; }", "TYPE.0002"},
		{"context range", "const x: i8 = -129;", "TYPE.0003"},
		{"signed suffix range", "const x: i8 = -129i8;", "TYPE.0003"},
		{"views with different origins", "fn f(a: read [u8; 2]) -> bool { return a[..] == \"foo\"; }", "TYPE.0004"},
		{"structural equality with view", "fn f(a: [View<Bytes>; 1]) -> bool { return a == a; }", "TYPE.0004"},
		{"ordering bool", "fn f() -> bool { return true < false; }", "TYPE.0004"},
		{"total range", "fn f(x: i8) -> u16 { return convert<u16>(x); }", "TYPE.0005"},
		{"load generic domain", "fn f(s: read Bytes) { _ = load_be<usize>(s, 0); }", "TYPE.0006"},
		{"generic count", "fn f() { _ = convert<u8, u8>(1u8); }", "TYPE.0006"},
		{"positional argument count", "fn f(x: u8) {} fn g() { f(); }", "TYPE.0007"},
		{"constructor count", "enum E { V(u16) } fn f() { _ = E::V(); }", "TYPE.0007"},
		{"repeat move at zero", "fn f(a: [u8; 1]) { _ = [a; 0]; }", "TYPE.0008"},
		{"missing explicit array borrow", "fn f(s: read Bytes) {} fn g(a: [u8; 2]) { f(a); }", "TYPE.0009"},
		{"invalid slice", "fn f(x: bool) { _ = checked_slice(x, 0, 1); }", "TYPE.0009"},
		{"slice of a temporary", "fn f() { _ = [1u8][..]; }", "TYPE.0009"},
		{"index type", "fn f(a: [u8; 2]) { _ = a[0u8]; }", "TYPE.0010"},
		{"text index", "fn f() { _ = \"abc\"[1]; }", "TYPE.0010"},
		{"function mode mismatch", "fn f(x: read u8) {} fn g() { let h: fn(u8) = f; }", "TYPE.0021"},
		{"layout of an unsized type", "fn f() -> usize { return sizeof(Bytes); }", "TYPE.0012"},
		{"alignment of text", "fn f() -> usize { return alignof(Text); }", "TYPE.0012"},
		{"layout of a by-value cycle", "struct A { b: B } struct B { a: A } fn f() -> usize { return sizeof(A); }", "TYPE.0012"},
		{"layout beyond usize", "fn f() -> usize { return sizeof([[u64; 0x1000000000]; 0x1000000000]); }", "TYPE.0012"},
		{"offset in a non-struct", "fn f() -> usize { return offsetof(u32, x); }", "TYPE.0012"},
		{"offset of a missing field", "struct S { a: u8 } fn f() -> usize { return offsetof(S, b); }", "TYPE.0012"},
		{"Pert function as C callback", "fn g(x: u32) -> u32 { return x; } fn f() { let h: extern(C) fn(u32) -> u32 = g; }", "ABI.0002"},
		{"C callback as Pert function", "fn f(c: extern(C) fn(u32) -> u32) { let h: fn(u32) -> u32 = c; }", "ABI.0002"},
		// A35: naming an @export in Pert gives the T25 function value, not
		// the C entry point; C obtains that pointer on its own side.
		{"Pert export as C callback", "@export(\"p_twice\") fn twice(x: u32) -> u32 { return x + x; } fn f() { let h: extern(C) fn(u32) -> u32 = twice; }", "ABI.0002"},
		{"Pert export as Pert function", "@export(\"p_twice\") fn twice(x: u32) -> u32 { return x + x; } fn f() { let h: fn(u32) -> u32 = twice; }", ""},
		{"data pointer as C callback", "@trusted(\"p\") fn f(p: RawPtr<u8>) { let h: extern(C) fn() = p; }", "ABI.0002"},
		{"call through a data pointer", "@trusted(\"p\") fn f(p: RawPtr<u8>) { p(); }", "ABI.0002"},
		{"untrusted C callback call", "fn f(c: extern(C) fn(u32) -> u32) -> u32 { return c(1); }", "AUTH.0008"},
		{"iteration source", "fn f(a: u16) { for x in a { _ = x; } }", "TYPE.0022"},
		{"pattern arity", "fn f(a: Option<u16>) { match a { Some => {}, None => {} } }", "TYPE.0023"},
		{"builtin wildcard", "fn f(a: Option<u16>) { match a { Some(_) => {}, _ => {} } }", "TYPE.0024"},
		{"unused binding", "fn f(a: Option<u16>) { match a { Some(v) => {}, None => {} } }", "TYPE.0025"},
		{"intrinsic domain", "fn f() { _ = checked_add(true, false); }", "TYPE.0027"},
		{"raw intrinsic domain", "fn f(p: RawPtr<bool>) { raw_store(p, true); }", "TYPE.0027"},
		{"missing return", "fn f(x: bool) -> u8 { if x { return 1; } }", "FLOW.0001"},
		{"outside loop arm", "fn f(x: bool) -> u8 { return if x { break } else { 1 }; }", "FLOW.0002"},
		{"match coverage", "fn f(x: bool) { match x { true => {} } }", "FLOW.0003"},
		{"enum coverage", "enum E { A, B } fn f(x: E) -> u8 { return match x { E::A => 1 }; }", "FLOW.0003"},
		{"literal overlap", "fn f(x: u8) { match x { 0x1 => {}, 1u8 => {}, _ => {} } }", "FLOW.0004"},
		{"implicit discard", "fn f() { true; }", "FLOW.0005"},
		{"result discard", "fn f(v: Result<u8, bool>) { _ = v; }", "RESULT.0001"},
		{"result compared as a temporary", "fn f(v: Result<u8, bool>) -> bool { return Ok(1u8) == v; }", "RESULT.0001"},
		{"result call compared", "fn g() -> Result<u8, bool> { return Ok(1); } fn f(v: Result<u8, bool>) -> bool { return v != g(); }", "RESULT.0001"},
		{"result in an aggregate compared", "fn f(v: Option<Result<u8, bool>>) -> bool { return v == Some(Ok(1u8)); }", "RESULT.0001"},
		{"result in a later payload compared", "enum E { Pair(u8, Result<u8, u8>) } fn f(v: read E) -> bool { return v == E::Pair(1, Ok(1)); }", "RESULT.0001"}, // E28, F4
		{"results in later payloads of both operands", "enum E { Pair(u8, Result<u8, u8>) } fn f() -> bool { return E::Pair(0, Ok(1)) == E::Pair(0, Ok(2)); }", "RESULT.0001 RESULT.0001"},
		{"result in an inactive variant", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } fn f() -> bool { return E::Plain(1) == E::Plain(2); }", ""},
		// R05-6, O36: each value-producing arm of a conditional operand is classified.
		{"result in no conditional arm", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } fn f(flag: bool) -> bool { return (if flag { E::Plain(1) } else { E::Plain(2) }) == E::Plain(2); }", ""},
		{"result in no reachable match arm", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } fn f(flag: bool) -> bool { return (match flag { true => E::Plain(1), false => return false }) == E::Plain(2); }", ""},
		{"result in a later conditional arm", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } fn f(flag: bool) -> bool { return E::Plain(2) == (if flag { E::Plain(1) } else { E::Pair(2, Ok(1)) }); }", "RESULT.0001"},
		{"result in no conditional payload", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } fn f(flag: bool) -> bool { return Some(if flag { E::Plain(1) } else { E::Plain(2) }) == None; }", ""},
		{"result in an inactive nested variant", "enum E { Plain(u8), Pair(u8, Result<u8, u8>) } struct S { values: [E; 1] } fn f() -> bool { return S(values: [E::Plain(1)]) == S(values: [E::Plain(2)]); }", ""},
		{"variant without a result compared", "fn f(v: Option<Result<u8, bool>>) -> bool { return v == None; }", ""},
		{"result moved into a comparison", "fn f(v: Result<u8, bool>, w: Result<u8, bool>) -> bool { return move(v) == w; }", "RESULT.0001"},
		{"result assert_eq on a temporary", "fn f(v: Result<u8, bool>) { assert_eq(v, Err(true)); }", "RESULT.0001"},
		{"result places compared", "struct S { r: Result<u8, bool> } fn f(v: Result<u8, bool>, s: S) -> bool { return v == s.r; }", ""},
		{"ordered struct comparison", "struct S { a: u8 } fn f(x: S, y: S) -> bool { return x < y; }", "TYPE.0004"},
		{"text equality", "fn f(x: View<Text>) -> bool { return x == x; }", "TYPE.0004"},
		{"repeat nonconstant", "fn f(x: usize) { _ = [0u8; x]; }", "CONST.0002"},
		{"repeat cycle", "const n: usize = n; fn f() { _ = [0u8; n]; }", "CONST.0001"},
		{"repeat overflow", "fn f() { _ = [0u8; 0 - 1]; }", "CONST.0003"},
		{"constant cycle", "const a: u8 = b; const b: u8 = a + 1;", "CONST.0001 CONST.0001"},
		{"constant self cycle", "const a: bool = !a;", "CONST.0001"},
		{"unselected arm is no cycle", "const a: u8 = if true { 1 } else { a };", ""},
		{"constant overflow", "const a: u8 = 200; const b: u8 = a + 100;", "CONST.0003"},
		{"constant overflow in another constant", "const a: i8 = -100 - 100; const b: i8 = a;", "CONST.0003"},
		{"return in a constant", "const a: u8 = match true { _ => return 1 };", "CONST.0002"},
		{"out-of-subset statement", unsupportedViewWorker + "fn f(t: read Threads) {" + unsupportedViewSplit + "}", "TOOL.0015"},
		{"uncertain unsupported completion", unsupportedViewWorker + "fn f(t: read Threads) -> u8 {" + unsupportedViewSplit + "}", "TOOL.0015"},
		// H14 (T139): the atomic rows are checked; TestAtomicBodies.
		{"atomic intrinsic", "fn f() { _ = atomic_u32(0u32); }", ""},
		// T9, T15, O1, O2, O8: large whole values are checked in
		// the same contexts as smaller aggregates.
		{"large repeat binding", "fn f(i: usize) -> u8 { var a = [7u8; 65537]; a[i] = 1u8; return a[0usize]; }", ""},
		{"large whole value let", "fn f() -> u8 { let a = [7u8; 70000]; let b = move(a); return b[0usize]; }", ""},
		{"large whole value return", "fn mk() -> [u8; 70000] { return [7u8; 70000]; }", ""},
		{"large whole value argument", "fn g(a: [u8; 70000]) -> u8 { return a[0usize]; } fn f() -> u8 { let a = [7u8; 70000]; return g(copy(a)); }", ""},
		{"large repeat argument", "fn g(a: read [u8; 70000]) -> u8 { return a[0usize]; } fn f() -> u8 { return g([7u8; 70000]); }", ""},
		{"large read argument place", "fn g(a: read [u8; 70000]) -> u8 { return a[0usize]; } fn f() -> u8 { let a = [7u8; 70000]; return g(a); }", ""},
		{"large struct field", "struct B { d: [u8; 70000] } fn f() -> u8 { let b = B(d: [7u8; 70000]); return b.d[0usize]; }", ""},
		{"large row as a value", "fn f(m: read [[u8; 9000]; 2], i: usize) -> u8 { let r = m[i]; return r[0usize]; }", ""},
		{"large row element", "fn f(m: read [[u8; 9000]; 2], i: usize) -> u8 { return m[i][8999usize]; }", ""},
		{"large listed literal", "fn f() -> u8 { let m = [[7u8; 9000], [8u8; 9000]]; return m[1usize][0usize]; }", ""},
		{"large at the threshold", "fn f() -> u8 { let a = [7u8; 8192]; let b = a; return b[0usize]; }", ""},
		// S38 (T130): a slice destination is TYPE.0028, no longer TOOL.0015.
		{"slice-place assignment", "fn f() { var a = [0u8; 2]; a[..] = a[..]; }", "TYPE.0028"},
		{"multi-payload declaration", "enum E { A(u8, u16) }", ""},
		{"multi-payload use", "enum E { A(u8, u16) } fn f() { _ = E::A(1, 2); }", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := bodyCodes(t, map[string]string{"app::a": test.src}); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestBodiesRecordsTypesAndOrigins(t *testing.T) {
	src := `
extern(C, "lib") fn external(n: usize);
const static_bytes: [u8; 2] = [0, 1];
fn sub(src: read Bytes) -> Option<View<Bytes> from src> {
	return checked_slice(src, 0, len(src));
}
fn f(bytes: read Bytes, ptr: RawPtr<u8>) {
	let own = sub(bytes);
	let global = sub(static_bytes[..]);
	let v = raw_read_bytes(ptr, 1);
	raw_store(raw_data(v), 1);
	let x = match own { Some(y) => len(y), None => return };
	external(x);
}
`
	prog, codes := declTypeCodes(t, map[string]string{"app::a": src})
	if codes != "" {
		t.Fatal(codes)
	}
	if ds := Bodies(prog, 64); len(ds) != 0 {
		t.Fatal(ds)
	}
	decls := prog.Packages[0].Modules[0].File.Decls
	f := decls[3].(*syntax.FnDecl)
	for _, param := range append(append([]*syntax.Param{}, f.Params...), decls[0].(*syntax.ExternDecl).Params...) {
		o := prog.Info.Defs[param.Name].(*Param)
		if o.Type == nil {
			t.Errorf("parameter %s is untyped", o.Name())
		}
	}
	want := []types.Origin{
		{Kind: types.ParamOrigin, Name: "bytes"},
		{Kind: types.StaticOrigin},
	}
	for i, origin := range want {
		call := f.Body.Stmts[i].(*syntax.LetStmt).Value.(*syntax.CallExpr)
		got := prog.Info.Types[call].(*types.Option).Elem.(*types.View).Origin
		if got != origin {
			t.Errorf("origin %v, want %v", got, origin)
		}
		if _, ok := prog.Info.Types[call.Fun].(*types.Func); !ok {
			t.Errorf("callee type = %v", prog.Info.Types[call.Fun])
		}
	}
	match := f.Body.Stmts[4].(*syntax.LetStmt).Value.(*syntax.MatchExpr)
	if got := prog.Info.Types[match.Arms[1].Value]; got != bodyNever {
		t.Errorf("return arm type = %v", got)
	}
	store := f.Body.Stmts[3].(*syntax.ExprStmt).X.(*syntax.CallExpr)
	if got := prog.Info.Types[store.Args[1].X]; got != types.Typ[types.U8] {
		t.Errorf("store value type = %v", got)
	}
	storeType := prog.Info.Types[store.Fun].(*types.Func)
	if storeType.Result != bodyUnit || len(storeType.Params) != 2 {
		t.Errorf("store callee type = %s", storeType)
	}
}

func TestBodiesTargetWidthAndDiagnosticOrder(t *testing.T) {
	mods := map[string]string{
		"app::z": "fn f(x: u32) -> isize { return convert<isize>(x); }",
		"app::a": "const a: usize = 4294967296; const b: usize = false;",
	}
	prog, codes := declTypeCodes(t, mods)
	if codes != "" {
		t.Fatal(codes)
	}
	if got := Bodies(prog, 64); len(got) != 1 || got[0].Code != "TYPE.0001" {
		t.Fatalf("64 bits: %v", got)
	}
	ds := Bodies(prog, 32)
	if len(ds) != 3 || ds[0].Code != "TYPE.0003" || ds[1].Code != "TYPE.0001" || ds[2].Code != "TYPE.0005" {
		t.Fatalf("32 bits: %v", ds)
	}
	if !strings.Contains(ds[2].Msg, "32-bit") {
		t.Errorf("conversion message = %q", ds[2].Msg)
	}
	mod := prog.Packages[0].Modules[0]
	sp := ds[1].Span.(diag.Span)
	if got := string(mod.Src.Bytes[sp.Start:sp.End]); got != "false" {
		t.Errorf("initializer diagnostic span = %q", got)
	}
}

func TestBodiesRecordsRejectedExpressions(t *testing.T) {
	prog, codes := declTypeCodes(t, map[string]string{"app::a": "fn f() -> u8 { return ((1u8 / 2)?); }"})
	if codes != "" {
		t.Fatal(codes)
	}
	ds := Bodies(prog, 64)
	if len(ds) != 1 || ds[0].Code != "RESULT.0002" {
		t.Fatal(ds)
	}
	fn := prog.Packages[0].Modules[0].File.Decls[0].(*syntax.FnDecl)
	p := fn.Body.Stmts[0].(*syntax.ReturnStmt).Value.(*syntax.ParenExpr)
	try := p.X.(*syntax.TryExpr)
	inner := try.X.(*syntax.ParenExpr)
	d := inner.X.(*syntax.BinaryExpr)
	for _, expr := range []syntax.Expr{p, try} {
		if got := prog.Info.Types[expr]; got != invalid {
			t.Errorf("%T has type %v, want invalid", expr, got)
		}
	}
	for _, expr := range []syntax.Expr{inner, d, d.X, d.Y} {
		if got := prog.Info.Types[expr]; got != types.Typ[types.U8] {
			t.Errorf("%T has type %v, want u8", expr, got)
		}
	}
}
