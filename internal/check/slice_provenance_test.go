package check

import (
	"strings"
	"testing"
)

// O19, D6 (R24 1): an element of a borrowed Slice parameter derives from
// the caller's storage, as an element of an array parameter does. Each
// row is checked with the parameter `read Slice<E>` and `read [E; 1]`;
// both must give the same answer. The rows cover every way an element
// can leave: return, a field, a payload, a constructor, a store into a
// longer-lived place, `?`, a conditional, traversal, a worker argument.
func TestBorrowedSliceElementProvenance(t *testing.T) {
	const static = `const K: [u8; 1] = [1u8];
struct H { n: u8, v: View<Bytes> }
fn id(v: View<Bytes>) -> Result<View<Bytes>, u8> from v { return Ok(v); }
`
	cases := []struct{ name, elem, src, want string }{
		{"element", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static { return s[0usize]; }`, "LOAN.0006"},
		{"computed index", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static { let i = 0usize; return s[i]; }`, "LOAN.0006"},
		{"bound element", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static { let v = s[0usize]; return v; }`, "LOAN.0006"},
		{"field of an element", "H", `fn pick(s: read P) -> View<Bytes> from static { return s[0usize].v; }`, "LOAN.0006"},
		{"payload of an element", "Option<View<Bytes>>", `fn pick(s: read P) -> View<Bytes> from static {
			return match s[0usize] { Some(v) => v, None => unreachable() };
		}`, "LOAN.0006"},
		{"Some of an element", "View<Bytes>", `fn pick(s: read P) -> Option<View<Bytes>> from static { return Some(s[0usize]); }`, "LOAN.0006"},
		{"Ok of an element", "View<Bytes>", `fn pick(s: read P) -> Result<View<Bytes>, u8> from static { return Ok(s[0usize]); }`, "LOAN.0006"},
		{"element of a nested array", "[View<Bytes>; 1]", `fn pick(s: read P) -> View<Bytes> from static { return s[0usize][0usize]; }`, "LOAN.0006"},
		{"store into a local", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static {
			var keep = K[..]; keep = s[0usize]; return keep;
		}`, "LOAN.0006"},
		{"store into a field", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static {
			var h = H(n: 0u8, v: K[..]); h.v = s[0usize]; return h.v;
		}`, "LOAN.0006"},
		{"propagation", "View<Bytes>", `fn pick(s: read P) -> Result<View<Bytes>, u8> from static {
			let v = id(s[0usize])?; return Ok(v);
		}`, "LOAN.0006"},
		{"conditional", "View<Bytes>", `fn pick(s: read P, b: bool) -> View<Bytes> from static {
			return if b { s[0usize] } else { K[..] };
		}`, "LOAN.0006"},
		{"traversal", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from static { for x in s { return x; } return K[..]; }`, "LOAN.0006"},
		{"traversal field", "H", `fn pick(s: read P) -> View<Bytes> from static { for x in s { return x.v; } return K[..]; }`, "LOAN.0006"},
		{"from the parameter", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from s { return s[0usize]; }`, "accept"},
		{"field from the parameter", "H", `fn pick(s: read P) -> View<Bytes> from s { return s[0usize].v; }`, "accept"},
		{"payload from the parameter", "Option<View<Bytes>>", `fn pick(s: read P) -> View<Bytes> from s {
			return match s[0usize] { Some(v) => v, None => unreachable() };
		}`, "accept"},
		{"traversal from the parameter", "View<Bytes>", `fn pick(s: read P) -> View<Bytes> from s { for x in s { return x; } return K[..]; }`, "accept"},
		{"local use", "View<Bytes>", `fn pick(s: read P) -> u8 { let v = s[0usize]; return v[0usize]; }`, "accept"},
		{"worker argument", "View<Bytes>", `fn w(v: View<Bytes>) { _ = len(v); }
			fn pick(t: read Threads, s: read P) {
				thread::spawn(t, w(s[0usize])) as task { thread::join(move(task)); } else (_) {}
			}`, "accept"},
		// O8, O39: a write parameter cannot hold views; the escape is
		// still reported at the return, as for a write array.
		{"write parameter", "View<Bytes>", `fn pick(s: write P) -> View<Bytes> from static { return s[0usize]; }`, "LOAN.0006+TYPE.0029"},
	}
	for _, tc := range cases {
		for _, param := range []string{"Slice<" + tc.elem + ">", "[" + tc.elem + "; 1]"} {
			t.Run(tc.name+"/"+param, func(t *testing.T) {
				src := static + strings.ReplaceAll(tc.src, " P)", " "+param+")")
				src = strings.ReplaceAll(src, " P,", " "+param+",")
				if got := oracleVerdict(observeOracle(t, oracleRow{source: src})); got != tc.want {
					t.Fatalf("got %s, want %s", got, tc.want)
				}
			})
		}
	}
}

// O19, D6 (R24 1): the caller of a lying `from static` contract trusts
// it; the callee's return is where the escape is reported. With the
// truthful `from s` contract the caller tracks the element's origin.
func TestBorrowedSliceElementCaller(t *testing.T) {
	const lying = `fn pick(s: read Slice<View<Bytes>>) -> View<Bytes> from static { return s[0usize]; }
`
	const truthful = `fn pick(s: read Slice<View<Bytes>>) -> View<Bytes> from s { return s[0usize]; }
`
	const rest = `fn eat(a: [u8; 1]) { _ = a; }
fn mk() -> [u8; 1] { return [7u8]; }
const K: [u8; 1] = [1u8];
`
	cases := []struct{ name, pick, src, want string }{
		{"x01 move the origin", lying, `fn f() -> u8 {
			let short = [7u8]; let arr = [short[..]]; let v = pick(arr[..]); eat(move(short)); return v[0usize];
		}`, "LOAN.0006"},
		{"x02 return a local's view", lying, `fn inner() -> View<Bytes> from static {
			let short = mk(); let arr = [short[..]]; return pick(arr[..]);
		}`, "LOAN.0006"},
		{"move the origin", truthful, `fn f() -> u8 {
			let short = [7u8]; let arr = [short[..]]; let v = pick(arr[..]); eat(move(short)); return v[0usize];
		}`, "LOAN.0007"},
		{"return a local's view", truthful, `fn inner() -> View<Bytes> from static {
			let short = mk(); let arr = [short[..]]; return pick(arr[..]);
		}`, "LOAN.0006"},
		{"store into an outer place", truthful, `fn f() -> u8 {
			var saved = K[..];
			if true { let short = [7u8]; let arr = [short[..]]; saved = pick(arr[..]); }
			return saved[0usize];
		}`, "LOAN.0007"},
		{"worker argument", truthful, `fn w(v: View<Bytes>) { _ = len(v); }
			fn f(t: read Threads) {
				let short = [7u8]; let arr = [short[..]];
				thread::spawn(t, w(pick(arr[..]))) as task { eat(move(short)); thread::join(move(task)); } else (_) {}
			}`, "LOAN.0007"},
		{"use while the origin lives", truthful, `fn f() -> u8 {
			let short = [7u8]; let arr = [short[..]]; let v = pick(arr[..]); return v[0usize];
		}`, "accept"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := oracleVerdict(observeOracle(t, oracleRow{source: tc.pick + rest + tc.src})); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}
