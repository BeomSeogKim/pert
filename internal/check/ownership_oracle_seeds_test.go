package check

import "strings"

func oracleSeeds() []oracleRow {
	var rows []oracleRow
	add := func(id, carrier, operand, edge, live, arm, rules, src string, codes ...string) {
		rows = append(rows, oracleRow{name: "seed/" + id, carrier: carrier, operand: operand, edge: edge,
			live: live, arm: arm, rules: rules, source: src, errors: codes})
	}
	const ordinary = "ordinary"
	const next = "fall-through"
	const result = "pending-result"
	const view = "shared-loan"
	const flow = "ownership"
	const plain = "none"

	add("R04-01-native-declaration", "variant", "structural-comparison", next, plain, ordinary, "E26,E27",
		"enum Pair { Val(u8, u8) } @test fn compare() { assert(Pair::Val(1, 2) != Pair::Val(1, 3)); }")
	add("R04-01-later-results", "variant", "structural-comparison", next, result, ordinary, "E4,E28,F4",
		"enum E { Pair(u8, Result<u8, u8>) } fn f() -> bool { return E::Pair(0, Ok(1)) == E::Pair(0, Ok(2)); }", "RESULT.0001", "RESULT.0001")
	add("R04-02-unit", "binding", "match", next, plain, "shadowed", "S16,Y24",
		"@export(\"p_unit\") fn f() -> u32 { return match () { () => 1, _ => 2 }; }")
	for _, edge := range []string{"break", "return", "continue"} {
		add("R04-03-bare-array-"+edge, "binding", "iteration", edge, view, ordinary, "S14,O13,O21,Q4",
			"fn f() { var a: [u8; 1] = [1]; for b in a { _ = b; a[0] = 2; "+edge+"; } }")
		rows[len(rows)-1].errors = []string{"LOAN.0001", "LOAN.0010"}
		rows[len(rows)-1].vote = "S14/Q4: does implicit iteration count as a view for LOAN.0001, or use LOAN.0010?"
		add("R04-03-explicit-view-"+edge, "element", "iteration", edge, view, ordinary, "S14,O18,O21,Q4",
			"fn f() { var a: [u8; 1] = [1]; for b in a[..] { _ = b; a[0] = 2; "+edge+"; } }", "LOAN.0001")
	}
	add("R04-03-writable-slice", "element", "iteration", next, view, ordinary, "S14,O13,O21,Q4",
		"fn f(a: write Bytes) { for b in a { _ = b; a[0] = 0; } }")
	rows[len(rows)-1].errors = []string{"LOAN.0001", "LOAN.0010"}
	rows[len(rows)-1].vote = "S14/Q4: exact code for conflict with implicit shared iteration of a write slice"
	add("R04-04-reservation", "binding", "assignment-rhs", next, "reservation", ordinary, "I3,I6,Q4",
		"fn identity(b: Buffer) -> Buffer { return move(b); } fn f(b: Buffer) -> Buffer { var x = move(b); x = identity(move(x)); return move(x); }", "LOAN.0009")
	const pairChange = "struct Pair { value: u8 } fn changing(p: write Pair) -> Pair { p.value = 2u8; return Pair(value: 3u8); } "
	for _, form := range []struct{ name, stmt string }{
		{"equality", "_ = p == changing(write p);"},
		{"assert-eq", "assert_eq(p, changing(write p));"},
	} {
		add("R04-05-"+form.name, "binding", "structural-comparison", next, view, ordinary, "E27,I1,O12,X6",
			pairChange+"fn f() { var p = Pair(value: 1u8); "+form.stmt+" }", "LOAN.0010")
	}
	add("R04-06-scope", "binding", "scope", next, result, ordinary, "E4,E5",
		"fn f() { let r: Option<Result<u8, u8>> = Some(Ok(1)); _ = r; }", "RESULT.0001")
	add("R04-06-field-store", "field", "assignment-rhs", next, result, ordinary, "E4,E5",
		"struct Pair { value: Result<u8, u8> } fn f() -> Pair { var p = Pair(value: Ok(1)); p.value = Ok(2); return move(p); }", "RESULT.0001")
	for _, arms := range []struct{ name, pattern string }{
		{"separate", "E::A => {}, E::B(_) => {}"},
		{"shared", "E::A | E::B(_) => {}"},
	} {
		add("R04-06-ignored-"+arms.name, "variant", "match", next, result, ordinary, "E4,E5,F1",
			"enum E { A, B(Result<u8,u8>) } fn f(x: E) { match move(x) { "+arms.pattern+" } }", "RESULT.0001")
	}
	add("R04-07-discard-last-payload", "variant", "discard", next, result, ordinary, "E4,E5,F4",
		"enum Hold { Pair(Buffer, Result<u8,u8>) } fn f(x: Buffer) { _ = Hold::Pair(move(x), Ok(1)); }", "RESULT.0001")
	add("R04-07-discard-first-payload", "variant", "discard", next, result, ordinary, "E4,E5,F4",
		"enum Hold { Pair(Result<u8,u8>, Buffer) } fn f(x: Buffer) { _ = Hold::Pair(Ok(1), move(x)); }", "RESULT.0001")
	add("R04-07-propagated-last-payload", "variant", "propagation-operand", "propagate", result, ordinary, "E4,E5,I5,F4",
		"enum E { Pair(u8, Result<u8,u8>) } fn consume(n: u8, e: E) -> Result<u8,u8> { _ = n; return match move(e) { E::Pair(_, r) => move(r) }; } fn f(r: Result<u8,u8>) -> Result<u8,u8> { let e = E::Pair(0, Ok(1)); let n = move(r)?; return consume(n, move(e)); }", "RESULT.0001")
	add("R04-08-move-constant", "binding", "move", "return", flow, ordinary, "O38,K11",
		"const K: u8 = 7; fn f() -> u8 { return move(K); }", "SYN.0009")
	add("R04-08-move-whole-array-view", "element", "move", next, flow, ordinary, "O38,K11",
		"fn f(x: [u8; 1]) { _ = move(x[..]); }", "SYN.0009")
	const sink = "struct Pair { x: u8 } fn sink(p: Pair) { _ = p.x; } "
	for _, subject := range []string{"1u8", "2u8"} {
		var codes []string
		if subject == "2u8" {
			codes = []string{"OWN.0002"}
		}
		add("R04-09-join-"+subject, "binding", "match", "return", flow, "shadowed", "S16,O4,O6,G10",
			sink+"fn f() -> u8 { let p = Pair(x: 5); match "+subject+" { 1 => {}, _ => { sink(move(p)); } } return p.x; }", codes...)
	}
	add("R04-10-length-coverage", "element", "const-length", next, plain, ordinary, "S16,T9,T29,I19",
		"fn f(x: read [u8; match true { true => 1 }]) { _ = len(x); }", "FLOW.0003")
	add("R04-10-length-arm-type", "element", "const-length", next, plain, "constant-pruned", "S12,T9,T29,I19,Q3",
		"fn f(x: read [u8; if true { 1 } else { false }]) { _ = len(x); }", "TYPE.0001")
	add("R04-10-length-float", "element", "const-length", next, plain, ordinary, "T9,T29,I19",
		"fn f(x: read [u8; if 0.0f32 < 1.0f32 { 1 } else { 2 }]) -> usize { return len(x); }")
	add("R04-11-constant-call", "binding", "const-init", next, plain, ordinary, "T29,I19",
		"fn one() -> u8 { return 1; } const N: u8 = one(); fn f() -> u8 { return N; }", "CONST.0002")
	for _, repr := range []struct{ name, value string }{{"direct", "1u16"}, {"grouped", "(1u16)"}} {
		add("R04-12-discriminant-"+repr.name, "variant", "const-init", next, plain, ordinary, "T2,T21,I19,Q3",
			"@repr(u8) enum E { A = "+repr.value+" }")
		rows[len(rows)-1].vote = "T21: must a discriminant already have the backing type or only be representable by it?"
	}
	add("R04-13-later-clock", "variant", "spawn", next, "transfer", ordinary, "H7,H8,H11",
		"enum Message { Info(u8, Clock) } fn consume(m: Message) { _ = m; } fn f(t: read Threads, c: Clock) { let m = Message::Info(1, move(c)); thread::spawn(t, consume(move(m))) as _ {} else (_) {} }", "THREAD.0004")
	add("R04-14-assert-evidence-source", "fresh-temporary", "call", next, plain, ordinary, "X6",
		"@test(trap = assert_failed) fn proof() { assert_eq(3u8, 4u8); }")
	for _, expr := range []struct{ name, value string }{{"and", "true && stop()"}, {"or", "false || stop()"}} {
		add("R04-15-forced-"+expr.name, "binding", "binary-left-to-right", "never", plain, "constant-pruned", "I2,S11,T24",
			"fn stop() -> never { unreachable(); } fn f() -> never { _ = "+expr.value+"; }")
	}
	add("R04-16-query-source", "binding", "query-source", next, plain, ordinary, "D18,D24",
		"")
	rows[len(rows)-1].modules = map[string]string{
		"app::parent":        "@trusted(\"Outer.\") fn child() {}",
		"app::parent::child": "@trusted(\"Inner.\") fn touch() {}",
	}
	add("R04-17-query-source", "binding", "query-source", next, plain, ordinary, "A34,B9,K25",
		"@trusted(\"Valid storage.\") @unsafe_call(\"Caller supplies storage.\") @export(\"poke\") fn poke(p: RawPtr<u8>) { raw_store(p, 0u8); }")
	add("R04-18-missing-owner-body", "binding", "query-source", next, plain, ordinary, "A33,D23",
		"@trusted(\"Destination is writable.\") fn poke(p: RawPtr<u8>) { raw_store(p, 0u8); missing(); }", "NAME.0001")
	add("R04-18-duplicate-owner", "binding", "query-source", next, plain, ordinary, "A33,D23",
		"@trusted(\"First.\") fn poke() {} @trusted(\"Second.\") fn poke() {}", "NAME.0004")
	add("R04-19-aggregate-slices", "element", "structural-comparison", next, view, ordinary, "K8,E26",
		"struct One { a: u8 } @test fn aggregate_slices() { let left = [One(a: 1u8)]; let right = [One(a: 1u8)]; assert(equal_elements(left[..], right[..])); }")
	add("R04-20-callback", "binding", "conversion", next, plain, ordinary, "A35,T25,Y11",
		"@export(\"provided\") @unsafe_call(\"Host obligation.\") fn provided(x: u32) -> u32 { return x; } @trusted(\"Fixture.\") fn adapt() { let f: extern(C) fn(u32) -> u32 = provided; _ = f; }", "ABI.0002")
	add("R04-21-thread-facts-source", "binding", "spawn", "return", plain, ordinary, "H3,H21",
		"fn worker() -> u8 { return 1; } fn f(t: read Threads) -> u8 { thread::spawn(t, worker()) as task { return thread::join(move(task)); } else (_) { return 2; } }")
	add("R04-22-cycle-root", "binding", "const-init", next, plain, ordinary, "T29,I19,D2",
		"const A: u8 = B; const B: u8 = C; const C: u8 = B;", "CONST.0001")
	rows[len(rows)-1].vote = "D2/T29: choose primary sites and count for the B/C cycle and its dependent A"
	add("R04-23-constant-cascade", "binding", "const-length", next, plain, ordinary, "D6,T29,I19", "", "CONST.0003")
	rows[len(rows)-1].modules = map[string]string{
		"app::z":    "pub const N: usize = 1 / 0;",
		"app::test": "import app::z; fn f(x: read [u8; z::N]) -> usize { return len(x); }",
	}
	add("R05-01-conditional-array", "if-place", "iteration", "break", view, ordinary, "S14,O36,O21,Q4",
		"fn f(flag: bool) { var a = [1u8]; var b = [2u8]; for x in if flag { a } else { b } { _ = x; a[0] = 2; break; } }")
	rows[len(rows)-1].errors = []string{"LOAN.0001", "LOAN.0010"}
	rows[len(rows)-1].vote = "S14/Q4: exact code for the implicit iteration loan"
	add("R05-01-conditional-view-control", "if-place", "iteration", "break", view, ordinary, "S14,O36,O21,Q4",
		"fn f(flag: bool) { var a = [1u8]; var b = [2u8]; for x in if flag { a[..] } else { b[..] } { _ = x; a[0] = 2; break; } }", "LOAN.0001")
	const observe = "fn observe(x: read Option<Result<u8,u8>>) { _ = x; } "
	add("R05-02-temporary-read", "fresh-temporary", "call-first", next, result, ordinary, "E4,E5,O37",
		observe+"fn f() { observe(Some(Ok(1))); }", "RESULT.0001")
	add("R05-03-reservation-return", "binding", "assignment-rhs", "return", "reservation", ordinary, "I3,I6,O21",
		"fn f(flag: bool, b: Buffer, c: Buffer) -> Buffer { var x = move(b); x = if flag { return move(x) } else { move(c) }; return move(x); }", "LOAN.0009")
	add("R05-04-fieldless-comparison", "binding", "binary-left-to-right", next, "scalar-copy", ordinary, "E25,O1,I1",
		"enum E { A, B } fn change(x: write E) -> E { x = E::B; return E::B; } fn f() { var x = E::A; _ = x == change(write x); }")
	const resultFields = "struct Pair { a: Option<Result<u8,u8>>, b: Result<u8,u8> } "
	add("R05-05-sibling", "field", "assignment-rhs", next, result, ordinary, "E4,E5",
		resultFields+"fn f() -> Pair { var p = Pair(a: None, b: Ok(1)); p.a = Some(Ok(2)); return move(p); }")
	add("R05-06-result-free-conditional", "if-place", "structural-comparison", next, result, ordinary, "E4,E28,F4,I2",
		"enum E { Plain(u8), Pair(u8, Result<u8,u8>) } fn f(flag: bool) -> bool { return (if flag { E::Plain(1) } else { E::Plain(2) }) == E::Plain(2); }")
	const shadow = "fn f() -> u8 { let p = Pair(x: 5); while true { match $subject { $pat => { break; }, _ => { sink(move(p)); break; } } } return p.x; }"
	add("R05-07-shadowed-integer", "binding", "match", "break", flow, "shadowed", "S16,I2,O6",
		sink+strings.NewReplacer("$subject", "1u8", "$pat", "1").Replace(shadow))
	add("R05-12-unit-never", "binding", "match", "never", plain, "shadowed", "I2,S11,S16,T24",
		"fn f() -> never { match () { () => { unreachable(); }, _ => {} } }")
	add("R05-12-const-never", "binding", "binary-left-to-right", "never", plain, "constant-pruned", "I2,S11,T24,T29",
		"const D: bool = true; fn stop() -> never { unreachable(); } fn f() -> never { _ = D && stop(); }")
	add("R06-01-projected-iteration-source", "nested-field", "iteration", "return", view, ordinary, "S14,O19,I7",
		"struct Cell { a: [u8; 1] } struct S { cells: [Cell; 1] } fn f(s: write S) -> View<Bytes> from s { for item in s.cells { return item.a[..]; } return s.cells[0].a[..]; } @export(\"answer\") fn answer() -> u8 { return 42; }")
	const early = "struct P { x: u8 } fn change(p: write P) -> P { p.x = 1u8; return P(x: 2u8); } fn observe(p: read P, v: P) { _ = p.x; _ = v.x; } "
	for _, form := range []struct{ name, expr string }{
		{"call", "observe(v, if flag { return change(write v) } else { P(x: 3u8) });"},
		{"comparison", "_ = v == if flag { return change(write v) } else { P(x: 3u8) };"},
	} {
		add("R06-02-"+form.name, "binding", form.name, "return", view, ordinary, "I1,I5,E27,O12",
			early+"fn f(flag: bool) -> P { var v = P(x: 0u8); "+form.expr+" return move(v); }", "LOAN.0010")
	}
	add("R06-03-temporary-return", "fresh-temporary", "call-first", "return", result, ordinary, "I5,E4,E5",
		"fn consume(r: Result<u8,u8>, n:u8) { match move(r) { Ok(_) => {}, Err(_) => {} } _ = n; } fn mk() -> Result<u8,u8> { return Ok(1); } fn f(flag: bool) -> u8 { consume(mk(), if flag { return 0 } else { 1 }); return 2; }", "RESULT.0001")
	for _, mixed := range []struct{ name, expr string }{
		{"if", "if flag { x } else { Some(Ok(1)) }"},
		{"match", "match flag { true => x, false => Some(Ok(1)) }"},
	} {
		add("R06-04-discard-"+mixed.name, mixed.name+"-place", "discard", next, result, ordinary, "E4,E5,O36",
			"fn f(flag: bool) { let x: Option<Result<u8,u8>> = None; _ = "+mixed.expr+"; }", "RESULT.0001")
	}
	const temporaryField = "struct H { a: Option<Result<u8,u8>> } "
	add("R06-05-projected-read", "projected-temporary", "call-first", next, result, ordinary, "E4,E5,O36,O37",
		temporaryField+observe+"fn f() { observe(H(a: Some(Ok(1))).a); }", "RESULT.0001")
	add("R06-05-projected-discard", "projected-temporary", "discard", next, result, ordinary, "E4,E5,O36",
		temporaryField+"fn f() { _ = H(a: Some(Ok(1))).a; }", "RESULT.0001")
	add("R06-05-indexed-discard", "projected-temporary", "discard", next, result, ordinary, "E4,E5,O36",
		"fn mk() -> Option<Result<u8,u8>> { return Some(Ok(1)); } fn f() { _ = [mk(), mk()][1usize]; }")
	// Stage-0 fence (T104): TOOL.0015 instead of accepting is allowed until
	// projected temporaries with unknown obligations are fixed; remove
	// "TOOL.0015" then. The spec's answer stays RESULT.0001.
	rows[len(rows)-1].errors = []string{"RESULT.0001", "TOOL.0015"}
	rows[len(rows)-1].vote = "E4/E5/D2: count of RESULT.0001 occurrences for two abandoned components of one temporary"
	add("R06-06-unselected-move", "binding", "match", next, flow, "constant-pruned", "G9,G10,O4",
		sink+"fn f() { let p = Pair(x: 0u8); match 1u8 { 0 => { sink(move(p)); _ = p.x; }, 1 => {}, _ => {} } }", "OWN.0002")
	const overlap = "fn pair(a: read u8, b: write u8) { _ = a; b = 1u8; } "
	for _, gate := range []struct {
		name, stmt, arm string
		want            []string
	}{
		{"ordinary", "if flag { pair(u, write u); }", ordinary, []string{"LOAN.0010"}},
		{"shadowed", "match 1u8 { 1 => {}, _ => { pair(u, write u); } }", "shadowed", []string{"LOAN.0010"}},
		{"constant-pruned", "if false { pair(u, write u); }", "constant-pruned", []string{"LOAN.0010"}},
		{"target-excluded", "if target::os == target::Os::Linux { pair(u, write u); }", "target-excluded", nil},
	} {
		add("R06-06-arm-"+gate.name, "binding", "call-first-to-last", next, view, gate.arm, "G9,G10,I5,O12",
			overlap+"fn f(flag: bool) { _ = flag; var u = 0u8; "+gate.stmt+" }", gate.want...)
	}
	const failingMatch = "match move(r) { Ok(b) => b, Err(_) => false }"
	for _, shape := range []struct{ name, stmt string }{
		{"bare", "return " + failingMatch + ";"},
		{"grouped", "return (" + failingMatch + ");"},
		{"initializer", "let b: bool = ((" + failingMatch + ")); return b;"},
	} {
		add("R06-07-cascade-"+shape.name, "binding", "match", "return", result, ordinary, "D6,E30,Q3",
			"fn f(r: Result<u8, Buffer>) -> bool { "+shape.stmt+" }", "TYPE.0001")
	}
	const targetIf = "fn f() { observe(if target::os == target::Os::Macos { None } else { Some(Ok(1u8)) }); }"
	add("R06-08-target-if-darwin", "fresh-temporary", "call-first", next, result, "target-excluded", "G9,G10,E4,O37", observe+targetIf)
	add("R06-08-target-if-linux", "fresh-temporary", "call-first", next, result, ordinary, "G9,G10,E4,O37", observe+targetIf, "RESULT.0001")
	rows[len(rows)-1].target = linuxTarget
	add("R06-08-target-match", "fresh-temporary", "call-first", next, result, "target-excluded", "G9,G10,E4,O37",
		observe+"fn f() { observe(match target::os { target::Os::Macos => None, target::Os::Linux => Some(Ok(1u8)), target::Os::Windows => None }); }")
	add("R06-09-nested-sibling", "nested-field", "assignment-rhs", next, result, ordinary, "E4,E5",
		resultFields+"struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = Some(Ok(2)); return move(p); }")
	add("R06-09-element-sibling", "element", "assignment-rhs", next, result, ordinary, "E4,E5",
		"fn f() -> [Option<Result<u8,u8>>; 2] { var p: [Option<Result<u8,u8>>; 2] = [None, Some(Ok(1))]; p[0usize] = Some(Ok(2)); return move(p); }")
	for _, expr := range []struct{ name, value string }{
		{"if", "if true { None } else { Some(Ok(1u8)) }"},
		{"match", "match true { true => None, false => Some(Ok(1u8)) }"},
	} {
		add("R06-10-dead-comparison-"+expr.name, "fresh-temporary", "structural-comparison", next, result, "constant-pruned", "E4,E28,I2",
			"fn f(x: read Option<Result<u8,u8>>) -> bool { return x == "+expr.value+"; }")
	}
	for _, tc := range []struct{ name, subject string }{{"char", "'x'"}, {"unit", "()"}} {
		add("R06-11-shadowed-"+tc.name, "binding", "match", "break", flow, "shadowed", "S16,I2,O6",
			sink+strings.NewReplacer("$subject", tc.subject, "$pat", tc.subject).Replace(shadow))
	}
	add("R06-15-unit-never", "binding", "match", "never", plain, "shadowed", "I2,S11,S16,T24",
		"fn f() -> never { match () { () => { unreachable(); }, _ => {} } }")
	add("R06-15-const-never", "binding", "binary-left-to-right", "never", plain, "constant-pruned", "I2,S11,T24,T29",
		"const D: bool = true; fn stop() -> never { unreachable(); } fn f() -> never { _ = D && stop(); }")
	add("R06-16-constant-array-source", "binding", "iteration", next, view, ordinary, "S14,B1,O18",
		"const A: [u8; 2] = [1, 2]; @export(\"sum\") fn sum() -> u8 { var total = 0u8; for x in A { total += x; } return total; }")
	// R07-1, G9, G10: the right operand that a literal left operand of
	// && or || does not select, and the body of a while whose condition
	// is a literal false, are checked as ordinary code from their entry;
	// neither their end nor a loop exit they take reaches later code.
	const uses = sink + "fn see(p: read Pair) { _ = p.x; } fn tr(p: read Pair) -> bool { _ = p.x; return true; } "
	for _, op := range []struct{ name, left string }{{"false-and", "false &&"}, {"true-or", "true ||"}, {"not-true-and", "!true &&"}} {
		add("R07-01-"+op.name+"-moved", "binding", "short-circuit", next, flow, "constant-pruned", "G9,G10,I2,O4",
			uses+"fn f() -> bool { let p = Pair(x: 1u8); sink(move(p)); return "+op.left+" tr(p); }", "OWN.0002")
		add("R07-01-"+op.name+"-overlap", "binding", "short-circuit", next, view, "constant-pruned", "G9,G10,I5,O12",
			"fn pr(a: read u8, b: write u8) -> bool { _ = a; b = 1u8; return true; } fn f() -> bool { var u = 0u8; return "+op.left+" pr(u, write u); }", "LOAN.0010")
	}
	add("R07-01-false-and-projected-pending", "projected-temporary", "short-circuit", next, result, "constant-pruned", "G9,G10,E4,E5,O36",
		"struct HR { a: Result<u8, u8>, b: u8 } fn f() -> bool { return false && HR(a: Ok(1u8), b: 1u8).b == 1u8; }", "RESULT.0001")
	add("R07-01-false-and-mixed-arms", "fresh-temporary", "short-circuit", next, result, "constant-pruned", "G9,G10,E4,O37",
		"fn see(x: read Option<Result<u8, u8>>) -> bool { _ = x; return true; } fn f(flag: bool, x: read Option<Result<u8, u8>>) -> bool { return false && see(if flag { x } else { Some(Ok(1u8)) }); }", "RESULT.0001")
	for _, op := range []struct{ name, left string }{{"false-and", "false &&"}, {"true-or", "true ||"}} {
		// A projection from a call result holding an Option<Result> ends
		// the whole temporary, whose possibly present Result is pending
		// (E31, 1cecbdf; was the T104 TOOL.0015 fence), also unselected.
		add("R07-01-"+op.name+"-projected-fence", "projected-temporary", "short-circuit", next, result, "constant-pruned", "G9,G10,O36,E31",
			"struct H { a: Option<Result<u8, u8>>, b: u8 } fn mkh() -> H { return H(a: None, b: 1u8); } fn f() -> bool { return "+op.left+" mkh().b == 1u8; }", "RESULT.0001")
	}
	add("R07-01-false-and-break-stays", "binding", "short-circuit", "break", flow, "constant-pruned", "G10,S16,O6",
		uses+"fn f(flag: bool) { var p = Pair(x: 1u8); while flag { sink(move(p)); _ = false && (if flag { break } else { true }); p = Pair(x: 2u8); } see(p); }")
	add("R07-01-false-and-continue-stays", "binding", "short-circuit", "continue", flow, "constant-pruned", "G10,S16,O6",
		uses+"fn f(flag: bool) { var p = Pair(x: 1u8); while flag { sink(move(p)); _ = false && (if flag { continue } else { true }); p = Pair(x: 2u8); } see(p); }")
	for _, cond := range []struct{ name, cond string }{{"false", "false"}, {"not-true", "!true"}} {
		add("R07-01-while-"+cond.name+"-moved", "binding", "while-body", next, flow, "constant-pruned", "G9,G10,O4",
			uses+"fn f() { let p = Pair(x: 1u8); while "+cond.cond+" { sink(move(p)); see(p); } }", "OWN.0002")
	}
	add("R07-01-while-false-overlap", "binding", "while-body", next, view, "constant-pruned", "G9,G10,I5,O12",
		overlap+"fn f() { var u = 0u8; while false { pair(u, write u); } }", "LOAN.0010")
	for _, edge := range []string{next, "break", "continue"} {
		exit := map[string]string{next: "", "break": " break;", "continue": " continue;"}[edge]
		add("R07-01-while-false-"+edge+"-stays", "binding", "while-body", edge, flow, "constant-pruned", "G10,S13,S16,O6",
			uses+"fn f() { let p = Pair(x: 1u8); while false { sink(move(p));"+exit+" } see(p); }")
	}
	// R07-2: does a loan live after unselected code stay live inside it?
	// The isolated reading (T104) accepts; the literal one rejects.
	for _, tc := range []struct{ name, src string }{
		{"if", "fn f() -> u8 { var a = [1u8, 2u8]; let v = a[..]; if false { a[0usize] = 9u8; } return v[0usize]; }"},
		{"short-circuit", "fn wr(a: write [u8; 2]) -> bool { a[0usize] = 1u8; return true; } fn f() -> u8 { var a = [1u8, 2u8]; let v = a[..]; _ = false && wr(write a); return v[0usize]; }"},
	} {
		add("R07-02-live-into-unselected-"+tc.name, "element", tc.name, next, view, "constant-pruned", "G10,O21,I2", tc.src)
		rows[len(rows)-1].vote = "G10: is a loan that is live after unselected code live inside it (literal reading: LOAN.0001; isolated reading: accept)?"
	}
	add("R07-02-unselected-continuation", "binding", "short-circuit", next, flow, "constant-pruned", "G10,O4,I2",
		uses+"fn tk(p: Pair) -> bool { _ = p.x; return true; } fn f() -> bool { let p = Pair(x: 1u8); return false && tk(move(p)) && tk(move(p)); }")
	rows[len(rows)-1].vote = "G10: does the end of an unselected operand reach the code a true value would reach (literal reading: OWN.0002; isolated reading: accept)?"
	// T113, T34: every operand and arm of a required constant uses T29
	// forms, also one I2 skips (R07-3 k10, k11); evaluation errors only
	// where evaluation reaches. Q32: one CONST.0003 per failing operation.
	const g = "fn g() -> usize { return 2usize; } "
	add("T113-skipped-call-const", "binding", "const-init", next, plain, "constant-pruned", "T29,T34,I19",
		g+"const N: usize = if true { 2usize } else { g() }; fn f() -> usize { return N; }", "CONST.0002")
	add("T113-skipped-call-length", "element", "const-length", next, plain, "constant-pruned", "T9,T29,T34,I19",
		g+"struct S { a: [u8; if true { 2usize } else { g() }] } fn f(s: read S) -> u8 { return s.a[0usize]; }", "CONST.0002")
	add("T113-skipped-call-match", "binding", "const-init", next, plain, "constant-pruned", "T29,T34,I19",
		g+"const N: usize = match true { true => 1usize, false => g() }; fn f() -> usize { return N; }", "CONST.0002")
	add("T113-skipped-call-operand", "binding", "const-init", next, plain, "constant-pruned", "T29,T34,I2",
		"fn h() -> bool { return true; } const B: bool = false && h(); fn f() -> bool { return B; }", "CONST.0002")
	add("T113-skipped-call-repeat", "element", "const-length", next, plain, "constant-pruned", "T9,T29,T34",
		g+"fn f() -> [u8; 2] { return [0u8; if true { 2usize } else { g() }]; }", "CONST.0002")
	add("T113-skipped-division", "element", "const-length", next, plain, "constant-pruned", "T29,T34,Q5",
		"const N: usize = if true { 2usize } else { 1usize / 0usize }; struct S { a: [u8; if false { 1usize / 0usize } else { N }] } fn f(s: read S) -> usize { return len(s.a); }")
	add("T113-one-invalid-operation", "element", "const-length", next, plain, ordinary, "D6,Q32,T29",
		"const N: usize = 1usize / 0usize; const M: usize = N + 1usize; struct S { a: [u8; N] } fn f(s: read S) -> usize { return M + len(s.a) + len([0u8; N]); }", "CONST.0003")
	// T113, R06-9, B-11: a nested or element store replaces only its part.
	add("T113-nested-pending-overwrite", "nested-field", "assignment-rhs", next, result, ordinary, "E4,E5",
		resultFields+"struct Outer { h: Pair } fn f() -> Outer { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.b = Ok(2); return move(p); }", "RESULT.0001")
	add("T113-element-pending-overwrite", "element", "assignment-rhs", next, result, ordinary, "E4,E5",
		"fn f() -> [Option<Result<u8,u8>>; 2] { var p: [Option<Result<u8,u8>>; 2] = [None, Some(Ok(1))]; p[1usize] = None; return move(p); }", "RESULT.0001")
	add("T113-nested-exit-keeps-sibling", "nested-field", "assignment-rhs", next, result, ordinary, "E4,E5",
		resultFields+"struct Outer { h: Pair } fn f() { var p = Outer(h: Pair(a: None, b: Ok(1))); p.h.a = None; }", "RESULT.0001")
	// T113, I2, S11, T24: only selectable arms and operands decide divergence.
	add("T113-selected-arm-completes", "binding", "match", "never", plain, "shadowed", "I2,S11,S16,T24",
		"fn f() -> never { match () { () => {}, _ => { unreachable(); } } }", "FLOW.0001")
	add("T113-const-skips-never", "binding", "binary-left-to-right", "never", plain, "constant-pruned", "I2,S11,T24,T29",
		"const D: bool = false; fn stop() -> never { unreachable(); } fn f() -> never { _ = D && stop(); }", "FLOW.0001")
	add("T113-length-float-selects", "element", "const-length", next, plain, "constant-pruned", "T3,T29,E24,I19",
		"fn f(x: read [u8; if 2.0f64 > 1.0f64 { 1usize / 0usize } else { 1usize }]) -> usize { return len(x); }", "CONST.0003")
	// T115, S14, O19, O21: a non-copy loop variable is a shared loan of
	// the element in the traversed storage, so a view through it has the
	// caller's origin and stays live after the loop.
	const cells = "struct Cell { a: [u8; 1] } struct S { cells: [Cell; 2] } "
	add("T115-return-element-view-write", "write-parameter", "iteration", "return", view, ordinary, "S14,O19,O21",
		cells+"fn f(s: write S) -> View<Bytes> from s { for item in s.cells { return item.a[..]; } return s.cells[0].a[..]; }")
	add("T115-return-element-view-read", "nested-field", "iteration", "return", view, ordinary, "S14,O19",
		cells+"fn f(s: read S) -> View<Bytes> from s { for item in s.cells { if item.a[0usize] == 2u8 { return item.a[..]; } } return s.cells[0].a[..]; }")
	add("T115-return-binding-element-view", "binding", "iteration", "return", view, ordinary, "S14,O19",
		"struct Cell { a: [u8; 1] } fn f(s: read [Cell; 2]) -> View<Bytes> from s { for item in s { return item.a[..]; } return s[0usize].a[..]; }")
	add("T115-write-after-loop", "field", "iteration", "break", view, ordinary, "S14,O13,O21",
		"struct Row { a: [u8; 2], n: u8 } fn f() -> u8 { var r = Row(a: [1u8, 2u8], n: 0u8); for x in r.a { _ = x; break; } r.a[0usize] = 9u8; return r.a[0usize]; }")
	add("T115-element-view-outlives-loop", "element", "iteration", "break", view, ordinary, "S14,O21,Q4",
		cells+"fn f(s: write S) -> u8 { var v = s.cells[1usize].a[..]; for item in s.cells { v = item.a[..]; break; } s.cells[0usize].a[0usize] = 1u8; return v[0usize]; }", "LOAN.0001")
	add("T115-element-view-ends", "element", "iteration", "break", view, ordinary, "S14,O21",
		cells+"fn f(s: write S) -> u8 { var v = s.cells[1usize].a[..]; for item in s.cells { v = item.a[..]; break; } let n = v[0usize]; s.cells[0usize].a[0usize] = 1u8; return n; }")
	add("T115-non-copy-temporary", "fresh-temporary", "iteration", next, plain, ordinary, "S14,Y23",
		"struct Cell { a: [u8; 1] } fn mk() -> [Cell; 1] { return [Cell(a: [1u8])]; } fn f() -> u8 { var n = 0u8; for item in mk() { n = item.a[0usize]; } return n; }")
	rows[len(rows)-1].vote = "S14: may a non-copy array temporary be traversed (spilled for the loop) or is it unsupported in stage 0?"
	// T116, R09-3, G30, I19: a condition that constant evaluation
	// establishes selects as a literal does, in the ownership and loan
	// walkers too; the unselected part is still checked.
	const consts = "const D: bool = false; const T: bool = true; const N: u8 = 3u8; "
	for _, tc := range []struct{ name, src string }{
		{"if", "fn f() { let p = Pair(x: 1u8); if D { sink(move(p)); } see(p); }"},
		{"and", "fn f() -> u8 { let p = Pair(x: 1u8); _ = D && tk(move(p)); return p.x; }"},
		{"or", "fn f() -> u8 { let p = Pair(x: 1u8); _ = T || tk(move(p)); return p.x; }"},
		{"while", "fn f() { let p = Pair(x: 1u8); while D { sink(move(p)); } see(p); }"},
		{"computed", "fn f() { let p = Pair(x: 1u8); if N > 5u8 { sink(move(p)); } see(p); }"},
		{"bool-match", "fn f() { let p = Pair(x: 1u8); match D { true => { sink(move(p)); }, false => {} } see(p); }"},
	} {
		add("T116-named-"+tc.name+"-unselected", "binding", tc.name, next, flow, "constant-pruned", "G30,G10,I19,O4",
			uses+"fn tk(p: Pair) -> bool { _ = p.x; return true; } "+consts+tc.src)
	}
	for _, tc := range []struct{ name, src string }{
		{"if", "fn f() { let p = Pair(x: 1u8); if T { sink(move(p)); } see(p); }"},
		{"and", "fn f() -> u8 { let p = Pair(x: 1u8); _ = T && tk(move(p)); return p.x; }"},
		{"computed", "fn f() { let p = Pair(x: 1u8); if N < 5u8 { sink(move(p)); } see(p); }"},
	} {
		add("T116-named-"+tc.name+"-selected", "binding", tc.name, next, flow, "constant-pruned", "G30,I19,O4",
			uses+"fn tk(p: Pair) -> bool { _ = p.x; return true; } "+consts+tc.src, "OWN.0002")
	}
	add("T116-named-unselected-still-checked", "binding", "if", next, flow, "constant-pruned", "G30,G9,O4",
		uses+"const D: bool = false; fn f() { let p = Pair(x: 1u8); if D { sink(move(p)); see(p); } }", "OWN.0002")
	add("T116-named-unselected-loan", "element", "if", next, view, "constant-pruned", "G30,O21,I19",
		"const D: bool = false; fn f() -> u8 { var a = [1u8, 2u8]; if D { let v = a[..]; a[0usize] = 9u8; _ = v[0usize]; } return a[0usize]; }", "LOAN.0001")
	// T116, R09-6, Q4: the reborrow trigger is more specific than the
	// generic overlap, on every run (R07 p07).
	add("T116-split-reborrow-exit", "binding", "call", "return", "reborrow", ordinary, "O13,O15,Q4",
		"fn fill1(x: write Bytes) -> u8 { fill(write x, 1u8); return 1u8; } fn two(x: write Bytes, n: u8) { fill(write x, n); } fn f(xs: write Bytes, flag: bool) -> u8 { split_write(write xs, 1usize) as left, _ { two(write left, if flag { return fill1(write xs) } else { 1u8 }); } else {} return 0u8; }", "LOAN.0008")
	// T120, R07-delta r15/x3, K row drop, F2: drop takes any owned value;
	// one without cleanup ends with no release, and a pending Result in it
	// is still abandoned (E4).
	add("T120-drop-scalar", "binding", "call", next, plain, ordinary, "F2,K11,O8",
		"fn f(r: Result<u8,u8>) { match move(r) { Ok(_) => {}, Err(_) => {} } let p = 1u8; drop(move(p)); }")
	add("T120-drop-plain-struct", "binding", "call", next, flow, ordinary, "F2,K11,O4",
		"struct P { x: u8 } fn f() -> u8 { let p = P(x: 1u8); drop(move(p)); return 0u8; }")
	add("T120-drop-plain-struct-then-use", "binding", "call", next, flow, ordinary, "F2,K11,O4",
		"struct P { x: u8 } fn f() -> u8 { let p = P(x: 1u8); drop(move(p)); return p.x; }", "OWN.0002")
	add("T120-drop-pending-result", "binding", "call", next, result, ordinary, "F2,E4,K11",
		"fn mk() -> Result<u8, u8> { return Ok(1u8); } fn f() { let r = mk(); drop(move(r)); }", "RESULT.0001")
	// T122, Q33 (VOTE6 F3): one move invalidates both a reservation and a
	// live view's origin: LOAN.0007, whichever witness is earlier; a
	// reservation alone is still LOAN.0009.
	// The store into a field of the moved s is an independent OWN.0002
	// (Q2) in both rows.
	const moved = "struct S { x: u8, buf: [u8; 2] } fn take(s: S) -> u8 { return s.x; } "
	add("T122-reservation-and-view", "field", "assignment-rhs", next, "reservation", ordinary, "I3,I6,O21,Q33",
		moved+"fn f() -> u8 { var s = S(x: 1u8, buf: [1u8, 2u8]); let v = s.buf[..]; s.x = take(move(s)); return v[0usize]; }", "LOAN.0007", "OWN.0002")
	add("T122-reservation-only", "field", "assignment-rhs", next, "reservation", ordinary, "I3,I6,Q33",
		moved+"fn f() -> u8 { var s = S(x: 1u8, buf: [1u8, 2u8]); s.x = take(move(s)); return 0u8; }", "LOAN.0009", "OWN.0002")
	// T122, G31 (VOTE6 F1): normal completion is decided per declared
	// target with that target's pinned constants and layout.
	const stop = "fn stop() -> never { unreachable(); } "
	for _, tc := range []struct{ name, src string }{
		{"and-never", stop + "fn f() -> never { _ = (target::os == target::Os::Macos) && stop(); }"},
		{"if-return", "fn f() -> u8 { if target::os == target::Os::Macos { return 1u8; } }"},
		{"match-return", "fn f() -> u8 { match target::os { target::Os::Macos => { return 1u8; }, target::Os::Linux => {}, target::Os::Windows => {} } }"},
		{"if-else-return", "fn f() -> u8 { if target::os == target::Os::Linux { } else { return 1u8; } }"},
	} {
		add("T122-completion-"+tc.name+"-darwin", "binding", "if", "return", plain, "target-excluded", "G31,S11,G10", tc.src)
		add("T122-completion-"+tc.name+"-linux", "binding", "if", "return", plain, "target-excluded", "G31,S11,G10", tc.src, "FLOW.0001")
		rows[len(rows)-1].target = linuxTarget
	}
	add("T122-completion-layout", "binding", "if", "return", plain, "target-excluded", "G31,S11,G10,T17",
		"fn f() -> u8 { if sizeof(usize) == 8usize { return 1u8; } }")
	add("T122-completion-unknown", "binding", "if", "return", plain, ordinary, "G31,S11",
		"fn f(flag: bool) -> u8 { if (target::os == target::Os::Macos) && flag { return 1u8; } }", "FLOW.0001")
	// T124, H5, E4, E5: a joined Result is a fresh pending Result; any
	// position that transfers or discharges it accepts, and one that
	// abandons it is RESULT.0001.
	const joined = "fn worker() -> Result<u8, u8> { return Ok(4u8); } fn consume(r: Result<u8, u8>) -> u8 { return match move(r) { Ok(n) => n, Err(n) => n }; } "
	spawned := func(result, body, failed string) string {
		return joined + "fn f(t: read Threads) -> " + result + " { thread::spawn(t, worker()) as task { " + body + " } else (_) { " + failed + " } }"
	}
	for _, tc := range []struct {
		name, result, body, failed string
		codes                      []string
	}{
		{"let-match", "u8", "let r = thread::join(move(task)); return match move(r) { Ok(n) => n, Err(n) => n };", "return 0u8;", nil},
		{"argument", "u8", "return consume(thread::join(move(task)));", "return 0u8;", nil},
		{"let-return", "Result<u8, u8>", "let r = thread::join(move(task)); return move(r);", "return Err(0u8);", nil},
		{"let-propagate", "Result<u8, u8>", "let r = thread::join(move(task)); let n = move(r)?; return Ok(n);", "return Err(0u8);", nil},
		{"let-abandoned", "u8", "let r = thread::join(move(task)); return 0u8;", "return 0u8;", []string{"RESULT.0001"}},
		{"option-abandoned", "u8", "let o = Some(thread::join(move(task))); return 0u8;", "return 0u8;", []string{"RESULT.0001"}},
	} {
		add("T124-joined-"+tc.name, "binding", "join", "return", result, ordinary, "H3,H5,E4,E5", spawned(tc.result, tc.body, tc.failed), tc.codes...)
	}
	// T124, S14, O18, O21: an array temporary whose elements do not copy
	// is traversed in place; the loop variable is a loan of its element,
	// so a view through it may not outlive the temporary (LOAN.0007).
	const tempCells = "struct Cell { a: [u8; 2] } fn mk() -> [Cell; 2] { return [Cell(a: [1u8, 2u8]), Cell(a: [3u8, 4u8])]; } fn fail(x: u8) -> Result<u8, u8> { return Err(x); } "
	for _, tc := range []struct{ name, edge, src string }{
		{"sum", next, "fn f() -> u8 { var n = 0u8; for item in mk() { n += item.a[1usize]; } return n; }"},
		{"break", "break", "fn f() -> u8 { var n = 0u8; for item in mk() { n = item.a[0usize]; break; } return n; }"},
		{"continue", "continue", "fn f() -> u8 { var n = 0u8; for item in mk() { if item.a[0usize] == 1u8 { continue; } n = item.a[0usize]; } return n; }"},
		{"return", "return", "fn f() -> u8 { for item in mk() { if item.a[0usize] == 3u8 { return item.a[1usize]; } } return 0u8; }"},
		{"propagate", "propagate", "fn f() -> Result<u8, u8> { var n = 0u8; for item in mk() { n = fail(item.a[0usize])?; } return Ok(n); }"},
		{"view-inside", next, "fn f() -> u8 { var n = 0u8; for item in mk() { let v = item.a[..]; n += v[0usize]; } return n; }"},
	} {
		add("T124-temporary-iteration-"+tc.name, "fresh-temporary", "iteration", tc.edge, view, ordinary, "S14,O18,O21", tempCells+tc.src)
	}
	add("T124-temporary-iteration-view-escapes", "fresh-temporary", "iteration", "break", view, ordinary, "S14,O21",
		tempCells+"fn f() -> u8 { let other = [9u8, 9u8]; var v = other[..]; for item in mk() { v = item.a[..]; break; } return v[0usize]; }", "LOAN.0007")
	// T126, G30, I19, S16, Y24: a named or computed integer, char or
	// variant constant subject selects by value, as a literal does.
	const pc = "struct P { x: u8 } fn sink(p: P) { _ = p.x; } fn see(p: read P) { _ = p.x; } enum K { A, B } "
	for _, tc := range []struct{ name, consts, subject, pattern, other, rest, otherRest string }{
		{"int", "const N: u8 = 10; ", "N", "0xa", "0xb", "_", "_"},
		{"computed-int", "const N: u8 = 10; const M: u16 = convert<u16>(N) + 1u16; ", "M", "11", "10", "_", "_"},
		{"char", "const C: char = 'a'; ", "C", "'\\u{61}'", "'b'", "_", "_"},
		// S17: an enum match lists its variants, no wildcard.
		{"variant", "const V: K = K::B; ", "V", "K::B", "K::A", "K::A", "K::B"},
	} {
		src := func(pattern, rest string) string {
			return pc + tc.consts + "fn f() { let p = P(x: 1u8); match " + tc.subject + " { " + pattern + " => { sink(move(p)); }, " + rest + " => {} } see(p); }"
		}
		add("T126-named-"+tc.name+"-selected", "binding", "match", next, flow, "constant-pruned", "G30,I19,S16,Y24,O4", src(tc.pattern, tc.rest), "OWN.0002")
		add("T126-named-"+tc.name+"-unselected", "binding", "match", next, flow, "constant-pruned", "G30,I19,S16,Y24,O4", src(tc.other, tc.otherRest))
		add("T126-named-"+tc.name+"-completion", "binding", "match", "return", plain, "constant-pruned", "G30,G31,S11",
			pc+tc.consts+"fn f() -> u8 { match "+tc.subject+" { "+tc.pattern+" => { return 1u8; }, "+tc.rest+" => {} } }")
	}
	add("T126-named-int-buffers", "binding", "match", next, flow, "constant-pruned", "G30,I19,O4,O7",
		"fn consume(b: Buffer) { drop(move(b)); } const N: u8 = 10; fn f(b: Buffer, c: Buffer) -> usize { match N { 0xa => { consume(move(b)); }, _ => { consume(move(c)); } } return len(c.bytes); }")
	// T126, S11, I2, G30: a constant if statement completes only through
	// the branch its condition selects.
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"true", "fn f() -> u8 { if true { return 1u8; } }", nil},
		{"comparison", "fn f() -> u8 { if 1u8 < 2u8 { return 1u8; } }", nil},
		{"named", "const D: bool = true; fn f() -> u8 { if D { return 1u8; } }", nil},
		{"false-else", "fn f() -> u8 { if false {} else { return 1u8; } }", nil},
		{"false-then", "fn f() -> u8 { if false { return 1u8; } }", []string{"FLOW.0001"}},
		{"true-empty", "fn f() -> u8 { if true {} else { return 1u8; } }", []string{"FLOW.0001"}},
		{"unknown", "fn f(c: bool) -> u8 { if c { return 1u8; } }", []string{"FLOW.0001"}},
	} {
		add("T126-if-"+tc.name, "binding", "if", "return", plain, "constant-pruned", "S11,I2,G30", tc.src, tc.codes...)
	}
	// T128, S11, S13, S15, I2, G30, G31 (R10-3): a while loop whose
	// condition is established true completes normally only through a
	// break that targets it.
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"empty", "fn f() -> u8 { while true { } }", nil},
		{"return-inside", "fn f(flag: bool) -> u8 { while true { if flag { return 1u8; } } }", nil},
		{"named", "const T: bool = true; fn f(flag: bool) -> u8 { while T { if flag { return 1u8; } } }", nil},
		{"inner-break", "fn f(flag: bool) -> u8 { while true { while flag { break; } } }", nil},
		{"inner-for-break", "fn f() -> u8 { while true { for i in 0u8..3u8 { if i == 1u8 { break; } } } }", nil},
		{"break", "fn f() -> u8 { while true { break; } }", []string{"FLOW.0001"}},
		{"conditional-break", "fn f(flag: bool) -> u8 { while true { if flag { break; } } }", []string{"FLOW.0001"}},
		{"arm-break", "fn f(flag: bool) -> u8 { while true { let x = match flag { true => break, false => 1u8 }; _ = x; } }", []string{"FLOW.0001"}},
		{"unknown", "fn f(flag: bool) -> u8 { while flag { return 1u8; } }", []string{"FLOW.0001"}},
		{"false", "fn f() -> u8 { while false { return 1u8; } }", []string{"FLOW.0001"}},
	} {
		add("T128-while-"+tc.name, "binding", "while-body", "return", plain, "constant-pruned", "S11,S13,S15,I2,G30", tc.src, tc.codes...)
	}
	const targetLoop = "const M: bool = target::os == target::Os::Macos; fn f(flag: bool) -> u8 { while M { if flag { return 1u8; } } }"
	add("T128-while-target-darwin", "binding", "while-body", "return", plain, "target-excluded", "S11,G31", targetLoop)
	add("T128-while-target-linux", "binding", "while-body", "return", plain, "target-excluded", "S11,G31", targetLoop, "FLOW.0001")
	rows[len(rows)-1].target = linuxTarget
	// T128, G8, I19, V4 (R10-1): a target-dependent constant is evaluated
	// for each declared target; an invalid operation on that target is
	// CONST.0003 there, and a value lowering cannot keep is TOOL.0015.
	const overflow = "const W: u8 = if target::os == target::Os::Macos { 255u8 + 1u8 } else { 1u8 }; fn f() -> u8 { return W; }"
	add("T128-target-const-darwin", "binding", "const-init", next, plain, "target-excluded", "G8,I19",
		"const OSM: bool = target::os == target::Os::Macos; fn f() -> u8 { if OSM { return 1u8; } }")
	add("T128-target-const-overflow-darwin", "binding", "const-init", next, plain, "target-excluded", "G8,I19,Q5", overflow, "CONST.0003")
	add("T128-target-const-overflow-linux", "binding", "const-init", next, plain, "target-excluded", "G8,I19,Q5", overflow)
	rows[len(rows)-1].target = linuxTarget
	add("T128-target-const-float", "binding", "const-init", next, plain, "target-excluded", "G8,I19,V4",
		"const F: f64 = if target::os == target::Os::Macos { 1.0f64 } else { 2.0f64 }; fn f() -> f64 { return F; }", "TOOL.0015")
	// T129, S14, O22, O23, O34, E4, E5, E30: an iterated array temporary is
	// one owner of the for statement, released on every exit that leaves
	// the statement and not on continue; its elements are only lent, so a
	// pending Result in it is abandoned (a borrowed match discharges nothing).
	const bufs = "fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() }; } fn three(a: read Allocator) -> [Buffer; 3] { return [make(a), make(a), make(a)]; } fn fail(n: usize) -> Result<usize, usize> { return Err(n); } struct Pair { b: Buffer, n: u8 } fn pairs(a: read Allocator) -> [Pair; 2] { return [Pair(b: make(a), n: 1u8), Pair(b: make(a), n: 2u8)]; } "
	for _, tc := range []struct {
		name, edge, src string
		codes           []string
	}{
		{"fall-through", next, "fn f(a: read Allocator) -> usize { var n = 0usize; for b in three(a) { n += len(b.bytes); } return n; }", nil},
		{"break", "break", "fn f(a: read Allocator) -> usize { var n = 0usize; for b in three(a) { n += len(b.bytes); if n == 2usize { break; } } return n; }", nil},
		{"continue", "continue", "fn f(a: read Allocator) -> usize { var n = 0usize; for b in three(a) { if len(b.bytes) == 1usize { continue; } n += 1usize; } return n; }", nil},
		{"return", "return", "fn f(a: read Allocator) -> usize { for b in three(a) { if len(b.bytes) == 1usize { return 7usize; } } return 0usize; }", nil},
		{"propagate", "propagate", "fn f(a: read Allocator) -> Result<usize, usize> { var n = 0usize; for b in three(a) { n += fail(len(b.bytes))?; } return Ok(n); }", nil},
		{"struct-elements", next, "fn f(a: read Allocator) -> u8 { var n = 0u8; for p in pairs(a) { n += p.n; } return n; }", nil},
		{"move-item", next, "fn f(a: read Allocator) { for b in three(a) { drop(move(b)); } }", []string{"OWN.0008"}},
	} {
		add("T129-temporary-buffers-"+tc.name, "fresh-temporary", "iteration", tc.edge, "cleanup", ordinary, "S14,O22,O23,O34", bufs+tc.src, tc.codes...)
	}
	const results = "fn rs() -> [Result<u8, u8>; 2] { return [Ok(1u8), Err(2u8)]; } "
	add("T129-temporary-results-abandoned", "fresh-temporary", "iteration", next, result, ordinary, "S14,E4,E5",
		results+"fn f() -> u8 { var n = 0u8; for r in rs() { n += 1u8; } return n; }", "RESULT.0001")
	add("T129-temporary-results-borrowed-match", "fresh-temporary", "iteration", next, result, ordinary, "S14,E4,E30",
		results+"fn f() -> u8 { var n = 0u8; for r in rs() { match r { Ok(x) => { n += x; }, Err(_) => {} } } return n; }", "RESULT.0001")
	// T129, O15, O20, O21: views stored through a split half are the
	// backing array's elements; their origins stay checked after the split
	// and when read back through a half.
	const split = "fn f(flag: bool) -> u8 { let keep = [1u8]; var tmp = [2u8]; var vs = [keep[..], keep[..]]; _ = flag; $body }"
	for _, tc := range []struct {
		name, body string
		codes      []string
	}{
		{"store-sound", "split_write(write vs[..], 1usize) as l, r { l[0usize] = keep[..]; r[0usize] = tmp[..]; } else {} return vs[0usize][0usize] + vs[1usize][0usize];", nil},
		{"read-back-sound", "split_write(write vs[..], 1usize) as l, r { l[0usize] = tmp[..]; let w = l[0usize]; _ = len(r); return w[0usize]; } else {} return 0u8;", nil},
		{"dangling-after", "if flag { let short = [3u8]; split_write(write vs[..], 1usize) as l, r { l[0usize] = short[..]; _ = len(r); } else {} } return vs[0usize][0usize];", []string{"LOAN.0007"}},
		{"dangling-inside", "split_write(write vs[..], 1usize) as l, r { if flag { let short = [3u8]; l[0usize] = short[..]; } _ = len(r); return l[0usize][0usize]; } else {} return 0u8;", []string{"LOAN.0007"}},
		{"conflict-after", "split_write(write vs[..], 1usize) as l, r { l[0usize] = tmp[..]; _ = len(r); } else {} tmp[0usize] = 3u8; return vs[0usize][0usize];", []string{"LOAN.0001"}},
		{"conflict-inside", "split_write(write vs[..], 1usize) as l, r { l[0usize] = tmp[..]; tmp[0usize] = 3u8; _ = len(r); return l[0usize][0usize]; } else {} return 0u8;", []string{"LOAN.0001"}},
	} {
		add("T129-split-views-"+tc.name, "element", "split", next, view, ordinary, "O15,O20,O21", strings.Replace(split, "$body", tc.body, 1), tc.codes...)
	}
	// T130, S38 (VOTE7): an assignment whose destination has slice type,
	// Bytes included, is TYPE.0028 at the destination; element writes,
	// whole-array assignment and fill stay valid.
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"whole-array-view", "fn f() -> u8 { var a = [1u8, 2u8]; a[..] = [3u8, 4u8]; return a[0usize]; }", []string{"TYPE.0028"}},
		{"whole-array-view-compound", "fn f(t: read Bytes) -> u8 { var a = [1u8, 2u8]; a[..] += t; return a[0usize]; }", []string{"TYPE.0028"}},
		{"write-parameter", "fn f(s: write Bytes, t: read Bytes) { s = t; }", []string{"TYPE.0028"}},
		{"write-parameter-compound", "fn f(s: write Bytes, t: read Bytes) { s += t; }", []string{"TYPE.0028"}},
		{"buffer-bytes", "fn f(b: write Buffer, t: read Bytes) { b.bytes = t; }", []string{"TYPE.0028"}},
		{"fill", "fn f() -> u8 { var a = [1u8, 2u8]; fill(write a[..], 7u8); return a[0usize]; }", nil},
		{"element", "fn f() -> u8 { var a = [1u8, 2u8]; a[0usize] = 3u8; return a[0usize]; }", nil},
		{"whole-array", "fn f() -> u8 { var a = [1u8, 2u8]; a = [3u8, 4u8]; return a[0usize]; }", nil},
	} {
		add("T130-slice-destination-"+tc.name, "element", "assignment-rhs", next, plain, ordinary, "S38,T10,Y23", tc.src, tc.codes...)
	}
	// T132, R11-1, O15, O20, O21: a view stored through a split half into a
	// nested element or field is the split array's element at any depth.
	const nested = "struct Holder { v: View<Bytes> } fn f(flag: bool) -> u8 { let keep = [1u8]; var tmp = [2u8]; var vv = [[keep[..], keep[..]], [keep[..], keep[..]]]; var hs = [Holder(v: keep[..]), Holder(v: keep[..])]; _ = flag; _ = hs; $body }"
	for _, tc := range []struct {
		name, carrier, body string
		codes               []string
	}{
		{"s14-left-dangling", "nested-element", "if flag { let short = [3u8]; split_write(write vv[..], 1usize) as l, r { l[0usize][1usize] = short[..]; _ = len(r); } else {} } return vv[0usize][1usize][0usize];", []string{"LOAN.0007"}},
		{"s14r-right-dangling", "nested-element", "if flag { let short = [3u8]; split_write(write vv[..], 1usize) as l, r { r[0usize][0usize] = short[..]; _ = len(l); } else {} } return vv[1usize][0usize][0usize];", []string{"LOAN.0007"}},
		{"s14w-write-after", "nested-element", "split_write(write vv[..], 1usize) as l, r { l[0usize][1usize] = tmp[..]; _ = len(r); } else {} tmp[0usize] = 9u8; return vv[0usize][1usize][0usize];", []string{"LOAN.0001"}},
		{"s20-write-inside", "nested-element", "split_write(write vv[..], 1usize) as l, r { l[0usize][1usize] = tmp[..]; let w = l[0usize][1usize]; tmp[0usize] = 9u8; _ = len(r); return w[0usize]; } else {} return 0u8;", []string{"LOAN.0001"}},
		{"nested-sound", "nested-element", "split_write(write vv[..], 1usize) as l, r { l[0usize][1usize] = tmp[..]; r[0usize][0usize] = keep[..]; } else {} return vv[0usize][1usize][0usize] + vv[1usize][0usize][0usize];", nil},
		{"field-dangling", "nested-field", "if flag { let short = [3u8]; split_write(write hs[..], 1usize) as l, r { l[0usize].v = short[..]; _ = len(r); } else {} } return hs[0usize].v[0usize];", []string{"LOAN.0007"}},
		{"field-write-after", "nested-field", "split_write(write hs[..], 1usize) as l, r { r[0usize].v = tmp[..]; _ = len(l); } else {} tmp[0usize] = 9u8; return hs[1usize].v[0usize];", []string{"LOAN.0001"}},
		{"d14-control", "nested-element", "if flag { let short = [3u8]; vv[0usize][1usize] = short[..]; } return vv[0usize][1usize][0usize];", []string{"LOAN.0007"}},
		{"s18-control", "nested-element", "if flag { let short = [3u8]; split_write(write vv[..], 1usize) as l, r { l[0usize] = [short[..], keep[..]]; _ = len(r); } else {} } return vv[0usize][0usize][0usize];", []string{"LOAN.0007"}},
		{"s19-control", "nested-element", "split_write(write vv[..], 1usize) as l, r { l[0usize] = [tmp[..], keep[..]]; _ = len(r); } else {} tmp[0usize] = 9u8; return vv[0usize][0usize][0usize];", []string{"LOAN.0001"}},
	} {
		add("T132-split-"+tc.name, tc.carrier, "split", next, view, ordinary, "O15,O20,O21", strings.Replace(nested, "$body", tc.body, 1), tc.codes...)
	}
	// T132, B-1: every other element store of a view, at depth.
	add("T132-fill-views-dangling", "element", "call", next, view, ordinary, "O20,O21,K9",
		"fn f(flag: bool) -> u8 { let keep = [1u8]; var vs = [keep[..], keep[..]]; if flag { let short = [3u8]; fill(write vs[..], short[..]); } return vs[0usize][0usize]; }", "LOAN.0007")
	add("T132-nested-field-element-dangling", "nested-field", "assignment-rhs", next, view, ordinary, "O20,O21",
		"struct Holder { v: [View<Bytes>; 2] } fn f(flag: bool) -> u8 { let keep = [1u8]; var h = Holder(v: [keep[..], keep[..]]); if flag { let short = [3u8]; h.v[1usize] = short[..]; } return h.v[1usize][0usize]; }", "LOAN.0007")
	for _, tc := range []struct {
		name, carrier, src string
		codes              []string
	}{
		{"fill-field-dangling", "nested-field", "struct Holder { v: [View<Bytes>; 2] } fn f(flag: bool) -> u8 { let keep = [1u8]; var h = Holder(v: [keep[..], keep[..]]); if flag { let short = [3u8]; fill(write h.v[..], short[..]); } return h.v[0usize][0usize]; }", []string{"LOAN.0007"}},
		{"fill-write-after", "element", "fn f() -> u8 { let keep = [1u8]; var tmp = [2u8]; var vs = [keep[..], keep[..]]; fill(write vs[..], tmp[..]); tmp[0usize] = 9u8; return vs[1usize][0usize]; }", []string{"LOAN.0001"}},
		{"fill-sound", "element", "fn f() -> u8 { let keep = [1u8]; let other = [2u8]; var vs = [keep[..], keep[..]]; fill(write vs[..], other[..]); return vs[1usize][0usize]; }", nil},
		{"split-field-element-dangling", "nested-field", "struct Row { arr: [View<Bytes>; 2] } fn f(flag: bool) -> u8 { let keep = [1u8]; var rows = [Row(arr: [keep[..], keep[..]]), Row(arr: [keep[..], keep[..]])]; if flag { let short = [3u8]; split_write(write rows[..], 1usize) as l, r { l[0usize].arr[1usize] = short[..]; _ = len(r); } else {} } return rows[0usize].arr[1usize][0usize]; }", []string{"LOAN.0007"}},
	} {
		add("T132-"+tc.name, tc.carrier, "store", next, view, ordinary, "O15,O20,O21,K9", tc.src, tc.codes...)
	}
	// T135, O37, E4, S14: a copy or a place projected out of a temporary
	// that needs cleanup is read in place, and the whole temporary ends
	// with its full expression (released once on every path); iteration
	// over such a projection holds it through loop exit.
	const tempS = "fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() }; } struct S { b: Buffer, n: u8, arr: [Buffer; 2] } fn mk(a: read Allocator) -> S { return S(b: make(a), n: 1u8, arr: [make(a), make(a)]); } fn fail(n: usize) -> Result<usize, usize> { return Err(n); } "
	for _, tc := range []struct {
		name, edge, src string
		codes           []string
	}{
		{"let", next, "fn f(a: read Allocator) -> u8 { let x = mk(a).n; return x; }", nil},
		{"argument", next, "fn g(n: u8) -> u8 { return n; } fn f(a: read Allocator) -> u8 { return g(mk(a).n) + 1u8; }", nil},
		{"return", "return", "fn f(a: read Allocator) -> u8 { return mk(a).n; }", nil},
		{"assign", next, "fn f(a: read Allocator) -> u8 { var x = 0u8; x = mk(a).n; return x; }", nil},
		{"condition", next, "fn f(a: read Allocator) -> u8 { if mk(a).n == 1u8 { return 1u8; } return 0u8; }", nil},
		{"while", next, "fn f(a: read Allocator) -> u8 { var i = 0u8; while mk(a).n > i { i += 1u8; } return i; }", nil},
		{"match", next, "fn f(a: read Allocator) -> u8 { match mk(a).n { 1 => { return 1u8; }, _ => {} } return 0u8; }", nil},
		{"view-len", next, "fn f(a: read Allocator) -> usize { return len(mk(a).b.bytes); }", nil},
		{"element-len", next, "fn f(a: read Allocator) -> usize { return len(mk(a).arr[1usize].bytes); }", nil},
		{"two-temporaries", next, "fn f(a: read Allocator) -> u8 { return mk(a).n + mk(a).n; }", nil},
		{"later-exit", "return", "fn f(a: read Allocator, flag: bool) -> u8 { let x = mk(a).n + (if flag { return 9u8 } else { 1u8 }); return x; }", nil},
		{"iteration", next, "fn f(a: read Allocator) -> usize { var n = 0usize; for b in mk(a).arr { n += len(b.bytes); } return n; }", nil},
		{"iteration-break", "break", "fn f(a: read Allocator) -> usize { var n = 0usize; for b in mk(a).arr { n += len(b.bytes); break; } return n; }", nil},
		{"iteration-propagate", "propagate", "fn f(a: read Allocator) -> Result<usize, usize> { var n = 0usize; for b in mk(a).arr { n += fail(len(b.bytes))?; } return Ok(n); }", nil},
		{"move-out", next, "fn f(a: read Allocator) -> usize { let b = mk(a).b; return len(b.bytes); }", []string{"OWN.0004"}},
	} {
		add("T135-temporary-projection-"+tc.name, "projected-temporary", "projection", tc.edge, "cleanup", ordinary, "O37,E4,O22,S14", tempS+tc.src, tc.codes...)
	}
	// T136, E31 (VOTE8 J2): a possibly present owned Result is pending for
	// E4 and E5: discarding, overwriting or abandoning it on a normal exit,
	// the error exit of another ? included, is RESULT.0001 unless it is
	// discharged or transferred.
	const maybe = "fn maybe(flag: bool) -> Option<Result<u8, u8>> { if flag { return Some(Ok(1u8)); } return None; } "
	const handle = "match move(x) { Some(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } }, None => {} }"
	for _, tc := range []struct {
		name, edge, src string
		codes           []string
	}{
		{"discard", next, "fn f(flag: bool) { _ = maybe(flag); }", []string{"RESULT.0001"}},
		{"scope-exit", next, "fn f(flag: bool) { let x = maybe(flag); }", []string{"RESULT.0001"}},
		{"held-across-propagate", "propagate", "fn f(flag: bool, step: Result<u8, u8>) -> Result<u8, u8> { let x = maybe(flag); let n = move(step)?; " + handle + " return Ok(n); }", []string{"RESULT.0001"}},
		{"overwrite", next, "fn f(flag: bool) { var x = maybe(flag); x = None; " + handle + " }", []string{"RESULT.0001"}},
		{"explicit-none", next, "fn f() { let x: Option<Result<u8, u8>> = None; _ = x; }", nil},
		{"handled", next, "fn f(flag: bool) { let x = maybe(flag); " + handle + " }", nil},
		{"transferred", "return", "fn f(flag: bool) -> Option<Result<u8, u8>> { let x = maybe(flag); return move(x); }", nil},
	} {
		add("T136-possible-result-"+tc.name, "binding", "possible-result", tc.edge, result, ordinary, "E31,E4,E5", maybe+tc.src, tc.codes...)
	}
	// T137, R12-1, F1, O36: matching a projection of a fresh temporary owns
	// the subject, so binding a non-copy payload moves a component out of
	// the temporary (OWN.0004); copy payloads and wildcards are reads.
	const tempT = "fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() }; } fn first(b: read Buffer) -> u8 { return b.bytes[0usize]; } struct T { b: Buffer, o: Option<Buffer>, n: u8, r: Result<u8, u8> } fn mt(a: read Allocator) -> T { return T(b: make(a), o: Some(make(a)), n: 3u8, r: Ok(1u8)); } struct U { b: Buffer, n: u8 } fn mu(a: read Allocator) -> U { return U(b: make(a), n: 3u8); } struct V { o: Option<Buffer>, n: u8 } fn mv(a: read Allocator) -> V { return V(o: Some(make(a)), n: 3u8); } "
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"match-stmt-payload", "fn f(a: read Allocator) -> u8 { match mv(a).o { Some(b) => { return first(b); }, None => {} } return 0u8; }", []string{"OWN.0004"}},
		{"match-expr-payload", "fn f(a: read Allocator) -> u8 { return match mv(a).o { Some(b) => first(b), None => 0u8 }; }", []string{"OWN.0004"}},
		{"match-stmt-copy", "fn f(a: read Allocator) -> u8 { match mu(a).n { 3 => { return 1u8; }, _ => {} } return 0u8; }", nil},
		{"match-stmt-wildcard", "fn f(a: read Allocator) -> u8 { match mv(a).o { Some(_) => { return 1u8; }, None => {} } return 0u8; }", nil},
		// T137, R12-2, O22, E4: a range bound and a split index end their
		// full expression before the loop or the split body.
		{"range-start", "fn f(a: read Allocator) -> u8 { var k = 0u8; for i in mu(a).n..5u8 { k += i; } return k; }", nil},
		{"range-end", "fn f(a: read Allocator) -> u8 { var k = 0u8; for i in 0u8..mu(a).n { k += i; } return k; }", nil},
		{"split-index", "fn f(a: read Allocator) -> u8 { var g = [1u8, 2u8, 3u8]; split_write(write g[..], convert<usize>(mu(a).n) - 2usize) as l, r { l[0usize] = 9u8; _ = len(r); } else {} return g[0usize]; }", nil},
		{"range-result", "fn f(a: read Allocator) { for i in 0u8..mt(a).n { _ = i; } }", []string{"RESULT.0001"}},
		{"range-start-result", "fn f(a: read Allocator) { for i in mt(a).n..3u8 { _ = i; } }", []string{"RESULT.0001"}},
		// H2, O37: a spawn argument is evaluated after the reservation, on
		// one path only; reading a temporary in place there is fenced.
		{"spawn-argument", "fn work(n: u8) { _ = n; } fn f(t: read Threads, a: read Allocator) { thread::spawn(t, work(mu(a).n)) as _ {} else (_) {} }", nil}, // lead (T153): H2, O37 accept,
		{"spawn-argument-plain", "fn work(n: u8) { _ = n; } fn f(t: read Threads) { thread::spawn(t, work(1u8)) as _ {} else (_) {} }", nil},
		{"split-index-result", "fn f(a: read Allocator) { var g = [1u8, 2u8, 3u8, 4u8]; split_write(write g[..], convert<usize>(mt(a).n)) as l, r { _ = len(l); _ = len(r); } else {} }", []string{"RESULT.0001"}},
	} {
		add("T137-projected-temporary-"+tc.name, "projected-temporary", "projection", next, "cleanup", ordinary, "F1,O36,O22,O37,E4", tempT+tc.src, tc.codes...)
	}
	// T139, H9, H14, K17: an AtomicU32 is shared by read loans, also with
	// scoped workers; its storage is never lent writably or replaced while
	// it lives (THREAD.0008), and it moves only when no loan is live.
	const bump = "fn bump(c: read AtomicU32) { _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Relaxed); } "
	for _, tc := range []struct {
		name, carrier, operand, edge, live, src string
		codes                                   []string
	}{
		{"shared-loans", "binding", "argument", next, view, bump + "fn f() -> u32 { let c = atomic_u32(0u32); bump(c); bump(c); return atomic_load(c, AtomicOrdering::SeqCst); }", nil},
		{"worker-read-loan", "binding", "spawn", next, view, bump + "fn f(t: read Threads) -> u32 { let c = atomic_u32(0u32); thread::spawn(t, bump(c)) as task { bump(c); thread::join(move(task)); } else (_) {} return atomic_load(c, AtomicOrdering::SeqCst); }", nil},
		{"two-workers", "binding", "spawn", next, view, bump + "fn f(t: read Threads) -> u32 { let c = atomic_u32(0u32); thread::spawn(t, bump(c)) as a { thread::spawn(t, bump(c)) as b { thread::join(move(b)); } else (_) {} thread::join(move(a)); } else (_) {} return atomic_load(c, AtomicOrdering::SeqCst); }", nil},
		{"worker-transfer", "binding", "spawn", next, flow, "fn own(c: AtomicU32) -> u32 { return atomic_load(c, AtomicOrdering::Relaxed); } fn f(t: read Threads) -> u32 { let c = atomic_u32(5u32); thread::spawn(t, own(move(c))) as task { return thread::join(move(task)); } else (_) { return 0u32; } }", nil},
		{"worker-result", "binding", "spawn", "return", flow, "fn mk() -> AtomicU32 { return atomic_u32(5u32); } fn f(t: read Threads) -> u32 { thread::spawn(t, mk()) as task { let c = thread::join(move(task)); return atomic_load(c, AtomicOrdering::Relaxed); } else (_) { return 0u32; } }", nil},
		{"move-while-lent", "binding", "spawn", next, view, bump + "fn sink(c: AtomicU32) { _ = c; } fn f(t: read Threads) { let c = atomic_u32(0u32); thread::spawn(t, bump(c)) as task { sink(move(c)); thread::join(move(task)); } else (_) {} }", []string{"LOAN.0010"}},
		{"use-after-move", "binding", "argument", next, flow, bump + "fn sink(c: AtomicU32) { _ = c; } fn f() { let c = atomic_u32(0u32); sink(move(c)); bump(c); }", []string{"OWN.0002"}},
		{"implicit-copy", "binding", "argument", next, flow, "fn sink(c: AtomicU32) { _ = c; } fn f() { let c = atomic_u32(0u32); sink(c); }", []string{"OWN.0001"}},
		{"assign-while-lent", "binding", "assignment-target", next, view, bump + "fn f(t: read Threads) { var c = atomic_u32(0u32); thread::spawn(t, bump(c)) as task { c = atomic_u32(1u32); thread::join(move(task)); } else (_) {} }", []string{"THREAD.0008", "LOAN.0010"}},
		{"write-loan-to-worker", "binding", "spawn", next, view, "fn w(c: write AtomicU32) { _ = c; } fn f(t: read Threads) { var c = atomic_u32(0u32); thread::spawn(t, w(write c)) as task { thread::join(move(task)); } else (_) {} }", []string{"THREAD.0008"}},
		{"field-cell-shared", "field", "argument", next, view, bump + "struct S { c: AtomicU32, n: u8 } fn f(t: read Threads) -> u32 { let s = S(c: atomic_u32(0u32), n: 1u8); thread::spawn(t, bump(s.c)) as task { bump(s.c); thread::join(move(task)); } else (_) {} return atomic_load(s.c, AtomicOrdering::SeqCst); }", nil},
		{"borrowed-match-payload", "binding", "match", next, view, "fn f() -> u32 { let o = Some(atomic_u32(5u32)); match o { Some(c) => { return atomic_load(c, AtomicOrdering::Relaxed); }, None => { return 0u32; } } }", nil}, // lead (T153): F1, K17 accept,
		{"owned-match-payload", "binding", "match", next, flow, "fn f() -> u32 { match Some(atomic_u32(5u32)) { Some(c) => { return atomic_load(c, AtomicOrdering::Relaxed); }, None => { return 0u32; } } }", nil},
		{"element-cell-shared", "element", "argument", next, view, bump + "fn f(t: read Threads) -> u32 { let cs = [atomic_u32(0u32), atomic_u32(0u32)]; thread::spawn(t, bump(cs[1usize])) as task { bump(cs[0usize]); thread::join(move(task)); } else (_) {} return atomic_load(cs[1usize], AtomicOrdering::SeqCst); }", nil},
	} {
		add("T139-atomic-"+tc.name, tc.carrier, tc.operand, tc.edge, tc.live, ordinary, "H9,H13,H14,H16,K17", tc.src, tc.codes...)
	}
	// T142 (T133 #10), O15, O20, O21: a split half of an array holding
	// views carries the split array on its references, so views stored
	// through it, read through it or returned from it stay tracked when
	// the half leaves element access.
	const halves = "fn first(s: read Slice<View<Bytes>>) -> View<Bytes> from s { return s[0usize]; } fn total(s: read Slice<View<Bytes>>) -> u8 { var t = 0u8; for v in s { t += v[0usize]; } return t; } fn f(flag: bool) -> u8 { let keep = [1u8]; var vs = [keep[..], keep[..], keep[..]]; $body }"
	for _, tc := range []struct {
		name, carrier, src string
		codes              []string
	}{
		{"fill-dangling", "half", "if flag { let short = [3u8]; split_write(write vs[..], 1usize) as l, r { fill(write l, short[..]); _ = len(r); } else {} } return vs[0usize][0usize];", []string{"LOAN.0007"}},
		{"fill-sound", "half", "let other = [2u8]; split_write(write vs[..], 1usize) as l, r { fill(write r, other[..]); _ = len(l); } else {} return vs[2usize][0usize];", nil},
		{"fill-write-after", "half", "var tmp = [2u8]; split_write(write vs[..], 1usize) as l, r { fill(write r, tmp[..]); _ = len(l); } else {} tmp[0usize] = 9u8; return vs[2usize][0usize];", []string{"LOAN.0001"}},
		{"nested-split-dangling", "half", "if flag { let short = [3u8]; split_write(write vs[..], 2usize) as l, r { split_write(write l, 1usize) as a, b { b[0usize] = short[..]; _ = len(a); } else {} _ = len(r); } else {} } return vs[1usize][0usize];", []string{"LOAN.0007"}},
		{"nested-split-sound", "half", "let other = [2u8]; split_write(write vs[..], 2usize) as l, r { split_write(write l, 1usize) as a, b { b[0usize] = other[..]; _ = len(a); } else {} _ = len(r); } else {} return vs[1usize][0usize];", nil},
		{"half-iterated", "half iterated", "var t = 0u8; split_write(write vs[..], 1usize) as l, r { for v in r { t += v[0usize]; } _ = len(l); } else {} return t;", nil},
		{"half-iterated-after-store", "half iterated", "var t = 0u8; if flag { let short = [3u8]; split_write(write vs[..], 1usize) as l, r { r[0usize] = short[..]; for v in r { t += v[0usize]; } _ = len(l); } else {} } return t + vs[1usize][0usize];", []string{"LOAN.0007"}},
		{"half-passed", "half passed", "var t = 0u8; split_write(write vs[..], 1usize) as l, r { t = total(r) + total(l); } else {} return t;", nil},
		{"half-returned-view-dangling", "half passed", "var keepv = keep[..]; if flag { let short = [3u8]; split_write(write vs[..], 1usize) as l, r { r[0usize] = short[..]; keepv = first(r); _ = len(l); } else {} } return keepv[0usize];", []string{"LOAN.0007"}},
		{"array-returned-view-dangling", "element", "var keepv = keep[..]; if flag { let short = [3u8]; vs[0usize] = short[..]; keepv = first(vs[..]); } return keepv[0usize];", []string{"LOAN.0007"}},
		{"half-rebound", "half", "split_write(write vs[..], 1usize) as l, r { let m = r; _ = len(m); _ = len(l); } else {} return vs[0usize][0usize];", []string{"OWN.0008"}}, // lead (T153): O5, O8,
		{"half-returned-view-sound", "half passed", "var keepv = keep[..]; let other = [2u8]; split_write(write vs[..], 1usize) as l, r { r[0usize] = other[..]; keepv = first(r); _ = len(l); } else {} return keepv[0usize];", nil},
	} {
		add("T142-split-"+tc.name, tc.carrier, "split", next, view, ordinary, "O15,O19,O20,O21,K9", strings.Replace(halves, "$body", tc.src, 1), tc.codes...)
	}
	// T142 (T133 #11), O36, F1, O37, E4: a conditional whose arms are a
	// place on one path and an owned value on another, read where it ends
	// (a read argument at call return, a discard), releases the owned
	// value only on the path that made it. Other read contexts keep the
	// stage-0 fence.
	const mixed = "fn make(a: read Allocator) -> Buffer { return match alloc_bytes(a, 1usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() }; } fn first(b: read Buffer) -> u8 { return b.bytes[0usize]; } fn two(b: read Buffer, n: u8) -> u8 { return b.bytes[0usize] + n; } struct S { b: Buffer, n: u8 } fn mks(a: read Allocator) -> S { return S(b: make(a), n: 2u8); } fn worker(b: read Buffer) { _ = b; } "
	for _, tc := range []struct {
		name, operand, edge, src string
		codes                    []string
	}{
		{"read-arg-if", "argument", next, "fn f(a: read Allocator, flag: bool) -> u8 { let p = make(a); return first(if flag { p } else { make(a) }); }", nil},
		{"read-arg-owned-first", "argument", next, "fn f(a: read Allocator, flag: bool) -> u8 { let p = make(a); return first(if flag { make(a) } else { p }); }", nil},
		{"read-arg-match", "argument", next, "fn f(a: read Allocator, k: u8) -> u8 { let p = make(a); let q = make(a); return first(match k { 0 => p, 1 => make(a), _ => q }); }", nil},
		{"read-arg-nested", "argument", next, "fn f(a: read Allocator, x: bool, y: bool) -> u8 { let p = make(a); let q = make(a); return first(if x { p } else if y { make(a) } else { q }); }", nil},
		{"read-arg-len", "argument", next, "fn f(a: read Allocator, flag: bool) -> usize { let p = make(a); return len(if flag { p } else { make(a) }); }", nil},
		{"read-arg-later-exit", "argument", "return", "fn f(a: read Allocator, flag: bool, out: bool) -> u8 { let p = make(a); return two(if flag { p } else { make(a) }, if out { return 9u8 } else { 1u8 }); }", nil},
		{"discard", "discard", next, "fn f(a: read Allocator, flag: bool) { let p = make(a); _ = if flag { p } else { make(a) }; }", nil},
		{"place-used-after", "argument", next, "fn f(a: read Allocator, flag: bool) -> u8 { let p = make(a); let n = first(if flag { p } else { make(a) }); return n + first(p); }", nil},
		{"owned-pending-result", "argument", next, "struct H { b: Buffer, r: Result<u8, u8> } fn mkh(a: read Allocator) -> H { return H(b: make(a), r: Ok(1u8)); } fn hb(h: read H) -> u8 { return h.b.bytes[0usize]; } fn f(a: read Allocator, flag: bool, h: read H) -> u8 { return hb(if flag { h } else { mkh(a) }); }", []string{"RESULT.0001"}},
		{"match-subject-fenced", "match", next, "fn mko(a: read Allocator) -> Option<Buffer> { return Some(make(a)); } fn f(a: read Allocator, flag: bool) -> u8 { let o = mko(a); return match (if flag { o } else { mko(a) }) { Some(b) => first(b), None => 0u8 }; }", nil}, // lead (T153): O36, F1, O37 accept,
		{"projection-fenced", "projection", next, "fn f(a: read Allocator, flag: bool) -> u8 { let s = mks(a); return (if flag { s } else { mks(a) }).n; }", nil},                                                                                                              // lead (T153): O36, F1, O37 accept,
		{"iteration-fenced", "iteration", next, "fn f(a: read Allocator, flag: bool) -> u8 { let arr = [make(a), make(a)]; var t = 0u8; for b in (if flag { arr } else { [make(a), make(a)] }) { t += first(b); } return t; }", nil},                                           // lead (T153): O36, F1, O37 accept,
		{"spawn-fenced", "spawn", next, "fn f(t: read Threads, a: read Allocator, flag: bool) { let p = make(a); thread::spawn(t, worker(if flag { p } else { make(a) })) as task { thread::join(move(task)); } else (_) {} }", []string{"THREAD.0006"}},                       // lead (T153): H9,
	} {
		add("T142-mixed-arm-"+tc.name, "arm place/owned", tc.operand, tc.edge, "cleanup", ordinary, "O36,F1,O37,E4", mixed+tc.src, tc.codes...)
	}
	// T143 (T133 #12), T25, Y10, O19, A12, C4: an indirect call through a
	// value that carries a contract lends its arguments as a direct call
	// does, and a never result ends the path.
	const fv = "@noalloc fn head(x: read [u8; 1]) -> View<Bytes> from x { return x[..]; } @unsafe_call(\"x is nonempty\") fn first(x: read [u8; 1]) -> View<Bytes> from x { return x[..]; } fn stop() -> never { unreachable(); } "
	for _, tc := range []struct {
		name, edge, src string
		codes           []string
	}{
		{"noalloc-view-write-after", next, "fn f() -> u8 { var a = [1u8]; let cb: @noalloc fn(s: read [u8; 1]) -> View<Bytes> from s = head; let v = cb(a); a[0usize] = 2u8; return v[0usize]; }", []string{"LOAN.0001"}},
		{"noalloc-view-sound", next, "fn f() -> u8 { let a = [1u8]; let cb: @noalloc fn(s: read [u8; 1]) -> View<Bytes> from s = head; let v = cb(a); return v[0usize]; }", nil},
		{"obligation-view-dangling", next, "@trusted(\"x is nonempty\") fn f(flag: bool) -> u8 { let keep = [1u8]; var v = keep[..]; let cb = first; if flag { let short = [2u8]; v = cb(short); } return v[0usize]; }", []string{"LOAN.0007"}},
		{"obligation-view-sound", next, "@trusted(\"x is nonempty\") fn f() -> u8 { let keep = [1u8]; let cb = first; let v = cb(keep); return v[0usize]; }", nil},
		{"never-call-moves", "never", "fn sink(b: [u8; 1]) { _ = b; } fn f(flag: bool, cb: fn() -> never) -> u8 { let a = [1u8]; if flag { sink(move(a)); cb(); } return a[0usize]; }", nil},
		{"never-value-ends-path", "never", "fn f(flag: bool) -> u8 { let cb = stop; if flag { cb(); } return 1u8; }", nil},
		{"value-moved-into-call", next, "fn g(x: u8) -> u8 { return x; } fn apply(cb: fn(u8) -> u8, x: u8) -> u8 { return cb(x); } fn f() -> u8 { let cb = g; return apply(cb, 1u8) + cb(2u8); }", nil},
	} {
		add("T143-function-value-"+tc.name, "function value", "indirect-call", tc.edge, view, ordinary, "T25,Y10,O19,A12,C4", fv+tc.src, tc.codes...)
	}
	// T145 (R13 1, 2), O36, O19, K17: a conditional of places lends the
	// selected place; the view or cell loan it yields covers both arms.
	const cp = "fn id(a: read [u8; 4]) -> View<Bytes> from a { return a[..]; } fn bump(c: read AtomicU32) { _ = atomic_fetch_add(c, 1u32, AtomicOrdering::Relaxed); } "
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"view-sound", "fn f(k: bool) -> u8 { let x = [1u8, 2u8, 3u8, 4u8]; let y = [5u8, 6u8, 7u8, 8u8]; let v = id(if k { x } else { y }); return v[0usize]; }", nil},
		{"view-write-after", "fn f(k: bool) -> u8 { var x = [1u8, 2u8, 3u8, 4u8]; let y = [5u8, 6u8, 7u8, 8u8]; let v = id(if k { x } else { y }); x[0usize] = 9u8; return v[0usize]; }", []string{"LOAN.0001"}},
		{"view-dangling", "fn f(k: bool) -> u8 { let keep = [1u8, 2u8, 3u8, 4u8]; var v = id(keep); if k { let short = [5u8, 6u8, 7u8, 8u8]; v = id(if k { short } else { keep }); } return v[0usize]; }", []string{"LOAN.0007"}},
		{"cell-shared", "fn f(k: bool) -> u32 { let a = atomic_u32(0u32); let b = atomic_u32(1u32); bump(if k { a } else { b }); bump(match k { true => b, false => a }); return atomic_load(a, AtomicOrdering::SeqCst); }", nil},
		{"cell-moved-after", "fn sink(c: AtomicU32) { _ = c; } fn f(k: bool) { let a = atomic_u32(0u32); let b = atomic_u32(1u32); bump(if k { a } else { b }); sink(move(a)); bump(b); }", nil},
	} {
		add("T145-conditional-place-"+tc.name, "conditional of places", "argument", next, view, ordinary, "O36,O19,K17,B-14", cp+tc.src, tc.codes...)
	}
	// T146, E4, E30: an element part changes alone; the other elements
	// keep theirs, whatever the array's length.
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"pending-element-abandoned", "fn f() { var a: [Option<Result<u8, u8>>; 3] = [None, None, None]; a[1usize] = Some(Ok(1u8)); }", []string{"RESULT.0001"}},
		{"none-element", "fn f() { var a: [Option<Result<u8, u8>>; 3] = [None, None, None]; a[1usize] = None; }", nil},
		{"large-element-store", "fn f(i: usize) -> u8 { var b = [7u8; 1048576]; b[0usize] = 1u8; b[i] = b[0usize]; return b[1048575usize]; }", nil},
	} {
		add("T146-array-part-"+tc.name, "element", "assignment-target", next, result, ordinary, "E4,E30,T9", tc.src, tc.codes...)
	}
	// T148 (R13-delta 3), E4, E31: the rest of move(x) ends with a match
	// subject projected from it.
	const mkr = "fn mk(n: u8) -> Result<u8, u8> { if n == 0u8 { return Err(n); } return Ok(n); } "
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"element-computed", "fn f(i: usize) { let rs = [mk(1u8), mk(2u8)]; match move(rs)[i] { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"element-constant", "fn f() -> u8 { let rs = [mk(1u8), mk(2u8)]; return match move(rs)[1usize] { Ok(v) => v, Err(_) => 0u8 }; }", []string{"RESULT.0001"}},
		{"field", "struct S { a: Result<u8, u8>, b: Result<u8, u8> } fn f() { let s = S(a: mk(1u8), b: mk(2u8)); match move(s).a { Ok(_) => {}, Err(_) => {} } }", []string{"RESULT.0001"}},
		{"no-result-rest", "struct S { a: u8, b: u8 } fn f() -> u8 { let s = S(a: 1u8, b: 2u8); return match move(s).a { 1 => 1u8, _ => 0u8 }; }", nil},
	} {
		add("T148-moved-subject-"+tc.name, "projected-temporary", "match", next, result, ordinary, "E4,E30,E31,O36", mkr+tc.src, tc.codes...)
	}
	// T152 (T133 #13), F1, O19, O20: a payload bound from a named place is
	// that place, so a view of it lives as long as the subject.
	const pe = "enum E { A([u8; 2]), B([u8; 2]) } fn id(v: View<Bytes>) -> View<Bytes> from v { return v; } "
	for _, tc := range []struct {
		name, src string
		codes     []string
	}{
		{"returned", "fn f(e: read E) -> View<Bytes> from e { return match e { E::A(a) | E::B(a) => a[..] }; }", nil},
		{"returned-through-call", "fn f(e: read E) -> View<Bytes> from e { return match e { E::A(a) | E::B(a) => id(a[..]) }; }", nil},
		{"kept-past-arm", "fn f() -> u8 { let e = E::A([1u8, 2u8]); let base = [0u8]; var v = base[..]; match e { E::A(a) | E::B(a) => { v = a[..]; } } return v[0usize]; }", nil},
		{"subject-written-after", "fn f() -> u8 { var e = E::A([1u8, 2u8]); let base = [0u8]; var v = base[..]; match e { E::A(a) | E::B(a) => { v = a[..]; } } e = E::B([3u8, 4u8]); return v[0usize]; }", []string{"LOAN.0007"}},
		{"subject-dies", "fn f(flag: bool) -> u8 { let base = [0u8]; var v = base[..]; if flag { let e = E::A([1u8, 2u8]); match e { E::A(a) | E::B(a) => { v = a[..]; } } } return v[0usize]; }", []string{"LOAN.0007"}},
		{"raw-data", "@trusted(\"the pointer is not read\") fn f(e: read E) { match e { E::A(a) | E::B(a) => { _ = raw_data(a[..]); } } }", nil},
	} {
		add("T152-payload-place-"+tc.name, "payload", "match", next, view, ordinary, "F1,O19,O20,K13", pe+tc.src, tc.codes...)
	}
	// T154 (R14 1), O13, O21, O36, O37: a view from the owned path of a
	// mixed subject or source ends with that path's binding, as for a fresh
	// subject; the place path keeps its place's loan.
	const mv = "fn make(a: read Allocator, byte: u8) -> Buffer { return match alloc_bytes(a, 1usize, byte) { Ok(b) => move(b), Err(_) => unreachable() }; } struct S2 { b: Buffer, arr: [u8; 2] } fn mk2(a: read Allocator) -> S2 { return S2(b: make(a, 1u8), arr: [1u8, 2u8]); } fn mko2(a: read Allocator) -> Option<S2> { return Some(mk2(a)); } "
	for _, tc := range []struct {
		name, operand, src string
		codes              []string
	}{
		{"subject-outer", "match", "fn f(a: read Allocator, k: bool) -> u8 { let o = mko2(a); let base = [0u8]; var v = base[..]; match (if k { o } else { mko2(a) }) { Some(s) => { v = s.arr[..]; }, None => {} } return v[0usize]; }", []string{"LOAN.0007"}},
		{"subject-loop", "match", "fn f(a: read Allocator, k: bool) -> u8 { let o = mko2(a); let base = [0u8]; var v = base[..]; for i in 0u8..2u8 { match (if k { o } else { mko2(a) }) { Some(s) => { if i == 0u8 { v = s.arr[..]; } }, None => {} } } return v[0usize]; }", []string{"LOAN.0007"}},
		{"subject-returned", "match", "fn f(a: read Allocator, k: bool, o: read Option<S2>) -> View<Bytes> from o { match (if k { o } else { mko2(a) }) { Some(s) => { return s.arr[..]; }, None => {} } return match o { Some(s) => s.arr[..], None => unreachable() }; }", []string{"LOAN.0006"}},
		{"subject-expression", "match", "fn f(a: read Allocator, k: bool) -> u8 { let o = mko2(a); let base = [0u8]; let v = match (if k { o } else { mko2(a) }) { Some(s) => s.arr[..], None => base[..] }; return v[0usize]; }", []string{"LOAN.0007"}},
		{"subject-in-arm", "match", "fn f(a: read Allocator, k: bool) -> u8 { let o = mko2(a); var n = 0u8; match (if k { o } else { mko2(a) }) { Some(s) => { let v = s.arr[..]; n = v[1usize]; }, None => {} } return n; }", nil},
		{"subject-place-only", "match", "fn f(a: read Allocator, k: bool) -> u8 { let o = mko2(a); let p = mko2(a); let base = [0u8]; var v = base[..]; match (if k { o } else { p }) { Some(s) => { v = s.arr[..]; }, None => {} } return v[0usize]; }", nil},
		{"source-outer", "iteration", "fn f(a: read Allocator, k: bool) -> u8 { let arr = [mk2(a), mk2(a)]; let base = [0u8]; var v = base[..]; for s in (if k { arr } else { [mk2(a), mk2(a)] }) { v = s.arr[..]; } return v[0usize]; }", []string{"LOAN.0007"}},
		{"source-returned", "iteration", "fn f(a: read Allocator, k: bool, arr: read [S2; 2]) -> View<Bytes> from arr { for s in (if k { arr } else { [mk2(a), mk2(a)] }) { return s.arr[..]; } return arr[0usize].arr[..]; }", []string{"LOAN.0006"}},
		{"source-in-body", "iteration", "fn f(a: read Allocator, k: bool) -> u8 { let arr = [mk2(a), mk2(a)]; var n = 0u8; for s in (if k { arr } else { [mk2(a), mk2(a)] }) { let v = s.arr[..]; n += v[0usize]; } return n; }", nil},
		{"source-place-only", "iteration", "fn f(a: read Allocator, k: bool) -> u8 { let x = [mk2(a), mk2(a)]; let y = [mk2(a), mk2(a)]; let base = [0u8]; var v = base[..]; for s in (if k { x } else { y }) { v = s.arr[..]; } return v[0usize]; }", nil},
		{"projection-kept", "projection", "fn f(a: read Allocator, k: bool) -> u8 { let s = mk2(a); let o = checked_slice((if k { s } else { mk2(a) }).arr, 0usize, 1usize); return match o { Some(v) => v[0usize], None => 0u8 }; }", []string{"LOAN.0007"}},
	} {
		add("T154-mixed-view-"+tc.name, "arm place/owned", tc.operand, next, view, ordinary, "O13,O21,O36,O37", mv+tc.src, tc.codes...)
	}
	// T156 (R14-delta 1), O37, S14, O36: the owned path's storage ends at
	// the same point whether or not it needs cleanup; a view of it ends
	// there too, in every context of T153 and T154.
	const nc = "fn mka() -> [[u8; 2]; 2] { return [[5u8, 6u8], [7u8, 8u8]]; } fn mko() -> Option<[u8; 2]> { return Some([5u8, 6u8]); } "
	for _, tc := range []struct {
		name, operand, src string
		codes              []string
	}{
		{"source-literal-kept", "iteration", "fn f(k: bool) -> u8 { let arr = [[1u8, 2u8], [3u8, 4u8]]; let base = [0u8]; var v = base[..]; for x in (if k { arr } else { [[5u8, 6u8], [7u8, 8u8]] }) { v = x[..]; } return v[0usize]; }", []string{"LOAN.0007"}},
		{"source-call-kept", "iteration", "fn f(k: bool) -> u8 { let arr = [[1u8, 2u8], [3u8, 4u8]]; let base = [0u8]; var v = base[..]; for x in (if k { arr } else { mka() }) { v = x[..]; } return v[0usize]; }", []string{"LOAN.0007"}},
		{"source-match-kept", "iteration", "fn f(k: bool) -> u8 { let arr = [[1u8, 2u8], [3u8, 4u8]]; let base = [0u8]; var v = base[..]; for x in match k { true => arr, false => mka() } { v = x[..]; } return v[0usize]; }", []string{"LOAN.0007"}},
		{"source-returned", "iteration", "fn f(k: bool, arr: read [[u8; 2]; 2]) -> View<Bytes> from arr { for x in (if k { arr } else { mka() }) { return x[..]; } return arr[0usize][..]; }", []string{"LOAN.0006"}},
		{"source-in-body", "iteration", "fn f(k: bool) -> usize { let arr = [[1u8, 2u8], [3u8, 4u8]]; var n = 0usize; for x in (if k { arr } else { mka() }) { n += len(x[..]); } return n; }", nil},
		{"source-places-kept", "iteration", "fn f(k: bool) -> u8 { let arr = [[1u8, 2u8], [3u8, 4u8]]; let other = [[9u8, 9u8], [9u8, 9u8]]; let base = [0u8]; var v = base[..]; for x in (if k { arr } else { other }) { v = x[..]; } return v[0usize]; }", nil},
		{"subject-kept", "match", "fn f(k: bool) -> u8 { let o = mko(); let base = [0u8]; var v = base[..]; match (if k { o } else { mko() }) { Some(x) => { v = x[..]; }, None => {} } return v[0usize]; }", []string{"LOAN.0007"}},
		{"projection-returned", "projection", "struct P { a: [u8; 2] } fn mkp() -> P { return P(a: [1u8, 2u8]); } fn f(k: bool, p: read P) -> Option<View<Bytes>> from p { return checked_slice((if k { p } else { mkp() }).a, 0usize, 1usize); }", []string{"LOAN.0006"}},
		{"spawn-argument", "spawn", "fn worker(x: read [u8; 2]) { _ = x; } fn f(t: read Threads, k: bool) { let p = [1u8, 2u8]; thread::spawn(t, worker(if k { p } else { [3u8, 4u8] })) as h { thread::join(move(h)); } else (_) {} }", []string{"THREAD.0006"}},
	} {
		add("T156-no-cleanup-"+tc.name, "arm place/owned", tc.operand, next, view, ordinary, "O13,O21,O36,O37,S14", nc+tc.src, tc.codes...)
	}
	return rows
}
