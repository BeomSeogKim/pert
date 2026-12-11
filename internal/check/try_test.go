package check

import "testing"

func TestTryType(t *testing.T) {
	for _, tc := range []struct {
		name, source, code string
	}{
		{"independent success types", `fn f(r: Result<u16, bool>) -> Result<u8, bool> { let x = move(r)?; return Ok(low_bits<u8>(x)); }`, ""},
		{"contextual constructor", `fn f() -> Result<u8, bool> { return Ok(Ok(7)?); }`, ""},
		{"inferred constructor", `fn f() -> Result<u8, bool> { let x = Ok(7u8)?; return Ok(x); }`, ""},
		{"left to right postfix", `fn f(r: Result<Result<u8, bool>, bool>) -> Result<u8, bool> { return Ok(move(r)??); }`, ""},
		{"Option", `fn f(o: Option<u8>) -> Result<u8, bool> { return Ok(move(o)?); }`, "RESULT.0002"},
		{"not a Result function", `fn f(r: Result<u8, bool>) -> u8 { return move(r)?; }`, "RESULT.0002"},
		{"distinct nominal errors", `enum A { Bad } enum B { Bad } fn f(r: Result<u8, A>) -> Result<u8, B> { return Ok(move(r)?); }`, "RESULT.0003"},
		{"wrong constructed error", `fn f() -> Result<u8, u8> { return Ok(Err(true)?); }`, "RESULT.0003"},
		{"cleanup-bearing success payload", `fn f(r: Result<Buffer, bool>) -> Result<Buffer, bool> { return Ok(move(r)?); }`, ""},
		{"cleanup-bearing error payload", `fn f(r: Result<u8, Option<Buffer>>) -> Result<u8, Option<Buffer>> { return Ok(move(r)?); }`, ""},
		{"explicit conversion", `enum A { Bad } enum B { Bad } fn f(r: Result<u8, A>) -> Result<u8, B> { return match move(r) { Ok(v) => Ok(v), Err(_) => Err(B::Bad) }; }`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog, codes := declTypeCodes(t, map[string]string{"app::a": tc.source})
			if codes != "" {
				t.Fatal(codes)
			}
			ds := Bodies(prog, 64)
			if tc.code == "" && len(ds) != 0 || tc.code != "" && (len(ds) != 1 || ds[0].Code != tc.code) {
				t.Fatalf("expected %q, got %+v", tc.code, ds)
			}
		})
	}
}

func TestTryOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		codes        []string
	}{
		{"requires move", `fn f(r: Result<u8, bool>) -> Result<u8, bool> { return Ok(r?); }`, []string{"OWN.0001"}},
		{"rejects borrowed operand", `fn f(r: read Result<u8, bool>) -> Result<u8, bool> { return Ok(move(r)?); }`, []string{"OWN.0008"}},
		{"move reaches Ok edge", `fn f(r: Result<u8, bool>) -> Result<u8, bool> { _ = move(r)?; return move(r); }`, []string{"OWN.0002"}},
		{"owns successful payload", `fn pass(a: [u8; 1]) -> [u8; 1] { return move(a); } fn f(r: Result<[u8; 1], bool>) -> Result<[u8; 1], bool> { return Ok(pass(move(r)?)); }`, nil},
		{"prior pending argument", `fn g() -> Result<u8, bool> { return Ok(1); } fn use(r: Result<u8, bool>, x: u8) -> Result<u8, bool> { match move(r) { Ok(_) => {}, Err(_) => {} } return Ok(x); } fn f(r: Result<u8, bool>) -> Result<u8, bool> { return use(g(), move(r)?); }`, []string{"RESULT.0001"}},
		{"known success preserves pending argument", `fn g() -> Result<u8, bool> { return Ok(1); } fn use(r: Result<u8, bool>, x: u8) -> Result<u8, bool> { match move(r) { Ok(_) => {}, Err(_) => {} } return Ok(x); } fn f() -> Result<u8, bool> { return use(g(), Ok(7)?); }`, nil},
		{"prior borrowed argument stays with its owner", `fn use(r: read Result<u8, bool>, x: u8) -> u8 { _ = r == r; return x; } fn f(r: read Result<u8, bool>, s: Result<u8, bool>) -> Result<u8, bool> { return Ok(use(r, move(s)?)); }`, nil},
		{"prior read temporary remains owned", `fn g() -> Result<u8, bool> { return Ok(1); } fn use(r: read Result<u8, bool>, x: u8) -> u8 { _ = r == r; return x; } fn f(s: Result<u8, bool>) -> Result<u8, bool> { return Ok(use(g(), move(s)?)); }`, []string{"RESULT.0001", "RESULT.0001"}}, // the Ok path also ends the read temporary (E4, O37)
		{"prior nested pending argument", `fn g() -> Result<u8, bool> { return Ok(1); } fn use(r: Option<Result<u8, bool>>, x: u8) -> u8 { match move(r) { Some(s) => { match move(s) { Ok(_) => {}, Err(_) => {} } }, None => {} } return x; } fn f(r: Result<u8, bool>) -> Result<u8, bool> { return Ok(use(Some(g()), move(r)?)); }`, []string{"RESULT.0001"}},
		{"absent nested Result", `fn use(r: Option<Result<u8, bool>>, x: u8) -> u8 { match move(r) { Some(s) => { match move(s) { Ok(_) => {}, Err(_) => {} } }, None => {} } return x; } fn f(r: Result<u8, bool>) -> Result<u8, bool> { return Ok(use(None, move(r)?)); }`, nil},
		{"prior move transfers its pending Result", `fn use(r: Result<u8, bool>, x: u8) -> Result<u8, bool> { match move(r) { Ok(_) => {}, Err(_) => {} } return Ok(x); } fn f(r: Result<u8, bool>, s: Result<u8, bool>) -> Result<u8, bool> { return use(move(r), move(s)?); }`, []string{"RESULT.0001"}},
		{"prior move transfers unknown obligations from aggregate", `fn use(r: Option<Result<u8, bool>>, x: u8) -> u8 { match move(r) { Some(s) => { match move(s) { Ok(_) => {}, Err(_) => {} } }, None => {} } return x; } fn f(r: Option<Result<u8, bool>>, s: Result<u8, bool>) -> Result<u8, bool> { return Ok(use(move(r), move(s)?)); }`, []string{"RESULT.0001"}}, // E31
		{"live local Result", `fn g() -> Result<u8, bool> { return Ok(1); } fn f(s: Result<u8, bool>) -> Result<u8, bool> { let r = g(); let x = move(s)?; match r { Ok(_) => {}, Err(_) => {} } return Ok(x); }`, []string{"RESULT.0001"}},
		// T94 t15, E30: a discharged field leaves only the propagation error.
		{"pending Result in a field across propagation", `fn g() -> Result<u8, bool> { return Ok(1); } struct H { r: Result<u8, bool> } fn f() -> Result<u8, bool> { let h = H(r: g()); let x = g()?; match h.r { Ok(_) => {}, Err(_) => {} } return Ok(x); }`, []string{"RESULT.0001"}},
		{"live parameter Result", `fn f(r: Result<u8, bool>, s: Result<u8, bool>) -> Result<u8, bool> { let x = move(s)?; match r { Ok(_) => {}, Err(_) => {} } return Ok(x); }`, []string{"RESULT.0001"}},
		// G10: an unselected arm is checked as ordinary code, so its
		// propagation abandons the live r; its move of s reaches no join.
		{"unselected arm is checked as ordinary code", `fn f(r: Result<u8, bool>, s: Result<u8, bool>) -> Result<u8, bool> { let x = match true { true => 1u8, false => move(s)? }; match r { Ok(_) => {}, Err(_) => {} } match s { Ok(_) => {}, Err(_) => {} } return Ok(x); }`, []string{"RESULT.0001"}},
		{"owned named match discharges before propagation", `fn f(r: Result<u8, bool>, s: Result<u8, bool>) -> Result<u8, bool> { match r { Ok(_) => {}, Err(_) => {} } return Ok(move(s)?); }`, nil},
		{"owned shared arm discharges before its body", `fn f(r: Result<u8, u8>, s: Result<u8, bool>) -> Result<u8, bool> { match r { Ok(_) | Err(_) => { return Ok(move(s)?); } } }`, nil},
		// E5: the nested obligation is also unresolved at the normal exit.
		{"matched outer Result can still have a nested obligation", `fn f(r: Result<Result<u8, bool>, bool>, s: Result<u8, bool>) -> Result<u8, bool> { match r { Ok(_) => {}, Err(_) => {} } return Ok(move(s)?); }`, []string{"RESULT.0001", "RESULT.0001"}}, // E31
		// E5, F4: a pending Result in a later payload is still pending.
		{"later variant payload", `enum E { Pair(u8, Result<u8, u8>) } fn g() -> Result<u8, u8> { return Ok(1); } fn f() -> Result<E, u8> { let x = E::Pair(0, Ok(1)); _ = g()?; return Ok(move(x)); }`, []string{"RESULT.0001"}},
		{"earlier array element", `fn g() -> Result<u8, bool> { return Ok(1); } fn f(s: Result<u8, bool>) -> Result<[Result<u8, bool>; 2], bool> { return Ok([g(), Ok(move(s)?)]); }`, []string{"RESULT.0001"}},
		{"earlier struct field", `struct Pair { r: Result<u8, bool>, x: u8 } fn g() -> Result<u8, bool> { return Ok(1); } fn f(s: Result<u8, bool>) -> Result<Pair, bool> { return Ok(Pair(r: g(), x: move(s)?)); }`, []string{"RESULT.0001"}},
		{"implicit cleanup on error edge", `fn f(b: Buffer, r: Result<u8, bool>) -> Result<u8, bool> { _ = b; return Ok(move(r)?); }`, nil},
		{"borrowed cleanup stays with its owner", `fn f(b: read Buffer, r: Result<u8, bool>) -> Result<u8, bool> { _ = b; return Ok(move(r)?); }`, nil},
		// T102, I5, E4, E5: return, break and continue out of a later
		// operand abandon the evaluated earlier operands as `?` does, once
		// per value; an unresolved obligation is fenced.
		{"earlier struct field across return", `struct Pair { r: Result<u8, bool>, x: u8 } fn g() -> Result<u8, bool> { return Ok(1); } fn f(flag: bool) -> Result<Pair, bool> { return Ok(Pair(r: g(), x: if flag { return Err(true) } else { 1 })); }`, []string{"RESULT.0001"}},
		{"earlier argument across two breaks", `fn g() -> Result<u8, bool> { return Ok(1); } fn use(r: Result<u8, bool>, x: u8) { match move(r) { Ok(_) => {}, Err(_) => {} } _ = x; } fn f(flag: bool) { for i in 0usize..2usize { _ = i; use(g(), if flag { if flag { break } else { break } } else { 1 }); } }`, []string{"RESULT.0001"}},
		{"earlier moved aggregate across return is fenced", `fn use(r: Option<Result<u8, bool>>, x: u8) -> u8 { match move(r) { Some(s) => { match move(s) { Ok(_) => {}, Err(_) => {} } }, None => {} } return x; } fn f(r: Option<Result<u8, bool>>, flag: bool) -> u8 { return use(move(r), if flag { return 0 } else { 1 }); }`, []string{"RESULT.0001"}}, // E31
		{"earlier Result-free argument across return", `fn use(r: Option<u8>, x: u8) -> u8 { _ = r; return x; } fn f(flag: bool) -> u8 { return use(Some(1), if flag { return 0 } else { 1 }); }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertOwnershipCodes(t, ownershipSource(t, tc.source), tc.codes)
		})
	}
}

func TestTryLoans(t *testing.T) {
	for _, tc := range []struct {
		name, source, code string
	}{
		{"Err origin", `fn f(x: View<Bytes>, y: View<Bytes>) -> Result<u8, View<Bytes>> from x { _ = x; let r: Result<u8, View<Bytes>> = Err(y); let v = move(r)?; return Ok(v); }`, "LOAN.0006"},
		{"only Err views return", `fn f(x: View<Bytes>, y: View<Bytes>, b: bool) -> Result<(), View<Bytes>> from x { let r: Result<View<Bytes>, View<Bytes>> = if b { Ok(y) } else { Err(x) }; _ = move(r)?; return Ok(()); }`, ""},
		{"Ok view survives", `fn g(a: read [u8; 1]) -> Result<View<Bytes>, bool> from a { return Ok(a[..]); } fn w(x: write u8) { x = 0; } fn f() -> Result<usize, bool> { var a = [1u8]; let v = g(a)?; w(write a[0]); return Ok(len(v)); }`, "LOAN.0001"},
		{"prior argument borrows immediately", `fn g(x: write u8) -> Result<u8, bool> { return Ok(x); } fn use(x: read u8, y: u8) -> u8 { return x + y; } fn f() -> Result<u8, bool> { var x = 1u8; return Ok(use(x, g(write x)?)); }`, "LOAN.0010"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := Loans(ownershipSource(t, tc.source))
			if tc.code == "" && len(ds) != 0 || tc.code != "" && (len(ds) != 1 || ds[0].Code != tc.code) {
				t.Fatalf("expected %q, got %+v", tc.code, ds)
			}
		})
	}
}
