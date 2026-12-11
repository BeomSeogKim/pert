package check

import "testing"

// B7, K6, O12, O36, O37, I5: only a view that survives the source
// temporary's full expression outlives its backing storage.
func TestCheckedSliceFullExpression(t *testing.T) {
	const slice = `checked_slice([4u8, 5u8], 0usize, 1usize)`
	const byteMatch = `match ` + slice + ` { Some(s) => s[0usize], None => 0u8 }`
	cases := []struct{ name, src, want string }{
		{"return byte", `fn pick() -> u8 { return ` + byteMatch + `; }`, "accept"},
		{"bind byte", `fn pick() -> u8 { let n = ` + byteMatch + `; return n; }`, "accept"},
		{"assign byte", `fn pick() -> u8 { var n = 0u8; n = ` + byteMatch + `; return n; }`, "accept"},
		{"discard byte", `fn pick() { _ = ` + byteMatch + `; }`, "accept"},
		{"argument byte", `fn pick() { assert_eq(` + byteMatch + `, 4u8); }`, "accept"},
		{"index match result", `fn pick() -> u8 {
			return (match ` + slice + ` { Some(s) => s, None => unreachable() })[0usize];
		}`, "accept"},
		{"condition", `fn pick() { if (` + byteMatch + `) == 4u8 {} }`, "accept"},
		{"loop condition", `fn pick() { while (` + byteMatch + `) == 4u8 { break; } }`, "accept"},
		{"range bound", `fn pick() { for i in 0u8..(` + byteMatch + `) { _ = i; } }`, "accept"},
		{"iterable", `fn pick() { for b in (match ` + slice + ` { Some(s) => s, None => unreachable() }) { _ = b; } }`, "accept"},
		{"split bound", `fn pick() { var a = [0u8]; split_write(write a[..],
			match ` + slice + ` { Some(s) => len(s), None => 0usize }) as _, _ {} else {}
		}`, "accept"},
		{"worker argument", `fn worker(n: u8) { _ = n; }
			fn pick(t: read Threads) { thread::spawn(t, worker(` + byteMatch + `)) as _ {} else (_) {} }`, "accept"},
		{"propagate in slice bound", `fn bound() -> Result<usize, u8> { return Ok(1usize); }
			fn pick() -> Result<u8, u8> { return Ok(match checked_slice([4u8, 5u8], 0usize, bound()?) {
				Some(s) => s[0usize], None => 0u8
			}); }`, "accept"},
		{"statement match subject", `fn pick() { match ` + slice + ` { Some(s) => { _ = s[0usize]; }, None => {} } }`, "LOAN.0007"},
		{"bind view", `fn pick() { let saved = ` + slice + `; _ = saved; }`, "LOAN.0007"},
		{"store view", `fn pick() { var saved: Option<View<Bytes>> = None; saved = ` + slice + `; }`, "LOAN.0007"},
		{"store view in a field", `struct Cell { saved: Option<View<Bytes>> }
			fn pick() { var c = Cell(saved: None); c.saved = ` + slice + `; }`, "LOAN.0007"},
		{"return view", `fn pick() -> Option<View<Bytes>> from static { return ` + slice + `; }`, "LOAN.0007"},
		{"return from arm", `fn pick() -> View<Bytes> from static { return match ` + slice + ` { Some(s) => return s, None => unreachable() }; }`, "LOAN.0007"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := oracleVerdict(observeOracle(t, oracleRow{source: tc.src})); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// T12, T31, Y9, O8, O15, O19, O20, H8, H9: a slice's element type
// describes the view's sequence shape. Its actual referent still has
// to live through the worker's use of the split half.
func TestReadSplitSliceViewElementOrigins(t *testing.T) {
	const worker = `fn worker(part: read Slice<View<Bytes>>) { _ = len(part[0usize]); } `
	const setup = `let view = match checked_slice(src, 0usize, len(src)) {
		Some(v) => v, None => unreachable()
	}; var views: [View<Bytes>; 2] = [view, view];`
	const spawn = `split_write(write views[..], 1usize) as left, _ {
		thread::spawn(t, worker(left)) as task { thread::join(move(task)); } else (_) {}
	} else {}`
	cases := []struct{ name, src, want string }{
		{"scoped worker", worker + `fn run(t: read Threads, src: read Bytes) { ` + setup + spawn + ` }`, "accept"},
		{"ordinary read call", worker + `fn run(src: read Bytes) { ` + setup + `
			split_write(write views[..], 1usize) as left, _ { worker(left); } else {}
		}`, "accept"},
		{"shorter-lived origin", worker + `fn run(t: read Threads, src: read Bytes) { ` + setup + `
			if true { let short = [0u8]; views[0usize] = short[..]; }
		` + spawn + ` }`, "LOAN.0007"},
		{"different element type", `fn worker(part: read Slice<View<Text>>) { _ = len(part); }
			fn run(t: read Threads, src: read Bytes) { ` + setup + spawn + ` }`, "TYPE.0001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := oracleVerdict(observeOracle(t, oracleRow{source: tc.src})); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
