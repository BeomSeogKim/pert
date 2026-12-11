package check

import (
	"fmt"
	"strings"
)

// The generated dimensions of T158. Each row states the spec's verdict;
// a row whose verdict the spec leaves open carries a vote.

var oracleTwoEdges = []string{"fall-through", "return", "break", "continue", "propagate"}

const oracleOwners = `
fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 1u8) { Ok(b) => move(b), Err(_) => unreachable() }; }
struct S { b: Buffer, n: u8 }
struct N { s: S, m: u8 }
struct H { b: Buffer, r: Result<u8, u8> }
struct P { x: u8 }
fn mks(a: read Allocator) -> S { return S(b: make(a), n: 1u8); }
fn mkn(a: read Allocator) -> N { return N(s: mks(a), m: 2u8); }
fn mkarr(a: read Allocator) -> [Buffer; 2] { return [make(a), make(a)]; }
fn mko(a: read Allocator) -> Option<Buffer> { return Some(make(a)); }
fn mkh(a: read Allocator) -> H { return H(b: make(a), r: Ok(1u8)); }
fn first(b: read Buffer) -> u8 { return b.bytes[0usize]; }
fn size(b: read Buffer) -> usize { return len(b.bytes); }
fn head(b: read Buffer) -> View<Bytes> from b { return match checked_slice(b.bytes, 0usize, 1usize) { Some(v) => v, None => unreachable() }; }
fn at(v: View<Bytes>) -> u8 { return v[0usize]; }
fn add(x: u8, y: u8) -> u8 { return x + y; }
fn ok(n: u8) -> Result<u8, u8> { return Ok(n); }
fn work(n: u8) { _ = n; }
`

