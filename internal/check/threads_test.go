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
