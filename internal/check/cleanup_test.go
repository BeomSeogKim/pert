package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
)

// S28, E4, E5, E31, D6: the rejected discard reports at the operand;
// an outstanding obligation in a sibling still reports at scope exit.
func TestDiscardResultDiagnostics(t *testing.T) {
	const result = "Result<u8, bool>"
	for _, tc := range []struct {
		name, declarations, param, operand string
		sibling                            bool
	}{
		{"whole", "", result, "x", false},
		{"field", "struct W { r: " + result + " }", "W", "x.r", false},
		{"nested field", "struct W { i: I } struct I { r: " + result + " }", "W", "x.i.r", false},
		{"element", "", "[" + result + "; 1]", "x[0]", false},
		{"field sibling", "struct W { r: " + result + ", s: " + result + " }", "W", "x.r", true},
		{"nested field sibling", "struct W { i: I } struct I { r: " + result + ", s: " + result + " }", "W", "x.i.r", true},
		{"element sibling", "", "[" + result + "; 2]", "x[0]", true},
		{"Option sibling", "struct W { r: " + result + ", s: Option<" + result + "> }", "W", "x.r", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.declarations + " fn f(x: " + tc.param + ") { _ = " + tc.operand + "; }"
			p := program(t, map[string]string{"app::a": src})
			ds := append(Collect(p), Resolve(p)...)
			ds = append(ds, DeclTypes(p)...)
			ds = append(ds, Bodies(p, 64)...)
			ds = append(ds, Ownership(p)...)
			var got []string
			for _, d := range Cascades(ds) {
				sp := d.Span.(diag.Span)
				got = append(got, d.Code+"@"+src[sp.Start:sp.End])
			}
			want := []string{"RESULT.0001@" + tc.operand}
			if tc.sibling {
				want = append(want, "RESULT.0001@}")
			}
			if !slices.Equal(got, want) {
				t.Fatalf("diagnostics %v, want %v", got, want)
			}
		})
	}
}

func TestCleanupOwnership(t *testing.T) {
	const sink = "fn consume(b: Buffer) { _ = b; } "
	for _, tc := range []struct {
		name, body string
		codes      []string
	}{
		{"mixed join", `fn f(b: Buffer, c: bool) { if c { consume(move(b)); } else { _ = b; } }`, []string{"OWN.0005"}},
		{"mixed loop entry", `fn f(b: Buffer, c: bool) { while c { consume(move(b)); } }`, []string{"OWN.0005", "OWN.0003"}},
		{"mixed breaking edges", `fn f(b: Buffer, c: bool) { while true { if c { consume(move(b)); break; } else { _ = b; break; } } }`, []string{"OWN.0005"}},
		{"unreachable loop body", `fn f(b: Buffer) { while false { consume(move(b)); } _ = b; }`, nil},
		{"return edge excluded from join", `fn f(b: Buffer, c: bool) { if c { consume(move(b)); return; } _ = b; }`, nil},
		{"both paths move", `fn f(b: Buffer, c: bool) { if c { consume(move(b)); } else { consume(move(b)); } }`, nil},
		{"pending Result at scope exit", `fn f(r: Result<Buffer, bool>) { _ = len_after(r); } fn len_after(r: read Result<Buffer, bool>) -> u8 { match r { Ok(_) => {}, Err(_) => {} } return 1; }`, []string{"RESULT.0001"}},
		{"explicit release keeps handling obligation", `fn f(r: Result<Buffer, bool>) { drop(move(r)); }`, []string{"RESULT.0001"}},
		// T142, O36, F1, O37: a read argument whose arms are a place and an
		// owned value releases the owned value only on its path; n is still
		// moved on one incoming edge only.
		{"read of a place or an owned value", `fn f(b: Buffer, n: Buffer, c: bool) -> usize { return len(if c { b } else { move(n) }); }`, []string{"OWN.0005"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, sink+tc.body), tc.codes)
		})
	}
}