// oracleCleanupRows: cleanup owners (O22 to O26, O34) on every normal
// exit, and owner temporaries in every context where a full expression
// ends (O36, O37, E4, B-16).
func oracleCleanupRows() []oracleRow {
	var rows []oracleRow
	// Named owners. The exit is taken with the owner initialized, after
	// moving it on the exiting path only, or after a join that mixes
	// states (O7: OWN.0005); a move before the exit leaves it moved for
	// a later read (O4: OWN.0002).
	for _, c := range []struct{ name, make string }{
		{"buffer", "make(a)"}, {"struct", "mks(a)"}, {"nested-struct", "mkn(a)"},
		{"array", "mkarr(a)"}, {"option", "mko(a)"},
	} {
		for _, edge := range oracleTwoEdges {
			exit := map[string]string{"fall-through": "", "return": "return 1u8;", "break": "break;",
				"continue": "continue;", "propagate": "let z: u8 = Err(0u8)?; _ = z;"}[edge]
			for _, st := range []struct {
				name, body string
				codes      []string
			}{
				{"live-at-exit", "let x = $M; if flag { $E } drop(move(x));", nil},
				{"moved-on-exit-path", "let x = $M; if flag { drop(move(x)); $E } drop(move(x));", nil},
				{"mixed-join", "let x = $M; if flag { drop(move(x)); } $E", []string{"OWN.0005"}},
				{"read-after-move", "let x = $M; drop(move(x)); if flag { $E } drop(move(x));", []string{"OWN.0002"}},
			} {
				if edge == "fall-through" && st.name == "moved-on-exit-path" {
					continue // no exit to take; mixed-join covers the join
				}
				body := strings.NewReplacer("$M", c.make, "$E", exit).Replace(st.body)
				if edge == "fall-through" {
					body = strings.Replace(body, "if flag {  } ", "", 1)
				}
				rows = append(rows, oracleRow{
					name: "cleanup/owner/" + c.name + "/" + edge + "/" + st.name, carrier: c.name, operand: "owner",
					edge: edge, live: "cleanup", arm: "ordinary", rules: "O4,O7,O22,O23,O34,F2",
					source: oracleOwners + oracleTwoFunction(edge, body), errors: st.codes,
				})
			}
		}
		// A loop exit after a move inside the loop joins the moved and the
		// initialized states at the loop's exit or its header (O6, O7).
		for _, edge := range []string{"break", "continue"} {
			row := oracleRow{
				name: "cleanup/owner/" + c.name + "/" + edge + "/moved-in-loop", carrier: c.name, operand: "owner",
				edge: edge, live: "cleanup", arm: "ordinary", rules: "O6,O7,O22,O34", errors: []string{"OWN.0005"},
				source: oracleOwners + fmt.Sprintf("fn f(a: read Allocator, flag: bool) { let x = %s; for i in 0u8..2u8 { _ = i; if flag { drop(move(x)); %s } } }", c.make, edge+";"),
			}
			if edge == "continue" {
				// The back-edge also carries the moved state into the next
				// move (O6); whether that read is a separate diagnostic is
				// for D6 and Q2.
				row.errors = []string{"OWN.0002", "OWN.0003", "OWN.0005"}
				row.vote = "O6, O7, D6: one diagnostic for the mixed header join, or also one for the read it reaches?"
			}
			rows = append(rows, row)
		}
	}
	// E30, E31, O36, F1: an exhaustive match on the Result projected out of
	// move(h) discharges it; the rest of h ends with the match and holds
	// only an owner with cleanup, so nothing is abandoned (contrast T148,
	// where the rest holds a second Result).
	for _, c := range []struct{ name, src string }{
		{"parameter", "fn g(h: H) { match move(h).r { Ok(_) => {}, Err(_) => {} } }"},
		{"local", "fn g(a: read Allocator) { let h = mkh(a); match move(h).r { Ok(_) => {}, Err(_) => {} } }"},
		{"bound-payload", "fn g(a: read Allocator) -> u8 { let h = mkh(a); return match move(h).r { Ok(v) => v, Err(_) => 0u8 }; }"},
		{"worker", "fn takeh(h: H) { match move(h).r { Ok(_) => {}, Err(_) => {} } } fn g(t: read Threads, a: read Allocator) { thread::spawn(t, takeh(mkh(a))) as w { thread::join(move(w)); } else (_) {} }"},
	} {
		rows = append(rows, oracleRow{
			name: "cleanup/owner/moved-result-buffer-rest/" + c.name, carrier: "struct", operand: "match",
			edge: "fall-through", live: "pending-result", arm: "ordinary", rules: "E5,E30,E31,O22,O36,F1",
			source: oracleOwners + c.src,
		})
	}
	// Temporaries. Each carrier is a read argument whose temporary owner
	// ends with the full expression around it, in every context.
	carriers := []struct{ name, expr string }{
		{"buffer", "make(a)"}, {"field", "mks(a).b"}, {"nested-field", "mkn(a).s.b"},
		{"element", "mkarr(a)[1usize]"}, {"if-owned", "(if flag { make(a) } else { make(a) })"},
		{"pending-sibling", "mkh(a).b"},
	}
	contexts := []struct{ name, ret, body string }{
		{"let", "u8", "let n = first($C); return n;"},
		{"assignment", "u8", "var n = 0u8; n = first($C); return n;"},
		{"compound-assignment", "u8", "var n = 1u8; n += first($C); return n;"},
		{"discard", "u8", "_ = first($C); return 0u8;"},
		{"if-condition", "u8", "if first($C) == 1u8 { return 1u8; } return 0u8;"},
		{"while-condition", "u8", "var i = 0u8; while i < first($C) { i += 1u8; } return i;"},
		{"match-subject", "u8", "return match first($C) { 1 => 1u8, _ => 2u8 };"},
		{"range-bound", "u8", "var n = 0u8; for i in 0u8..first($C) { n += i; } return n;"},
		{"index", "u8", "let arr = [1u8, 2u8]; return arr[size($C)];"},
		{"argument", "u8", "return add(first($C), 1u8);"},
		{"return", "u8", "return first($C);"},
		{"propagate", "Result<u8, u8>", "let n = ok(first($C))?; return Ok(n);"},
		{"spawn-argument", "u8", "thread::spawn(t, work(first($C))) as h { thread::join(move(h)); } else (_) {} return 0u8;"},
		{"split-index", "u8", "var arr = [1u8, 2u8]; split_write(write arr[..], size($C)) as l, r { _ = len(l); _ = len(r); } else {} return arr[0usize];"},
		{"array-element", "u8", "let arr = [first($C), 0u8]; return arr[0usize];"},
		{"struct-field", "u8", "let p = P(x: first($C)); return p.x;"},
		{"if-arm", "u8", "return if flag { first($C) } else { 0u8 };"},
		{"match-arm", "u8", "return match flag { true => first($C), false => 0u8 };"},
		{"short-circuit", "u8", "if flag && first($C) == 1u8 { return 1u8; } return 0u8;"},
		{"loop-body", "u8", "var n = 0u8; for i in 0u8..2u8 { n = first($C); if n == i { break; } } return n;"},
	}
	for _, c := range carriers {
		for _, ctx := range contexts {
			var codes []string
			if c.name == "pending-sibling" {
				codes = []string{"RESULT.0001"} // E4, O37: the whole temporary ends, its Result unhandled
			}
			rows = append(rows, oracleRow{
				name: "cleanup/temporary/" + c.name + "/" + ctx.name, carrier: c.name, operand: ctx.name,
				edge: "fall-through", live: "cleanup", arm: "ordinary", rules: "O22,O34,O36,O37,E4,B-16",
				source: oracleOwners + "fn f(a: read Allocator, t: read Threads, flag: bool) -> " + ctx.ret + " { _ = flag; " +
					strings.ReplaceAll(ctx.body, "$C", c.expr) + " }",
				errors: codes,
			})
		}
	}
	// A read loan of a fresh temporary argument ends with the call (O37),
	// so a view the call returns from it is dead even later in the same
	// full expression (LOAN.0007), and is never returned (O19: LOAN.0006).
	views := []struct {
		name, ret, body string
		codes           []string
	}{
		{"indexed-after-call", "u8", "return head($C)[0usize];", []string{"LOAN.0007"}},
		{"argument-after-call", "u8", "return at(head($C));", []string{"LOAN.0007"}},
		{"let-kept", "u8", "let v = head($C); return v[0usize];", []string{"LOAN.0007"}},
		{"assignment-kept", "u8", "let base = [0u8]; var v = base[..]; v = head($C); return v[0usize];", []string{"LOAN.0007"}},
		{"arm-kept", "u8", "let base = [0u8]; let v = if flag { head($C) } else { base[..] }; return v[0usize];", []string{"LOAN.0007"}},
		{"loop-kept", "u8", "let base = [0u8]; var v = base[..]; for i in 0u8..2u8 { _ = i; v = head($C); } return v[0usize];", []string{"LOAN.0007"}},
		{"returned", "View<Bytes> from a", "return head($C);", []string{"LOAN.0006"}},
	}
	for _, c := range carriers[:5] {
		for _, v := range views {
			rows = append(rows, oracleRow{
				name: "cleanup/temporary-view/" + c.name + "/" + v.name, carrier: c.name, operand: v.name,
				edge: "fall-through", live: "shared-view", arm: "ordinary", rules: "O19,O21,O36,O37,B-16",
				source: oracleOwners + "fn f(a: read Allocator, flag: bool) -> " + v.ret + " { _ = flag; " +
					strings.ReplaceAll(v.body, "$C", c.expr) + " }",
				errors: v.codes,
			})
		}
	}
	return rows
}

