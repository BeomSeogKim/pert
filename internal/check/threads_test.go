package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
)

// O15, H1-H5, H7-H13, H22: check the reservation and scope edges
// separately from the worker's execution.
func TestScopedThreadsAndSplit(t *testing.T) {
	const write = "fn set(x: write u8) { x = 9; } "
	const read = "fn see(x: read u8) { _ = x; } "
	const work = "fn work(x: u8) -> u8 { return x; } "
	const slicesWork = "fn set_bytes(x: write Bytes) { fill(write x, 7); } "
	const view = "fn view(x: read Bytes) -> Option<View<Bytes>> from x { return checked_slice(x, 0, len(x)); } "
	cases := []struct {
		name, src string
		code      string
	}{
		{"split siblings", slicesWork + `fn f(xs: write Bytes) {
			split_write(write xs, 1) as left, right { set_bytes(write left); set_bytes(write right); } else { set_bytes(write xs); }
		}`, ""},
		{"split immutable", `fn f(xs: read Bytes) { split_write(write xs, 0) as _, _ {} else {} }`, "LOAN.0002"},
		{"split midpoint type", `fn f(xs: write Bytes) { split_write(write xs, true) as _, _ {} else {} }`, "TYPE.0001"},
		{"split whole conflicts", slicesWork + `fn f(xs: write Bytes) {
			split_write(write xs, 1) as _, right { set_bytes(write xs); set_bytes(write right); } else {}
		}`, "LOAN.0008"},
		{"split names cannot move", `fn f(xs: write Bytes) {
			split_write(write xs, 1) as left, _ { _ = move(left); } else {}
		}`, "OWN.0008"},
		{"split overlaps an existing view", `fn f() {
			var buf = [0u8, 0u8]; let view = buf[..];
			split_write(write buf[..], 1) as left, _ { _ = len(left); } else {}
			_ = len(view);
		}`, "LOAN.0001"},
		{"wrong grant", `fn w() {} fn f(n: u8) { thread::spawn(n, w()) as _ {} else (_) {} }`, "AUTH.0003"},
		{"indirect worker", `fn f(t: Threads, cb: fn()) { thread::spawn(t, cb()) as _ {} else (_) {} }`, "THREAD.0001"},
		{"missing worker argument", work + `fn f(t: Threads) { thread::spawn(t, work()) as _ {} else (_) {} }`, "THREAD.0001"},
		{"thread confined nested field", `struct S { clock: Clock } fn w(s: S) { _ = s; }
			fn f(t: Threads, s: S) { thread::spawn(t, w(move(s))) as _ {} else (_) {} }`, "THREAD.0004"},
		{"confined later variant payload", `enum Message { Info(u8, Clock) } fn consume(m: Message) { _ = m; }
			fn f(t: read Threads, c: Clock) { let m = Message::Info(1, move(c)); thread::spawn(t, consume(move(m))) as _ {} else (_) {} }`, "THREAD.0004"}, // H7, F4
		{"failed reservation preserves an owned argument", `struct Input { n: u8 } fn w(s: Input) { _ = s; }
			fn f(t: Threads, s: Input) { thread::spawn(t, w(move(s))) as _ {} else (_) { w(move(s)); } }`, ""},
		{"successful dispatch moves the owned argument", `struct Input { n: u8 } fn w(s: Input) { _ = s; }
			fn f(t: Threads, s: Input) { thread::spawn(t, w(move(s))) as _ {} else (_) {} w(move(s)); }`, "OWN.0003"},
		{"shared thread grant", `fn w(t: read Threads) { _ = t; }
			fn f(t: read Threads) { thread::spawn(t, w(t)) as _ {} else (_) {} }`, ""},
		{"shared confined grant", `fn w(g: read Network) { _ = g; }
			fn f(t: Threads, g: read Network) { thread::spawn(t, w(g)) as _ {} else (_) {} }`, "THREAD.0005"},
		{"discard nonunit", work + `fn f(t: Threads) { thread::spawn(t, work(1)) as _ {} else (_) {} }`, "THREAD.0002"},
		{"unit implicit join", write + `fn f(t: Threads) { var x = 0u8; thread::spawn(t, set(write x)) as _ {} else (_) {} _ = x; }`, ""},
		{"nonunit joined on both branches", work + `fn f(t: Threads, p: bool) {
			thread::spawn(t, work(1)) as task {
				if p { _ = thread::join(move(task)); } else { _ = thread::join(move(task)); }
			} else (_) {}
		}`, ""},
		{"nonunit return without join", work + `fn f(t: Threads, p: bool) {
			thread::spawn(t, work(1)) as task { if p { return; } _ = thread::join(move(task)); } else (_) {}
		}`, "THREAD.0002"},
		{"nonunit break without join", work + `fn f(t: Threads, quit: bool) {
			while quit { thread::spawn(t, work(1)) as task { if quit { break; } _ = thread::join(move(task)); } else (_) {} }
		}`, "THREAD.0002"},
		{"handle escape", `fn w() {} fn f(t: Threads) {
			thread::spawn(t, w()) as task { let escaped = Some(move(task)); _ = escaped; } else (_) {}
		}`, "THREAD.0003"},
		{"nonunit drop", work + `fn f(t: Threads) {
			thread::spawn(t, work(1)) as task { drop(move(task)); } else (_) {}
		}`, "THREAD.0002"},
		{"second join", work + `fn f(t: Threads) {
			thread::spawn(t, work(1)) as task { _ = thread::join(move(task)); _ = thread::join(move(task)); } else (_) {}
		}`, "THREAD.0009"},
		{"parent reads write loan", write + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, set(write x)) as _ { _ = x; } else (_) { _ = x; }
		}`, "LOAN.0010"},
		{"parent reads write loan before trap", write + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, set(write x)) as _ { _ = x; unreachable(); } else (_) {}
		}`, "LOAN.0010"},
		{"overlapping workers", write + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, set(write x)) as _ { thread::spawn(t, set(write x)) as _ {} else (_) {} } else (_) {}
		}`, "LOAN.0010"},
		{"read loan vs compound assignment", read + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, see(x)) as _ { x += 1; } else (_) {}
		}`, "LOAN.0010"},
		{"read temporary", read + `fn f(t: Threads) { thread::spawn(t, see(1)) as _ {} else (_) {} }`, "THREAD.0006"},
		{"read after explicit join", write + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, set(write x)) as task { thread::join(move(task)); _ = x; } else (_) { _ = x; }
		}`, ""},
		{"write after unit drop", write + `fn f(t: Threads) { var x = 0u8;
			thread::spawn(t, set(write x)) as task { drop(move(task)); set(write x); } else (_) {}
		}`, ""},
		{"disjoint worker loans", slicesWork + `fn f(t: Threads, buf: write Bytes) {
			split_write(write buf, 1) as l, r {
				thread::spawn(t, set_bytes(write l)) as _ { set_bytes(write r); } else (_) {}
			} else {}
		}`, ""},
		{"joined view extends its original loan", view + slicesWork + `fn f(t: Threads, buf: write Bytes) {
			thread::spawn(t, view(buf)) as task {
				let joined = thread::join(move(task));
				set_bytes(write buf);
				_ = match move(joined) { Some(bytes) => len(bytes), None => 0usize };
			} else (_) {}
		}`, "LOAN.0001"},
		{"propagation requires a nonunit task to be joined on the error edge", work + `
			fn input(p: bool) -> Result<u8, bool> { return if p { Ok(1) } else { Err(true) }; }
			fn f(t: Threads, p: bool) -> Result<u8, bool> {
				thread::spawn(t, work(1)) as task {
					let n = input(p)?;
					return Ok(n + thread::join(move(task)));
				} else (_) { return Err(false); }
			}`, "THREAD.0002"},
		{"propagation may fail before the worker is dispatched", work + `
			fn input(p: bool) -> Result<u8, bool> { return if p { Ok(1) } else { Err(true) }; }
			fn f(t: Threads, p: bool) -> Result<u8, bool> {
				thread::spawn(t, work(input(p)?)) as task {
					return Ok(thread::join(move(task)));
				} else (_) { return Err(false); }
			}`, ""},
		{"worker result can propagate directly", `
			fn w() -> Result<u8, bool> { return Ok(1); }
			fn f(t: Threads) -> Result<u8, bool> {
				thread::spawn(t, w()) as task { return Ok(thread::join(move(task))?); }
				else (_) { return Err(false); }
			}`, ""},
		{"worker result can transfer by return", `fn w() -> Result<u8, bool> { return Ok(1); }
			fn f(t: Threads) -> Result<u8, bool> {
				thread::spawn(t, w()) as task { return thread::join(move(task)); } else (_) { return Err(true); }
			}`, ""},
		// T124, H5, E4, E5: a bound joined Result is matched like any pending Result.
		{"indirect worker result handling", `fn w() -> Result<u8, bool> { return Ok(1); }
			fn f(t: Threads) { thread::spawn(t, w()) as task { let pending = thread::join(move(task)); match pending {
				Ok(_) => {}, Err(_) => {}
			} } else (_) {} }`, ""},
		{"worker result handling obligation", `fn w() -> Result<u8, bool> { return Ok(1); }
			fn f(t: Threads) { thread::spawn(t, w()) as task { _ = thread::join(move(task)); } else (_) {} }`, "RESULT.0001"},
		// H2, H7-H9, T20: transfer and share enum payloads.
		{"owned enum argument", `
			enum Message { Idle, Data(u8, bool) }
			fn w(m: Message) { match move(m) { Message::Idle => {}, Message::Data(_, _) => {} } }
			fn f(t: read Threads, m: Message) {
				thread::spawn(t, w(move(m))) as _ {} else (_) { w(move(m)); }
			}`, ""},
		{"shared enum argument", `
			enum Message { Data(u8, bool) }
			fn w(m: read Message) { match m { Message::Data(_, _) => {} } }
			fn f(t: read Threads, m: read Message) { thread::spawn(t, w(m)) as _ {} else (_) {} }`, ""},
		{"shared enum with a confined payload", `
			enum Message { Idle, Data(u8, Network) }
			fn w(m: read Message) { _ = m; }
			fn f(t: read Threads, m: read Message) { thread::spawn(t, w(m)) as _ {} else (_) {} }`, "THREAD.0005"},
		{"temporary shared enum argument", `
			enum Message { Data(u8) }
			fn w(m: read Message) { _ = m; }
			fn f(t: read Threads) { thread::spawn(t, w(Message::Data(1))) as _ {} else (_) {} }`, "THREAD.0006"},
		// H9, E4, E30, E31: worker inspection leaves the parent's obligation pending.
		{"shared Result argument", `
			fn w(r: read Result<u8, bool>) { match r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads, r: Result<u8, bool>) {
				thread::spawn(t, w(r)) as _ {} else (_) {}
				match r { Ok(_) => {}, Err(_) => {} }
			}`, ""},
		{"exclusive Result argument", `
			fn w(r: write Result<u8, bool>) { match r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads) {
				var r: Result<u8, bool> = Ok(1);
				thread::spawn(t, w(write r)) as task { thread::join(move(task)); match r { Ok(_) => {}, Err(_) => {} } }
				else (_) { match r { Ok(_) => {}, Err(_) => {} } }
			}`, ""},
		{"exclusive Result slice argument", `
			fn w(rs: write Slice<Result<u8, bool>>) { match rs[0usize] { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads) {
				var rs: [Result<u8, bool>; 1] = [Ok(1)];
				thread::spawn(t, w(write rs[..])) as _ {} else (_) {}
				match rs[0usize] { Ok(_) => {}, Err(_) => {} }
			}`, ""},
		{"parent abandons a shared Result after worker inspection", `
			fn w(r: read Result<u8, bool>) { match r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads, r: Result<u8, bool>) {
				thread::spawn(t, w(r)) as task { thread::join(move(task)); } else (_) { match r { Ok(_) => {}, Err(_) => {} } }
			}`, "RESULT.0001"},
		{"parent abandons an exclusive Result after worker inspection", `
			fn w(r: write Result<u8, bool>) { match r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads) {
				var r: Result<u8, bool> = Ok(1);
				thread::spawn(t, w(write r)) as _ { return; } else (_) { match r { Ok(_) => {}, Err(_) => {} } }
			}`, "RESULT.0001"},
		{"parent abandons a lent Result slice element after worker inspection", `
			fn w(rs: write Slice<Result<u8, bool>>) { match rs[0usize] { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads) {
				var rs: [Result<u8, bool>; 1] = [Ok(1)];
				thread::spawn(t, w(write rs[..])) as task { thread::join(move(task)); }
				else (_) { match rs[0usize] { Ok(_) => {}, Err(_) => {} } }
			}`, "RESULT.0001"},
		{"parent inspects a Result during an exclusive worker loan", `
			fn w(r: write Result<u8, bool>) { match r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: read Threads) {
				var r: Result<u8, bool> = Ok(1);
				thread::spawn(t, w(write r)) as _ { match r { Ok(_) => {}, Err(_) => {} } }
				else (_) { match r { Ok(_) => {}, Err(_) => {} } }
			}`, "LOAN.0010"},
		// H3, H5, T20, T22, E4, E30, E31: join transfers every owned obligation.
		{"joined enum is a match subject", `
			enum Message { Data(u8, bool) }
			fn w() -> Message { return Message::Data(1, true); }
			fn f(t: read Threads) -> u8 {
				thread::spawn(t, w()) as task { return match thread::join(move(task)) { Message::Data(n, _) => n }; }
				else (_) { return 0; }
			}`, ""},
		{"joined optional Result is a call argument", `
			fn w() -> Option<Result<u8, bool>> { return Some(Ok(1)); }
			fn consume(o: Option<Result<u8, bool>>) {
				match move(o) { Some(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } }, None => {} }
			}
			fn f(t: read Threads) { thread::spawn(t, w()) as task { consume(thread::join(move(task))); } else (_) {} }`, ""},
		{"joined nested Result propagates and retains the inner obligation", `
			fn w() -> Result<Result<u8, bool>, bool> { return Ok(Ok(1)); }
			fn f(t: read Threads) -> Result<u8, bool> {
				thread::spawn(t, w()) as task { return thread::join(move(task))?; } else (_) { return Err(false); }
			}`, ""},
		{"joined Result with an enum error transfers by return", `
			enum Error { Data(u8) }
			fn w() -> Result<u8, Error> { return Err(Error::Data(1)); }
			fn f(t: read Threads) -> Result<u8, Error> {
				thread::spawn(t, w()) as task { return thread::join(move(task)); } else (_) { return Ok(0); }
			}`, ""},
		{"joined optional Result transfers into another spawn", `
			fn w() -> Option<Result<u8, bool>> { return Some(Ok(1)); }
			fn consume(o: Option<Result<u8, bool>>) {
				match move(o) { Some(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } }, None => {} }
			}
			fn f(t: read Threads) {
				thread::spawn(t, w()) as first {
					thread::spawn(t, consume(thread::join(move(first)))) as _ {}
					else (_) { consume(thread::join(move(first))); }
				} else (_) {}
			}`, ""},
		{"joined enum with scalar payloads can be discarded", `
			enum Message { Data(u8) }
			fn w() -> Message { return Message::Data(1); }
			fn f(t: read Threads) { thread::spawn(t, w()) as task { _ = thread::join(move(task)); } else (_) {} }`, ""},
		{"joined payloads in a condition, range bound and index", `
			enum Bound { At(usize) }
			fn w() -> Bound { return Bound::At(1); }
			fn value(b: Bound) -> usize { return match b { Bound::At(n) => n }; }
			fn f(t: read Threads) -> u8 {
				thread::spawn(t, w()) as condition {
					if value(thread::join(move(condition))) == 0 { return 0; }
				} else (_) { return 0; }
				thread::spawn(t, w()) as bound {
					for i in 0usize..value(thread::join(move(bound))) { _ = i; }
				} else (_) { return 0; }
				thread::spawn(t, w()) as index {
					let a = [2u8, 3u8];
					return a[value(thread::join(move(index)))];
				} else (_) { return 0; }
			}`, ""},
		{"joined enum transfers a nested Result to the parent", `
			enum Message { Data(Result<u8, bool>) }
			fn w() -> Message { return Message::Data(Ok(1)); }
			fn f(t: read Threads) {
				thread::spawn(t, w()) as task {
					match thread::join(move(task)) { Message::Data(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } } }
				} else (_) {}
			}`, ""},
		{"discarded joined optional Result remains pending", `
			fn w() -> Option<Result<u8, bool>> { return None; }
			fn f(t: read Threads) { thread::spawn(t, w()) as task { _ = thread::join(move(task)); } else (_) {} }`, "RESULT.0001"},
		{"outer match cannot discard a nested joined Result", `
			fn w() -> Result<u8, Result<u8, bool>> { return Err(Ok(1)); }
			fn f(t: read Threads) {
				thread::spawn(t, w()) as task { match thread::join(move(task)) { Ok(_) => {}, Err(_) => {} } } else (_) {}
			}`, "RESULT.0001"},
		{"joined enum pending Result cannot be abandoned on propagation", `
			enum Message { Data(Result<u8, bool>) }
			fn w() -> Message { return Message::Data(Ok(1)); }
			fn f(t: read Threads, input: Result<u8, bool>) -> Result<u8, bool> {
				thread::spawn(t, w()) as task {
					let joined = thread::join(move(task));
					let n = move(input)?;
					match move(joined) { Message::Data(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } } }
					return Ok(n);
				} else (_) { return move(input); }
			}`, "RESULT.0001"},
		{"overwriting a joined aggregate with a pending Result", `
			struct Holder { r: Option<Result<u8, bool>> }
			fn w() -> Option<Result<u8, bool>> { return Some(Ok(1)); }
			fn f(t: read Threads) {
				thread::spawn(t, w()) as task {
					var h = Holder(r: thread::join(move(task)));
					h.r = None;
					_ = h;
				} else (_) {}
			}`, "RESULT.0001"},
		// H1, H2, E4: only successful dispatch transfers the obligation.
		{"worker takes a Result", `
			fn w(r: Result<u8, bool>) { match move(r) { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads, r: Result<u8, bool>) {
				thread::spawn(t, w(move(r))) as _ {} else (_) { w(move(r)); }
			}`, ""},
		{"worker takes a struct containing a Result", `
			struct Input { r: Result<u8, bool> }
			fn w(i: Input) { match move(i).r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads) { thread::spawn(t, w(Input(r: Ok(1)))) as _ {} else (_) {} }`, ""},
		{"worker matches an owned Result field in place", `
			struct Input { r: Result<u8, bool> }
			fn w(i: Input) { match i.r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads) { thread::spawn(t, w(Input(r: Ok(1)))) as _ {} else (_) {} }`, ""},
		{"matching a Result field leaves a sibling pending", `
			struct Input { r: Result<u8, bool>, sibling: Result<u8, bool> }
			fn w(i: Input) { match i.r { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads) { thread::spawn(t, w(Input(r: Ok(1), sibling: Err(true)))) as _ {} else (_) {} }`, "RESULT.0001"},
		{"worker takes a nested Result", `
			fn w(r: Result<Result<u8, bool>, bool>) {
				match move(r) {
					Ok(inner) => { match move(inner) { Ok(_) => {}, Err(_) => {} } },
					Err(_) => {},
				}
			}
			fn f(t: Threads) { thread::spawn(t, w(Ok(Ok(1)))) as _ {} else (_) {} }`, ""},
		{"worker takes an Option containing a Result", `
			fn w(o: Option<Result<u8, bool>>) {
				match move(o) {
					Some(r) => { match move(r) { Ok(_) => {}, Err(_) => {} } },
					None => {},
				}
			}
			fn f(t: Threads) { thread::spawn(t, w(Some(Ok(1)))) as _ {} else (_) {} }`, ""},
		// H2, E4, E5, E31: the received obligation must be handled in the worker.
		{"worker abandons a received Result", `
			fn w(r: Result<u8, bool>) { _ = move(r); }
			fn f(t: Threads) { thread::spawn(t, w(Ok(1))) as _ {} else (_) {} }`, "RESULT.0001"},
		{"worker abandons a possible nested Result", `
			fn w(o: Option<Result<u8, bool>>) { _ = move(o); }
			fn f(t: Threads) { thread::spawn(t, w(Some(Ok(1)))) as _ {} else (_) {} }`, "RESULT.0001"},
		// H2, O4: the success arm cannot use a transferred Result.
		{"parent reuses a transferred Result", `
			fn w(r: Result<u8, bool>) { match move(r) { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads, r: Result<u8, bool>) {
				thread::spawn(t, w(move(r))) as _ { w(move(r)); } else (_) { w(move(r)); }
			}`, "OWN.0002"},
		// H1, E4: a failed reservation leaves the pending Result in the parent.
		{"parent abandons a Result on reservation failure", `
			fn w(r: Result<u8, bool>) { match move(r) { Ok(_) => {}, Err(_) => {} } }
			fn f(t: Threads, r: Result<u8, bool>) {
				thread::spawn(t, w(move(r))) as _ {} else (_) {}
			}`, "RESULT.0001"},
		// H2, I5, E2, E31: no worker inherits an argument on an early exit.
		{"propagation abandons a pending worker argument before dispatch", `
			fn w(r: Result<u8, bool>, n: u8) { match move(r) { Ok(_) => {}, Err(_) => {} } _ = n; }
			fn f(t: Threads, r: Result<u8, bool>, n: Result<u8, bool>) -> Result<u8, bool> {
				thread::spawn(t, w(move(r), move(n)?)) as _ { return Ok(1); }
				else (_) { w(move(r), 0); return move(n); }
			}`, "RESULT.0001"},
		// T102, I5: a worker's read loan from an earlier argument is live
		// when a later argument writes the place and returns.
		{"earlier read argument across a later return", `fn both(x: read u8, n: u8) { _ = x; _ = n; }
			fn touch(x: write u8) -> u8 { x = 7u8; return x; }
			fn f(t: Threads, flag: bool) -> u8 { var x = 0u8;
				thread::spawn(t, both(x, if flag { return touch(write x) } else { 1u8 })) as _ {} else (_) {}
				return 0u8;
			}`, "LOAN.0010"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := program(t, map[string]string{"app::a": tc.src})
			var diagnostics []diag.Occurrence
			for _, stage := range []func(*Program) []diag.Occurrence{
				Collect, Resolve, DeclTypes, func(p *Program) []diag.Occurrence { return Bodies(p, 64) }, Ownership, Loans,
			} {
				if diagnostics = stage(p); len(diagnostics) != 0 {
					break
				}
			}
			if tc.code == "" && len(diagnostics) == 0 {
				return
			}
			if tc.code == "" || !slices.ContainsFunc(diagnostics, func(d diag.Occurrence) bool { return d.Code == tc.code }) {
				t.Fatalf("want %q, got %+v", tc.code, diagnostics)
			}
			if tc.code == "THREAD.0009" && len(diagnostics[0].Related) != 1 {
				t.Fatalf("duplicate join lacks first-consumption evidence: %+v", diagnostics)
			}
		})
	}
}

// T24, H1-H5, F8: the join ends only the dispatched path.
func TestNeverWorkerJoin(t *testing.T) {
	const worker = `fn w() -> never { unreachable(); }
		fn consume(x: u8) { _ = x; } `
	cases := []struct {
		name, src, code string
	}{
		{"T177 C09", `fn f(t: read Threads) {
			thread::spawn(t, w()) as task { thread::join(move(task)); } else (_) {}
		}`, ""},
		{"binding", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { let n: u8 = thread::join(move(task)); _ = n; } else (_) { return 1; }
		}`, ""},
		{"condition", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { if thread::join(move(task)) {} } else (_) { return 1; }
		}`, ""},
		{"match subject", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { match thread::join(move(task)) { _ => {} } } else (_) { return 1; }
		}`, ""},
		{"range bound", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { for _ in thread::join(move(task))..1usize {} } else (_) { return 1; }
		}`, ""},
		{"index", `fn f(t: read Threads) -> u8 {
			let a = [1u8];
			thread::spawn(t, w()) as task { _ = a[thread::join(move(task))]; } else (_) { return 1; }
		}`, ""},
		{"argument", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { consume(thread::join(move(task))); } else (_) { return 1; }
		}`, ""},
		{"return", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { return thread::join(move(task)); } else (_) { return 1; }
		}`, ""},
		{"propagation", `fn f(t: read Threads) -> Result<u8, bool> {
			thread::spawn(t, w()) as task { _ = thread::join(move(task))?; } else (_) { return Err(true); }
		}`, ""},
		{"spawn argument", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task {
				thread::spawn(t, consume(thread::join(move(task)))) as _ {} else (_) { thread::join(move(task)); }
			} else (_) { return 1; }
		}`, ""},
		{"failure preserves fallthrough", `fn f(t: read Threads) -> u8 {
			thread::spawn(t, w()) as task { thread::join(move(task)); } else (_) {}
		}`, "FLOW.0001"},
		{"explicit join required", `fn f(t: read Threads, p: bool) {
			thread::spawn(t, w()) as task { if p { thread::join(move(task)); } } else (_) {}
		}`, "THREAD.0002"},
		{"discarded handle", `fn f(t: read Threads) {
			thread::spawn(t, w()) as _ {} else (_) {}
		}`, "THREAD.0002"},
		{"dropped handle", `fn f(t: read Threads) {
			thread::spawn(t, w()) as task { drop(move(task)); } else (_) {}
		}`, "THREAD.0002"},
		{"worker loan is live before join", `fn borrow(x: write u8) -> never { x = 1; unreachable(); }
			fn f(t: read Threads, x: write u8) {
				thread::spawn(t, borrow(write x)) as task { _ = x; thread::join(move(task)); } else (_) {}
			}`, "LOAN.0010"},
		{"loan on diverging path does not reach continuation", `fn f(t: read Threads, a: write [u8; 1], b: read [u8; 1]) {
			var v = b[..];
			thread::spawn(t, w()) as task { v = a[..]; thread::join(move(task)); } else (_) {}
			a[0] = 2;
			_ = len(v);
		}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := program(t, map[string]string{"app::a": worker + tc.src})
			var got []string
			for _, stage := range []func(*Program) []diag.Occurrence{
				Collect, Resolve, DeclTypes, func(p *Program) []diag.Occurrence { return Bodies(p, 64) }, Ownership, Loans,
			} {
				for _, d := range stage(p) {
					got = append(got, d.Code)
				}
			}
			var want []string
			if tc.code != "" {
				want = []string{tc.code}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("want %v, got %v", want, got)
			}
		})
	}
}

func TestThreadWorkerFacts(t *testing.T) {
	p := ownershipProgram(t, map[string]string{"app::a": `fn worker() {}
		pub fn f(t: read Threads) { thread::spawn(t, worker()) as _ {} else (_) {} }`})
	fs := Facts(p, "aarch64-apple-darwin")
	if len(fs.Calls) != 1 || fs.Calls[0].Owner != "app::a::f" || fs.Calls[0].To != "app::a::worker" {
		t.Fatalf("worker reachability: %+v", fs.Calls)
	}
	if len(fs.Params) != 1 || !slices.Equal(fs.Params[0].Authority, []string{"Threads"}) {
		t.Fatalf("Threads authority: %+v", fs.Params)
	}
}