// O36, O37, I2, G30: the owned path of a mixed projection ends with
// its full expression, including in a conditionally evaluated position.
func TestMixedConditionalCleanup(t *testing.T) {
	const declarations = `
struct S { b: Buffer, n: u8 }
fn make(a: read Allocator) -> S {
    return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => S(b: move(b), n: 7u8), Err(_) => unreachable() };
}
`
	for _, tc := range []struct{ name, result, expr string }{
		{"or", "bool", "k || (if j { s } else { make(a) }).n > 5u8"},
		{"and", "bool", "k && (if j { s } else { make(a) }).n > 5u8"},
		{"if arm", "u8", "if k { (if j { s } else { make(a) }).n } else { 0u8 }"},
		{"match arm", "u8", "match k { true => (match j { true => s, false => make(a) }).n, false => 0u8 }"},
		{"selected inner conditional", "bool", "k && (if true { if j { s } else { make(a) } } else { s }).n > 5u8"},
		{"unselected mixed if arm", "bool", "k && (if true { s } else { if j { s } else { make(a) } }).n > 5u8"},
		{"unselected mixed match arm", "bool", "k && (match true { true => s, false => if j { s } else { make(a) } }).n > 5u8"},
		{"statically skipped operand", "bool", "true || (if j && k { s } else { make(a) }).n > 5u8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := declarations + "fn f(a: read Allocator, s: read S, k: bool, j: bool) -> " + tc.result + " { return " + tc.expr + "; }"
			assertOwnershipCodes(t, ownershipSource(t, src), nil)
		})
	}
}