// oracleTwoFunction wraps a body in a function whose exit edge is edge;
// break and continue need an enclosing loop, propagation a Result.
func oracleTwoFunction(edge, body string) string {
	switch edge {
	case "break", "continue":
		return "fn f(a: read Allocator, flag: bool) -> u8 { for i in 0u8..2u8 { _ = i; " + body + " } return 0u8; }"
	case "propagate":
		return "fn f(a: read Allocator, flag: bool) -> Result<u8, u8> { " + body + " return Ok(0u8); }"
	case "return":
		return "fn f(a: read Allocator, flag: bool) -> u8 { " + body + " return 0u8; }"
	}
	return "fn f(a: read Allocator, flag: bool) { " + body + " }"
}

const oracleThreadHelpers = `
struct Two { a: [u8; 2], b: [u8; 2] }
struct Deep { t: Two, n: u8 }
fn rd(v: read [u8; 2]) { _ = v[0usize]; }
fn wr(v: write [u8; 2]) { v[0usize] = 9u8; }
fn own(v: [u8; 2]) { _ = v[0usize]; }
fn rh(s: read Slice<u8>) { _ = len(s); }
fn wh(s: write Slice<u8>) { s[0usize] = 9u8; }
fn bump(c: read AtomicU32) { _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Relaxed); }
fn wcell(c: write AtomicU32) { _ = c; }
fn sinkc(c: AtomicU32) { _ = c; }
struct Cells { c: AtomicU32, d: AtomicU32 }
struct Nest { s: Cells, n: u8 }
`

