package check

import (
	"slices"
	"strings"
	"testing"
)

// T148 (R13-delta 1-3): every source of a conversion to a @noalloc type
// carries C6 evidence or is COST.0003; joins and payloads of obligation and
// noalloc values follow T25 and Y10; a projection of move(x) as a match
// subject keeps x's other Result parts (E4, E31).
func TestR13Delta(t *testing.T) {
	const fns = "fn grab(a: read Allocator) -> u8 { match alloc_bytes(a, 10usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} } return 1u8; } " +
		"fn ok(a: read Allocator) -> u8 { _ = a; return 2u8; } " +
		"@noalloc fn run(cb: @noalloc fn(read Allocator) -> u8, a: read Allocator) -> u8 { return cb(a); } "
	const uf = `@unsafe_call("x is small") fn uf(x: u8) -> u8 { return x + 1u8; } @unsafe_call("x is even") fn uf2(x: u8) -> u8 { return x + 2u8; } `
	const mk = "fn mk(n: u8) -> Result<u8, u8> { if n == 0u8 { return Err(n); } return Ok(n); } "
	cases := []struct {
		name, src string
		want      []string
	}{
		// 1, C6, C4: a source that is not a function name has no evidence.
		{"g14 binding", fns + "fn f(a: read Allocator) -> u8 { let g = grab; let h: @noalloc fn(read Allocator) -> u8 = g; return run(h, a); }", []string{"COST.0003"}},
		{"g19 binding argument", fns + "fn f(a: read Allocator) -> u8 { let g = grab; return run(g, a); }", []string{"COST.0003"}},
		{"g20 parameter", fns + "fn f(g: fn(read Allocator) -> u8, a: read Allocator) -> u8 { return run(g, a); } fn h(a: read Allocator) -> u8 { return f(grab, a); }", []string{"COST.0003"}},
		{"g21 field", fns + "struct H { cb: fn(read Allocator) -> u8 } fn f(a: read Allocator) -> u8 { let h = H(cb: grab); return run(h.cb, a); }", []string{"COST.0003"}},
		{"g22 call result", fns + "fn pick() -> fn(read Allocator) -> u8 { return grab; } fn f(a: read Allocator) -> u8 { return run(pick(), a); }", []string{"COST.0003"}},
		{"g23 conditional arm", fns + "fn f(a: read Allocator, k: bool) -> u8 { let g = grab; return run(if k { ok } else { g }, a); }", []string{"COST.0003"}},
		{"g24 element", fns + "fn f(a: read Allocator) -> u8 { let gs = [grab, ok]; return run(gs[0usize], a); }", []string{"COST.0003"}},
		{"g27 inside noalloc", fns + "@noalloc fn f(a: read Allocator) -> u8 { let g = grab; let h: @noalloc fn(read Allocator) -> u8 = g; return h(a); }", []string{"COST.0003"}},
		{"verified binding", fns + "fn f(a: read Allocator) -> u8 { let g = ok; return run(g, a); }", []string{"COST.0003"}},
		{"name conversions stay decided", fns + "fn f(a: read Allocator, k: bool) -> u8 { return run(if k { ok } else { ok }, a) + run(ok, a); }", nil},
		{"g15 ordinary indirect call", fns + "@noalloc fn f(a: read Allocator) -> u8 { let g: fn(read Allocator) -> u8 = ok; return g(a); }", []string{"COST.0002"}},
		// 2, T25, Y10, C6: payloads and joins.
		{"g26 payload of a verified name", fns + "fn f(a: read Allocator) -> u8 { let o: Option<@noalloc fn(read Allocator) -> u8> = Some(ok); return match o { Some(g) => run(g, a), None => 0u8 }; }", nil},
		{"g08 payload of an allocating name", fns + "fn f(a: read Allocator) -> u8 { let o: Option<@noalloc fn(read Allocator) -> u8> = Some(grab); return match o { Some(g) => run(g, a), None => 0u8 }; }", []string{"COST.0003"}},
		{"array of noalloc names", fns + "fn f(a: read Allocator) -> u8 { let gs: [@noalloc fn(read Allocator) -> u8; 2] = [ok, ok]; return run(gs[1usize], a); }", nil},
		{"array with an allocating name", fns + "fn f(a: read Allocator) -> u8 { let gs: [@noalloc fn(read Allocator) -> u8; 2] = [ok, grab]; return run(gs[1usize], a); }", []string{"COST.0003"}},
		{"if of noalloc names", fns + "fn f(a: read Allocator, k: bool) -> u8 { let h: @noalloc fn(read Allocator) -> u8 = if k { ok } else { grab }; return h(a); }", []string{"COST.0003"}},
		{"result payload", fns + "fn f(a: read Allocator) -> u8 { let r: Result<@noalloc fn(read Allocator) -> u8, u8> = Ok(grab); return match r { Ok(g) => run(g, a), Err(e) => e }; }", []string{"COST.0003"}},
		{"f08 array of obligations", uf + "fn f() -> u8 { let gs = [uf, uf]; return gs[0usize](1u8); }", []string{"AUTH.0008"}},
		{"f10 if of obligations", uf + "fn f(k: bool) -> u8 { let g = if k { uf } else { uf }; return g(1u8); }", []string{"AUTH.0008"}},
		{"f14 two obligations", uf + "fn f(k: bool) -> u8 { let g = if k { uf } else { uf2 }; return g(1u8); }", []string{"AUTH.0008"}},
		{"f17 called conditional", uf + "fn f(k: bool) -> u8 { return (if k { uf } else { uf })(1u8); }", []string{"AUTH.0008"}},
		{"f20 trusted", uf + `@trusted("checked") fn f() -> u8 { let gs = [uf, uf]; let o = Some(uf); var t = gs[1usize](1u8); match o { Some(h) => { t += h(1u8); }, None => {} } return t; }`, nil},
		{"match of obligations", uf + `@trusted("checked") fn f(k: u8) -> u8 { let g = match k { 0u8 => uf, _ => uf2 }; return g(1u8); }`, nil},
		// 3, E4, E31: the rest of move(x) ends with the subject.
		{"p01 computed element", mk + "fn f(i: usize) { let rs = [mk(1u8), mk(2u8)]; match move(rs)[i] { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"p02 constant element", mk + "fn f() { let rs = [mk(1u8), mk(2u8)]; match move(rs)[0usize] { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"p03 literal", mk + "fn f() { match [mk(1u8), mk(2u8)][0usize] { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"p04 field", mk + "struct S { a: Result<u8, u8>, b: Result<u8, u8> } fn f() { let s = S(a: mk(1u8), b: mk(2u8)); match move(s).a { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"p05 expression", mk + "fn f() -> u8 { let rs = [mk(1u8), mk(2u8)]; return match move(rs)[1usize] { Ok(v) => v, Err(_) => 0u8 }; }", []string{"RESULT.0001"}},
		{"p06 option elements", mk + "fn f(i: usize) -> u8 { let rs = [Some(mk(1u8)), None]; return match move(rs)[i] { Some(r) => match r { Ok(v) => v, Err(_) => 0u8 }, None => 0u8 }; }", []string{"RESULT.0001"}},
		// Where the matched part of a moved value was its only Result, the
		// match handles it and the rest abandons nothing (E5, E30; T161).
		{"single part moved", mk + "struct S { a: Result<u8, u8>, n: u8 } fn f() { let s = S(a: mk(1u8), n: 2u8); match move(s).a { Ok(_) => {}, Err(_) => {} } }", nil},
		{"single element moved", mk + "fn f() { let rs = [mk(1u8)]; match move(rs)[0usize] { Ok(_) => {}, Err(_) => {} } }", nil},
		{"nested part moved", mk + "struct S { a: Result<u8, u8>, n: u8 } fn f() { let ss = [S(a: mk(1u8), n: 2u8)]; match move(ss)[0usize].a { Ok(_) => {}, Err(_) => {} } }", nil},
		{"nested rest pending", mk + "struct S { a: Result<u8, u8>, b: Result<u8, u8> } fn f() { let ss = [S(a: mk(1u8), b: mk(2u8))]; match move(ss)[0usize].a { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"nested sibling element pending", mk + "struct S { a: Result<u8, u8>, n: u8 } fn f() { let ss = [S(a: mk(1u8), n: 2u8), S(a: mk(2u8), n: 3u8)]; match move(ss)[0usize].a { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		// A fresh constructor's obligation ends whole with the subject
		// (pre-existing, conservative; oracle r12 c24/p12).
		{"single part literal", mk + "struct S { a: Result<u8, u8>, n: u8 } fn f() { match S(a: mk(1u8), n: 2u8).a { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"single part read", mk + "struct S { a: Result<u8, u8>, n: u8 } fn r(x: read Result<u8, u8>) { _ = x; } fn f() { let s = S(a: mk(1u8), n: 2u8); r(move(s).a); }", []string{"RESULT.0001"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, ds, _ := targetProgram(t, tc.src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			all = append(all, LoansTarget(prog, macTarget)...)
			_, costs := NoallocTarget(prog, macTarget)
			all = append(all, costs...)
			var got []string
			for _, d := range all {
				if d.Code != "NAME.0009" {
					got = append(got, strings.TrimSuffix(d.Code, "@"))
				}
			}
			slices.Sort(got)
			got = slices.Compact(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("codes %v, want %v", got, tc.want)
			}
		})
	}
}