// E4, G30: a skipped operand is still checked, including an obligation
// abandoned by the owned path of a mixed conditional in that operand.
func TestMixedConditionalCleanupPendingResult(t *testing.T) {
	const declarations = `
struct S { b: Buffer, r: Option<Result<u8, u8>>, n: u8 }
fn make(a: read Allocator) -> S {
    return match alloc_bytes(a, 1usize, 0u8) {
        Ok(b) => S(b: move(b), r: Some(Ok(1u8)), n: 7u8), Err(_) => unreachable()
    };
}
`
	const projection = "(if j && k { s } else { make(a) }).n > 5u8"
	for _, tc := range []struct{ name, expr string }{
		{"runtime operand", "k || " + projection},
		{"statically skipped operand", "true || " + projection},
		{"statically skipped arm with no outer join", "if true { return false } else { " + projection + " }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := declarations + "fn f(a: read Allocator, s: read S, k: bool, j: bool) -> bool { return " +
				tc.expr + "; }"
			assertOwnershipCodes(t, ownershipSource(t, src), []string{"RESULT.0001"})
		})
	}
	for _, tc := range []struct{ name, try string }{
		{"propagation without continuation", "Err(3u8)?"},
		{"propagation and normal completion", "fail()?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := declarations + `
fn fail() -> Result<u8, u8> { return Err(3u8); }
fn f(a: read Allocator, s: read S, j: bool) -> Result<u8, u8> {
    let n = if true { (if j { s } else { make(a) }).n + ` + tc.try + ` } else { 0u8 };
    return Ok(n);
}
`
			assertOwnershipCodes(t, ownershipSource(t, src), []string{"RESULT.0001"})
		})
	}
	t.Run("propagation cannot abandon a sibling's temporary", func(t *testing.T) {
		src := declarations + `
fn fail() -> Result<u8, u8> { return Err(3u8); }
fn f(a: read Allocator, s: read S, j: bool, k: bool) -> Result<u8, u8> {
    let n = if k { (if j { s } else { make(a) }).n + unreachable() } else { fail()? };
    return Ok(n);
}
`
		assertOwnershipCodes(t, ownershipSource(t, src), nil)
	})
}

// H2, H4, O22: reserve before argument evaluation, then join between
// inner and enclosing owners on a normal exit from the parent block.
func TestCleanupPlanThreadEdges(t *testing.T) {
	prog := ownershipSource(t, `
fn work(n: u8) { _ = n; }
fn input(p: bool) -> Result<u8, bool> {
    return if p { Ok(1) } else { Err(false) };
}
fn f(t: Threads, outer: Buffer, local: Buffer, p: bool) -> Result<u8, bool> {
    _ = outer;
    thread::spawn(t, work(input(p)?)) as _ {
        let inner = move(local);
        _ = inner;
        return Ok(1);
    } else (_) { return Ok(0); }
}
fn joined(t: Threads) {
    thread::spawn(t, work(1)) as task { thread::join(move(task)); } else (_) {}
}
fn conditional_join(t: Threads, p: bool) {
    thread::spawn(t, work(1)) as task { if p { thread::join(move(task)); } } else (_) {}
}
`)
	assertOwnershipCodes(t, prog, nil)
	decls := prog.Packages[0].Modules[0].File.Decls
	f := decls[2].(*syntax.FnDecl)
	spawn := f.Body.Stmts[1].(*syntax.SpawnStmt)
	try := spawn.Args[0].X.(*syntax.TryExpr)
	returning := spawn.Body.Stmts[2].(*syntax.ReturnStmt)
	plan := FunctionCleanup(prog, "", f)
	if sites := plan.Edges[try]; len(sites) != 3 || sites[0].Task != spawn ||
		sites[1].Binding.Name != "local" || sites[2].Binding.Name != "outer" {
		t.Fatalf("reservation early exit has the wrong cleanup order: %+v", sites)
	}
	if sites := plan.Edges[returning]; len(sites) != 3 || sites[0].Binding.Name != "inner" ||
		sites[1].Task != spawn || sites[2].Binding.Name != "outer" {
		t.Fatalf("spawn parent return has the wrong cleanup order: %+v", sites)
	}
	f = decls[3].(*syntax.FnDecl)
	spawn = f.Body.Stmts[0].(*syntax.SpawnStmt)
	if sites := FunctionCleanup(prog, "", f).Edges[spawn.Body]; len(sites) != 0 {
		t.Fatalf("a consumed task has implicit cleanup: %+v", sites)
	}
	f = decls[4].(*syntax.FnDecl)
	spawn = f.Body.Stmts[0].(*syntax.SpawnStmt)
	if sites := FunctionCleanup(prog, "", f).Edges[spawn.Body]; len(sites) != 1 || sites[0].Task != spawn {
		t.Fatalf("a conditionally consumed task needs implicit cleanup: %+v", sites)
	}
}

// O23, F4: ignoring several payloads releases the cleanup-bearing
// positions in reverse declaration order.
func TestCleanupPlanIgnoredPositions(t *testing.T) {
	prog := ownershipSource(t, `
enum E { Both(Buffer, u8, Buffer) }
fn f(value: E) { match move(value) { E::Both(_, _, _) => {} } }
`)
	assertOwnershipCodes(t, prog, nil)
	f := prog.Packages[0].Modules[0].File.Decls[1].(*syntax.FnDecl)
	match := f.Body.Stmts[0].(*syntax.MatchStmt)
	sites := FunctionCleanup(prog, "", f).IgnoredPattern(match.Arms[0].Pats[0])
	if len(sites) != 2 || sites[0].Position != 2 || sites[1].Position != 0 {
		t.Fatalf("ignored positional payloads have the wrong cleanup order: %+v", sites)
	}
}

// O4, H8, H9: named storage can outlive a worker's borrow, and a fresh
// owner can transfer to the worker, while a fresh borrowed owner cannot.
func TestCleanupThreadBufferArguments(t *testing.T) {
	const pass = "fn pass(b: Buffer) -> Buffer { return move(b); } "
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"named read", `fn work(b: read Buffer) { _ = len(b); }
			fn f(t: Threads, b: Buffer) { thread::spawn(t, work(b)) as _ {} else (_) {} }`, nil},
		{"fresh read", `fn work(b: read Buffer) { _ = len(b); }
			fn f(t: Threads, b: Buffer) { thread::spawn(t, work(pass(move(b)))) as _ {} else (_) { return; } }`, []string{"THREAD.0006"}},
		{"fresh transfer", `fn work(b: Buffer) { _ = len(b); }
			fn f(t: Threads, b: Buffer) { thread::spawn(t, work(pass(move(b)))) as _ {} else (_) { return; } }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog := ownershipSource(t, pass+tc.src)
			ds := append(Ownership(prog), Loans(prog)...)
			var codes []string
			for _, d := range ds {
				codes = append(codes, d.Code)
			}
			if !slices.Equal(codes, tc.codes) {
				t.Fatalf("codes %v, want %v: %+v", codes, tc.codes, ds)
			}
		})
	}
}