// oracleThreadRows: scoped workers capture places by read loan, write
// loan and transfer (H2, H4, H9, O13); split halves go to workers (O15,
// H9); atomics are shared through places and conditionals of places
// (H9, H14, K17, O36).
func oracleThreadRows() []oracleRow {
	var rows []oracleRow
	places := []struct{ name, setup, place, other string }{
		{"binding", "var x = [1u8, 2u8]; var y = [3u8, 4u8];", "x", "y"},
		{"field", "var s = Two(a: [1u8, 2u8], b: [3u8, 4u8]); var y = [5u8, 6u8];", "s.a", "s.b"},
		{"nested-field", "var d = Deep(t: Two(a: [1u8, 2u8], b: [3u8, 4u8]), n: 0u8); var y = [5u8, 6u8];", "d.t.a", "d.t.b"},
		{"element", "var m = [[1u8, 2u8], [3u8, 4u8]]; var y = [5u8, 6u8];", "m[0usize]", "y"},
	}
	type action struct {
		name, src             string
		read, write, transfer []string // the verdict per capture mode
		vote                  string
	}
	conflict := []string{"LOAN.0010"}
	moved := []string{"OWN.0002"}
	actions := []action{
		{"none", "", nil, nil, nil, ""},
		{"parent-reads", "rd($P);", nil, conflict, moved, ""},
		{"parent-writes", "$P[0usize] = 7u8;", conflict, conflict, moved, ""},
		{"parent-reads-other", "rd($O);", nil, nil, nil, ""},
		{"parent-writes-other", "$O[0usize] = 7u8;", nil, nil, nil, ""},
		{"parent-moves", "own(move($P));", []string{"LOAN.0007"}, []string{"LOAN.0007"}, moved,
			"H9, O13, O21: a move of storage lent to a live worker; LOAN.0007 or LOAN.0010?"},
		// H2: a failed reservation moves nothing, so after the statement
		// the place is moved on one path only.
		{"after-join-reads", "AFTER rd($P);", nil, nil, []string{"OWN.0002", "OWN.0003"},
			"H2, O4, O6: a read of a place moved on some paths only: OWN.0002 or OWN.0003?"},
		{"after-join-writes", "AFTER $P[0usize] = 7u8;", nil, nil, []string{"OWN.0002", "OWN.0003"},
			"H2, O4, O6: a part write to a place moved on some paths only: OWN.0002 or OWN.0003?"},
	}
	for _, p := range places {
		for _, mode := range []struct{ name, call string }{
			{"read", "rd($P)"}, {"write", "wr(write $P)"}, {"transfer", "own(move($P))"},
		} {
			if mode.name == "transfer" && p.name != "binding" {
				continue // O5: a field or element is never moved out of its owner
			}
			for _, a := range actions {
				if a.name == "parent-moves" && p.name != "binding" {
					continue // O5 again
				}
				codes := map[string][]string{"read": a.read, "write": a.write, "transfer": a.transfer}[mode.name]
				parent, after := a.src, ""
				if rest, ok := strings.CutPrefix(a.src, "AFTER "); ok {
					parent, after = "", rest
				}
				r := strings.NewReplacer("$P", p.place, "$O", p.other)
				src := fmt.Sprintf("fn f(t: read Threads) { %s _ = %s[0usize]; thread::spawn(t, %s) as h { %s thread::join(move(h)); } else (_) {} %s }",
					p.setup, p.other, r.Replace(mode.call), r.Replace(parent), r.Replace(after))
				row := oracleRow{
					name: "threads/capture/" + p.name + "/" + mode.name + "/" + a.name, carrier: p.name, operand: "spawn-" + mode.name,
					edge: "fall-through", live: mode.name + "-loan", arm: "ordinary", rules: "H2,H4,H9,O4,O13,O14",
					source: oracleThreadHelpers + src, errors: codes,
				}
				switch {
				case a.vote != "" && mode.name == "transfer" && a.name == "parent-moves":
				case a.vote != "" && a.name == "parent-moves":
					row.vote = a.vote
					row.errors = []string{"LOAN.0007", "LOAN.0010"}
				case a.vote != "" && len(codes) != 0:
					row.vote = a.vote
				}
				rows = append(rows, row)
			}
		}
	}
	// A conditional of places lends the selected place, so a read worker
	// loan covers both arms (O36, T145, H9); an exit from the parent joins
	// the unit worker before the storage is released (H4).
	for _, c := range []struct {
		name, src string
		codes     []string
	}{
		{"conditional-read", "thread::spawn(t, rd(if flag { x } else { y })) as h { rd(x); rd(y); thread::join(move(h)); } else (_) {}", nil},
		{"conditional-write-then", "thread::spawn(t, rd(if flag { x } else { y })) as h { x[0usize] = 7u8; thread::join(move(h)); } else (_) {}", conflict},
		{"conditional-write-else", "thread::spawn(t, rd(match flag { true => x, false => y })) as h { y[0usize] = 7u8; thread::join(move(h)); } else (_) {}", conflict},
		{"conditional-write-other", "thread::spawn(t, rd(if flag { x } else { y })) as h { z[0usize] = 7u8; thread::join(move(h)); } else (_) {}", nil},
		{"parent-returns", "thread::spawn(t, rd(x)) as h { if flag { return; } thread::join(move(h)); } else (_) {} x[0usize] = 1u8;", nil},
		{"parent-returns-write-loan", "thread::spawn(t, wr(write x)) as h { if flag { return; } thread::join(move(h)); } else (_) {} rd(x);", nil},
		{"implicit-join-then-write", "thread::spawn(t, rd(x)) as h { rd(y); } else (_) {} x[0usize] = 1u8;", nil},
		{"two-readers", "thread::spawn(t, rd(x)) as h { thread::spawn(t, rd(x)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", nil},
		{"two-writers", "thread::spawn(t, wr(write x)) as h { thread::spawn(t, wr(write x)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", conflict},
		{"writer-and-reader", "thread::spawn(t, wr(write x)) as h { thread::spawn(t, rd(x)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", conflict},
		{"disjoint-writers", "thread::spawn(t, wr(write x)) as h { thread::spawn(t, wr(write y)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", nil},
		{"transfer-twice", "thread::spawn(t, own(move(x))) as h { thread::spawn(t, own(move(x))) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", moved},
		{"temporary-read-loan", "thread::spawn(t, rd([1u8, 2u8])) as h { thread::join(move(h)); } else (_) {}", []string{"THREAD.0006"}},
		{"temporary-transfer", "thread::spawn(t, own([1u8, 2u8])) as h { thread::join(move(h)); } else (_) {}", nil},
	} {
		rows = append(rows, oracleRow{
			name: "threads/capture/" + c.name, carrier: "binding", operand: "spawn", edge: "fall-through",
			live: "loan", arm: "ordinary", rules: "H4,H9,O13,O36,O37", errors: c.codes,
			source: oracleThreadHelpers + "fn f(t: read Threads, flag: bool) { var x = [1u8, 2u8]; var y = [3u8, 4u8]; var z = [5u8, 6u8]; _ = z[0usize]; " + c.src + " }",
		})
	}
	// H4: every normal exit of the parent block joins a non-unit worker
	// explicitly (THREAD.0002 otherwise); a unit worker is joined
	// implicitly on every exit.
	for _, edge := range oracleTwoEdges {
		exit := map[string]string{"fall-through": "", "return": "if flag { return 1u8; }", "break": "if flag { break; }",
			"continue": "if flag { continue; }", "propagate": "let z = ok(0u8)?; _ = z;"}[edge]
		for _, w := range []struct {
			name, call, join string
			codes            []string
		}{
			{"non-unit-joined-after-exit", "count(x)", "n += thread::join(move(h));", []string{"THREAD.0002"}},
			{"non-unit-joined-before-exit", "count(x)", "JOINFIRST", nil},
			{"unit-implicit", "rd(x)", "", nil},
		} {
			if edge == "fall-through" && w.name == "non-unit-joined-after-exit" {
				continue
			}
			parent := exit + " " + w.join
			if w.join == "JOINFIRST" {
				parent = "n += thread::join(move(h)); " + exit
			}
			var src string
			switch edge {
			case "break", "continue":
				src = "fn f(t: read Threads, flag: bool) -> u8 { let x = [1u8, 2u8]; var n = 0u8; for i in 0u8..2u8 { _ = i; thread::spawn(t, " + w.call + ") as h { " + parent + " } else (_) {} } return n; }"
			case "propagate":
				src = "fn f(t: read Threads, flag: bool) -> Result<u8, u8> { _ = flag; let x = [1u8, 2u8]; var n = 0u8; thread::spawn(t, " + w.call + ") as h { " + parent + " } else (_) {} return Ok(n); }"
			default:
				src = "fn f(t: read Threads, flag: bool) -> u8 { _ = flag; let x = [1u8, 2u8]; var n = 0u8; thread::spawn(t, " + w.call + ") as h { " + parent + " } else (_) {} return n; }"
			}
			rows = append(rows, oracleRow{
				name: "threads/join/" + edge + "/" + w.name, carrier: "handle", operand: "parent-block", edge: edge,
				live: "worker", arm: "ordinary", rules: "H3,H4,F2", errors: w.codes,
				source: oracleThreadHelpers + "fn count(v: read [u8; 2]) -> u8 { return v[0usize]; } fn ok(n: u8) -> Result<u8, u8> { return Ok(n); } " + src,
			})
		}
	}
	// H9, H12, O37: an owner transfers to a worker; a read loan of a
	// fresh temporary ends with the spawn's argument evaluation, before
	// the join (THREAD.0006).
	for _, c := range []struct {
		name, call string
		codes      []string
	}{
		{"buffer-transfer", "takeb(make(a))", nil},
		{"buffer-named-transfer", "takeb(move(b))", []string{"OWN.0005"}}, // H2, O7: the failure path moves nothing
		{"buffer-read-loan", "readb(b)", nil},
		{"buffer-temporary-read-loan", "readb(make(a))", []string{"THREAD.0006"}},
		{"struct-temporary-field-read-loan", "readb(mks(a).b)", []string{"THREAD.0006"}},
		{"buffer-bytes-view", "view(b.bytes)", nil},
	} {
		rows = append(rows, oracleRow{
			name: "threads/owner/" + c.name, carrier: "owner", operand: "spawn", edge: "fall-through",
			live: "cleanup", arm: "ordinary", rules: "H2,H9,H12,O22,O37", errors: c.codes,
			source: oracleOwners + "fn takeb(b: Buffer) { drop(move(b)); } fn readb(b: read Buffer) { _ = first(b); } fn view(v: read Bytes) { _ = len(v); } " +
				"fn f(t: read Threads, a: read Allocator) { let b = make(a); thread::spawn(t, " + c.call + ") as h { thread::join(move(h)); } else (_) {} }",
		})
	}
	// Split halves: each half is an independent exclusive loan (O15); a
	// worker may take one while the parent or another worker uses the
	// other, never the same one.
	for _, c := range []struct {
		name, src string
		codes     []string
	}{
		{"write-left-parent-writes-right", "thread::spawn(t, wh(write l)) as h { r[0usize] = 1u8; thread::join(move(h)); } else (_) {}", nil},
		{"write-left-parent-writes-left", "thread::spawn(t, wh(write l)) as h { l[0usize] = 1u8; thread::join(move(h)); } else (_) {}", conflict},
		{"write-left-parent-reads-left", "thread::spawn(t, wh(write l)) as h { rh(l); thread::join(move(h)); } else (_) {}", conflict},
		{"read-left-parent-reads-left", "thread::spawn(t, rh(l)) as h { rh(l); thread::join(move(h)); } else (_) {}", nil},
		{"read-left-parent-writes-left", "thread::spawn(t, rh(l)) as h { l[0usize] = 1u8; thread::join(move(h)); } else (_) {}", conflict},
		{"both-halves-to-workers", "thread::spawn(t, wh(write l)) as h { thread::spawn(t, wh(write r)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", nil},
		{"same-half-to-workers", "thread::spawn(t, wh(write l)) as h { thread::spawn(t, wh(write l)) as g { thread::join(move(g)); } else (_) {} thread::join(move(h)); } else (_) {}", conflict},
		{"write-after-join", "thread::spawn(t, wh(write l)) as h { thread::join(move(h)); } else (_) {} l[0usize] = 1u8;", nil},
		{"implicit-join-then-write", "thread::spawn(t, rh(l)) as h { rh(r); } else (_) {} l[0usize] = 1u8;", nil},
	} {
		rows = append(rows, oracleRow{
			name: "threads/split/" + c.name, carrier: "half", operand: "spawn", edge: "fall-through",
			live: "exclusive-loan", arm: "ordinary", rules: "H4,H9,O13,O15", errors: c.codes,
			source: oracleThreadHelpers + "fn f(t: read Threads) -> u8 { var arr = [1u8, 2u8, 3u8, 4u8]; split_write(write arr[..], 2usize) as l, r { " + c.src + " } else {} return arr[0usize]; }",
		})
	}
	// Atomics through places and conditionals of places (H9, H14, K17,
	// O36): any number of shared loans, never a writable loan or a
	// replacement while a worker holds one (THREAD.0008), never a move
	// while lent (LOAN.0007).
	cells := []struct{ name, setup, place, other, whole string }{
		{"binding", "var c = atomic_u32(0u32); var d = atomic_u32(0u32);", "c", "d", "c"},
		{"field", "var s = Cells(c: atomic_u32(0u32), d: atomic_u32(0u32));", "s.c", "s.d", "s"},
		{"nested-field", "var n = Nest(s: Cells(c: atomic_u32(0u32), d: atomic_u32(0u32)), n: 0u8);", "n.s.c", "n.s.d", "n"},
		{"element", "var cs = [atomic_u32(0u32), atomic_u32(0u32)];", "cs[0usize]", "cs[1usize]", "cs"},
		{"if-place", "var c = atomic_u32(0u32); var d = atomic_u32(0u32);", "(if flag { c } else { d })", "d", "c"},
		{"match-place", "var c = atomic_u32(0u32); var d = atomic_u32(0u32);", "(match flag { true => c, false => d })", "d", "c"},
	}
	for _, c := range cells {
		for _, a := range []struct {
			name, src string
			codes     []string
		}{
			{"parent-bumps", "bump($P);", nil},
			{"parent-bumps-other", "bump($O);", nil},
			{"parent-loads", "_ = atomic_load($P, AtomicOrdering::Acquire);", nil},
			{"parent-stores", "atomic_store($P, 3u32, AtomicOrdering::Release);", nil},
			{"second-worker", "thread::spawn(t, bump($P)) as g { thread::join(move(g)); } else (_) {}", nil},
			{"parent-replaces-whole", "$W = $NEW;", []string{"LOAN.0007", "THREAD.0008"}},
			{"parent-moves-whole", "drop(move($W));", []string{"LOAN.0007"}},
			{"after-join-moves", "AFTER drop(move($W));", nil},
		} {
			fresh := map[string]string{"binding": "atomic_u32(1u32)", "field": "Cells(c: atomic_u32(1u32), d: atomic_u32(1u32))",
				"nested-field": "Nest(s: Cells(c: atomic_u32(1u32), d: atomic_u32(1u32)), n: 1u8)", "element": "[atomic_u32(1u32), atomic_u32(1u32)]",
				"if-place": "atomic_u32(1u32)", "match-place": "atomic_u32(1u32)"}[c.name]
			parent, after := a.src, ""
			if rest, ok := strings.CutPrefix(a.src, "AFTER "); ok {
				parent, after = "", rest
			}
			r := strings.NewReplacer("$P", c.place, "$O", c.other, "$W", c.whole, "$NEW", fresh)
			rows = append(rows, oracleRow{
				name: "threads/atomic/" + c.name + "/" + a.name, carrier: c.name, operand: "spawn-read",
				edge: "fall-through", live: "cell-loan", arm: "ordinary", rules: "H9,H13,H14,H16,K17,O21,O36",
				source: oracleThreadHelpers + fmt.Sprintf("fn f(t: read Threads, flag: bool) { %s thread::spawn(t, bump(%s)) as h { %s thread::join(move(h)); } else (_) {} %s }",
					c.setup, c.place, r.Replace(parent), r.Replace(after)),
				errors: a.codes,
			})
		}
		if !strings.HasPrefix(c.place, "(") {
			rows = append(rows, oracleRow{
				name: "threads/atomic/" + c.name + "/write-loan-to-worker", carrier: c.name, operand: "spawn-write",
				edge: "fall-through", live: "cell-loan", arm: "ordinary", rules: "H9,H14,K17", errors: []string{"THREAD.0008"},
				source: oracleThreadHelpers + fmt.Sprintf("fn f(t: read Threads, flag: bool) { _ = flag; %s thread::spawn(t, wcell(write %s)) as h { thread::join(move(h)); } else (_) {} }", c.setup, c.place),
			})
		}
	}
	return rows
}

const oracleFunctionHelpers = `
fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 1u8) { Ok(b) => move(b), Err(_) => unreachable() }; }
@noalloc fn calm(a: read Allocator, x: u8) -> u8 { _ = a; return x; }
fn inferred(a: read Allocator, x: u8) -> u8 { _ = a; return x + 1u8; }
fn grab(a: read Allocator, x: u8) -> u8 { let b = make(a); return b.bytes[0usize] + x; }
@unsafe_call("x is below 200") fn risky(a: read Allocator, x: u8) -> u8 { _ = a; return x + 50u8; }
struct Holder { cb: @noalloc fn(read Allocator, u8) -> u8 }
fn apply(cb: @noalloc fn(read Allocator, u8) -> u8, a: read Allocator) -> u8 { return cb(a, 1u8); }
`

// oracleFunctionValueRows: function values carry their contracts (T25,
// Y10). Conversion to a @noalloc function type needs a verified or
// trust-dependent guarantee in every context that converts (C5, C6:
// COST.0003); an indirect call under @noalloc needs a @noalloc type or a
// statically resolved verified callee (C4: COST.0002); a call through a
// value of an @unsafe_call function needs a trusted body (A12: AUTH.0008).
func oracleFunctionValueRows() []oracleRow {
	var rows []oracleRow
	const nt = "@noalloc fn(read Allocator, u8) -> u8"
	contexts := []struct{ name, body string }{
		{"let", "let cb: $T = $F; return cb(a, 1u8);"},
		{"assignment", "var cb: $T = calm; cb = $F; return cb(a, 1u8);"},
		{"array", "let cbs: [$T; 2] = [calm, $F]; return cbs[1usize](a, 1u8);"},
		{"array-first", "let cbs: [$T; 2] = [$F, calm]; return cbs[0usize](a, 1u8);"},
		{"if-arm", "let cb: $T = if flag { calm } else { $F }; return cb(a, 1u8);"},
		{"match-arm", "let cb: $T = match flag { true => $F, false => calm }; return cb(a, 1u8);"},
		{"some", "let o: Option<$T> = Some($F); return match o { Some(cb) => cb(a, 1u8), None => 0u8 };"},
		{"argument", "return apply($F, a);"},
		{"struct-field", "let h = Holder(cb: $F); return (h.cb)(a, 1u8);"},
		{"returned", "return pick(flag)(a, 1u8);"},
		{"spawn-argument", "thread::spawn(t, apply($F, a)) as h { return thread::join(move(h)); } else (_) { return 0u8; }"},
	}
	for _, fn := range []struct {
		name  string
		codes []string
	}{
		{"calm", nil},     // declared and verified
		{"inferred", nil}, // C6, C7: same-module inferred summary is verified
		{"grab", []string{"COST.0003"}},
	} {
		for _, ctx := range contexts {
			pre := ""
			if ctx.name == "returned" {
				pre = "fn pick(flag: bool) -> $T { return if flag { calm } else { $F }; } "
			}
			rows = append(rows, oracleRow{
				name: "function-value/convert/" + fn.name + "/" + ctx.name, carrier: "function value", operand: ctx.name,
				edge: "fall-through", live: "contract", arm: "ordinary", rules: "T25,Y10,C5,C6,C7",
				source: oracleFunctionHelpers + strings.NewReplacer("$T", nt, "$F", fn.name).Replace(pre+"fn f(a: read Allocator, t: read Threads, flag: bool) -> u8 { _ = flag; _ = t; "+ctx.body+" }"),
				errors: fn.codes,
			})
		}
	}
	// Indirect calls inside a @noalloc function.
	for _, c := range []struct {
		name, params, body string
		codes              []string
		vote               string
	}{
		{"noalloc-parameter", "cb: $N", "return cb(a, 1u8);", nil, ""},
		{"plain-parameter", "cb: $P", "return cb(a, 1u8);", []string{"COST.0002"}, ""},
		{"noalloc-array", "cbs: [$N; 2]", "return cbs[1usize](a, 1u8);", nil, ""},
		{"plain-array", "cbs: [$P; 2]", "return cbs[1usize](a, 1u8);", []string{"COST.0002"}, ""},
		{"noalloc-option", "o: Option<$N>", "return match o { Some(cb) => cb(a, 1u8), None => 0u8 };", nil, ""},
		{"plain-option", "o: Option<$P>", "return match o { Some(cb) => cb(a, 1u8), None => 0u8 };", []string{"COST.0002"}, ""},
		{"noalloc-arms", "x: $N, y: $N", "let cb = if flag { x } else { y }; return cb(a, 1u8);", nil, ""},
		{"mixed-arms", "x: $N, y: $P", "let cb: $P = if flag { x } else { y }; return cb(a, 1u8);", []string{"COST.0002"}, ""},
		{"local-verified", "", "let cb = calm; return cb(a, 1u8);", nil,
			"C4: is a local bound once to a named @noalloc function a statically resolved verified callee?"},
		{"local-forgotten", "", "let cb: $P = calm; return cb(a, 1u8);", nil,
			"C4, C6: the value's type forgot the guarantee; does the callee still resolve statically?"},
		{"local-allocating", "", "let cb = grab; return cb(a, 1u8);", []string{"COST.0001", "COST.0002"},
			"C4, C27: an indirect call to a resolved allocating callee: may_allocate or unknown?"},
	} {
		params := c.params
		if params != "" {
			params = ", " + params
		}
		r := strings.NewReplacer("$N", nt, "$P", "fn(read Allocator, u8) -> u8")
		row := oracleRow{
			name: "function-value/noalloc-call/" + c.name, carrier: "function value", operand: "indirect-call",
			edge: "fall-through", live: "contract", arm: "ordinary", rules: "C3,C4,C6,C9,C27", errors: c.codes, vote: c.vote,
			source: oracleFunctionHelpers + "@noalloc fn f(a: read Allocator, flag: bool" + r.Replace(params) + ") -> u8 { _ = flag; " + r.Replace(c.body) + " }",
		}
		rows = append(rows, row)
	}
	// Obligations travel with the value: a call through any value of an
	// @unsafe_call function is a call written in the language (A12).
	for _, c := range []struct{ name, body string }{
		{"let", "let cb = risky; return cb(a, 1u8);"},
		{"array", "let cbs = [risky, risky]; return cbs[1usize](a, 1u8);"},
		{"if-arm", "let cb = if flag { risky } else { risky }; return cb(a, 1u8);"},
		{"some", "let o = Some(risky); return match o { Some(cb) => cb(a, 1u8), None => 0u8 };"},
		{"direct", "return risky(a, 1u8);"},
	} {
		for _, trusted := range []bool{false, true} {
			attr, codes, name := "", []string{"AUTH.0008"}, "untrusted"
			if trusted {
				attr, codes, name = "@trusted(\"x is 1\") ", nil, "trusted"
			}
			rows = append(rows, oracleRow{
				name: "function-value/obligation/" + c.name + "/" + name, carrier: "function value", operand: c.name,
				edge: "fall-through", live: "obligation", arm: "ordinary", rules: "A12,T25,Y10", errors: codes,
				source: oracleFunctionHelpers + attr + "fn f(a: read Allocator, flag: bool) -> u8 { _ = flag; " + c.body + " }",
			})
		}
	}
	// T25, Y10: the required contract is part of the function type, so a
	// value with an obligation never matches a type without one.
	for _, c := range []struct{ name, body string }{
		{"annotated", "let cb: fn(read Allocator, u8) -> u8 = risky; return cb(a, 1u8);"},
		{"mixed-array", "let cbs = [inferred, risky]; return cbs[0usize](a, 1u8);"},
		{"mixed-arms", "let cb = if flag { inferred } else { risky }; return cb(a, 1u8);"},
	} {
		rows = append(rows, oracleRow{
			name: "function-value/obligation-type/" + c.name, carrier: "function value", operand: c.name,
			edge: "fall-through", live: "obligation", arm: "ordinary", rules: "A12,T25,Y10",
			errors: []string{"TYPE.0001", "TYPE.0021"}, vote: "T25, Y10: which code reports an obligation-carrying value where the type has none?",
			source: oracleFunctionHelpers + "@trusted(\"x is 1\") fn f(a: read Allocator, flag: bool) -> u8 { _ = flag; " + c.body + " }",
		})
	}
	return rows
}

// oracleMixedArmRows: an if or match whose arms are a place on one path
// and an owned value on another (O36), in every context, for an owner
// with cleanup and a non-copy value without it. In a read context the
// place keeps its loan and the owned value ends with the full expression
// (O37); in a by-value context the place needs move (O4: OWN.0001).
func oracleMixedArmRows() []oracleRow {
	var rows []oracleRow
	type flavor struct{ name, helpers, setup, owned, read, head string }
	flavors := []flavor{
		{"cleanup", oracleOwners + "fn take(b: Buffer) -> u8 { let n = first(b); drop(move(b)); return n; } ",
			"let p = make(a); let q = make(a);", "make(a)", "first", "head"},
		{"no-cleanup", "fn mk() -> [u8; 2] { return [1u8, 2u8]; } fn first(x: read [u8; 2]) -> u8 { return x[0usize]; } fn take(x: [u8; 2]) -> u8 { return x[0usize]; } fn head(x: read [u8; 2]) -> View<Bytes> from x { return x[..]; } fn add(x: u8, y: u8) -> u8 { return x + y; } fn ok(n: u8) -> Result<u8, u8> { return Ok(n); } fn work(n: u8) { _ = n; } ",
			"let p = [1u8, 2u8]; let q = [3u8, 4u8];", "mk()", "first", "head"},
	}
	shapes := []struct{ name, expr string }{
		{"if-place-first", "(if flag { p } else { $NEW })"},
		{"if-owned-first", "(if flag { $NEW } else { p })"},
		{"match-place-first", "(match flag { true => p, false => $NEW })"},
		{"match-three", "(match k { 0 => p, 1 => $NEW, _ => q })"},
	}
	read := []struct {
		name, ret, body string
		codes           []string
		vote            string
	}{
		{"argument", "u8", "return $R($X);", nil, ""},
		{"let", "u8", "let n = $R($X); return n + $R(p);", nil, ""},
		{"discard", "u8", "_ = $X; return $R(p);", nil, ""},
		{"if-condition", "u8", "if $R($X) == 1u8 { return $R(p); } return 0u8;", nil, ""},
		{"while-condition", "u8", "var i = 0u8; while i < $R($X) { i += 1u8; } return i + $R(p);", nil, ""},
		{"match-subject-value", "u8", "return match $R($X) { 1 => $R(p), _ => 0u8 };", nil, ""},
		{"range-bound", "u8", "var n = 0u8; for i in 0u8..$R($X) { n += i; } return n + $R(p);", nil, ""},
		{"later-argument-exits", "u8", "return add($R($X), if flag { return 9u8 } else { 1u8 });", nil, ""},
		{"propagate", "Result<u8, u8>", "let n = ok($R($X))?; return Ok(n + $R(p));", nil, ""},
		{"view-after-call", "u8", "return $H($X)[0usize] + $R(p);", []string{"LOAN.0007"}, ""}, // O37: the owned path's loan ended
		{"view-kept", "u8", "let v = $H($X); return v[0usize];", []string{"LOAN.0007"}, ""},
		{"view-returned", "View<Bytes> from p", "return $H($X);", []string{"LOAN.0006"}, ""},
		{"spawn-read", "u8", "thread::spawn(t, work($R($X))) as h { thread::join(move(h)); } else (_) {} return $R(p);", nil, ""},
	}
	// E4, O37: an owned path holding a pending Result abandons it where
	// the full expression ends, once, in every read context.
	flavors = append(flavors, flavor{"pending", oracleOwners + "fn hb(h: read H) -> u8 { return first(h.b); } fn hv(h: read H) -> View<Bytes> from h { return head(h.b); } ",
		"", "mkh(a)", "hb", "hv"})
	for _, fl := range flavors {
		for _, sh := range shapes {
			x := strings.ReplaceAll(sh.expr, "$NEW", fl.owned)
			for _, ctx := range read {
				if sh.name == "match-three" && ctx.name == "view-returned" {
					continue // the local q path would add its own LOAN.0006
				}
				codes := ctx.codes
				if fl.name == "pending" {
					if strings.HasPrefix(ctx.name, "view-") {
						continue
					}
					codes = []string{"RESULT.0001"}
				}
				body := strings.NewReplacer("$X", x, "$R", fl.read, "$H", fl.head).Replace(ctx.body)
				params := "a: read Allocator, t: read Threads, flag: bool, k: u8"
				if fl.name == "pending" {
					params += ", p: read H, q: read H" // borrowed: their Results are the caller's
				}
				setup := fl.setup
				if ctx.name == "view-returned" {
					params = "a: read Allocator, t: read Threads, flag: bool, k: u8, p: read " + map[string]string{"cleanup": "Buffer", "no-cleanup": "[u8; 2]"}[fl.name]
					setup = strings.Replace(setup, "let p = make(a); ", "", 1)
					setup = strings.Replace(setup, "let p = [1u8, 2u8]; ", "", 1)
				}
				rows = append(rows, oracleRow{
					name: "mixed-arms/read/" + fl.name + "/" + sh.name + "/" + ctx.name, carrier: "arm place/owned", operand: ctx.name,
					edge: "fall-through", live: fl.name, arm: sh.name, rules: "O13,O19,O21,O36,O37,E4", errors: codes, vote: ctx.vote,
					source: fl.helpers + "fn f(" + params + ") -> " + ctx.ret + " { _ = flag; _ = k; _ = a; _ = t; " + setup + " _ = q; " + body + " }",
				})
			}
			// By value, the place arm is a named non-copy value passed
			// without move (O4, O36: OWN.0001); with move(p) it transfers
			// on that path only, which O7 rejects for an owner with
			// cleanup at the join (OWN.0005) and which leaves a plain
			// value moved for a later read (OWN.0002).
			if fl.name == "pending" {
				continue
			}
			for _, ctx := range []struct{ name, body string }{
				{"by-value-argument", "return take($X);"},
				{"let", "let y = $X; return take(move(y));"},
				{"return-by-value", "let y = take($X); return y;"},
				{"some", "let o = Some($X); return match move(o) { Some(y) => take(move(y)), None => 0u8 };"},
			} {
				if sh.name == "match-three" {
					continue // q is a second place arm
				}
				rows = append(rows, oracleRow{
					name: "mixed-arms/by-value/" + fl.name + "/" + sh.name + "/" + ctx.name, carrier: "arm place/owned", operand: ctx.name,
					edge: "fall-through", live: fl.name, arm: sh.name, rules: "O4,O36", errors: []string{"OWN.0001"},
					source: fl.helpers + "fn f(a: read Allocator, flag: bool, k: u8) -> u8 { _ = flag; _ = k; _ = a; " + fl.setup + " _ = q; " +
						strings.ReplaceAll(ctx.body, "$X", x) + " }",
				})
				moved := strings.Replace(x, " p ", " move(p) ", 1)
				moved = strings.Replace(moved, "=> p,", "=> move(p),", 1)
				codes := []string{"OWN.0005"}
				if fl.name == "no-cleanup" {
					codes = nil
				}
				rows = append(rows, oracleRow{
					name: "mixed-arms/by-value-move/" + fl.name + "/" + sh.name + "/" + ctx.name, carrier: "arm move/owned", operand: ctx.name,
					edge: "fall-through", live: fl.name, arm: sh.name, rules: "O4,O7,O34,O36", errors: codes,
					source: fl.helpers + "fn f(a: read Allocator, flag: bool, k: u8) -> u8 { _ = flag; _ = k; _ = a; " + fl.setup + " _ = q; " +
						strings.ReplaceAll(ctx.body, "$X", moved) + " }",
				})
			}
		}
	}
	return rows
}
