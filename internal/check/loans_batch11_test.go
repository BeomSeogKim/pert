package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
)

// S14, O12–O14, O21, I3, I6, Q2, Q4, Q6 (VOTE11 3): a direct
// traversal loan outlasts the element binding's last RHS use. The same
// loan covers overlapping stores even with a copied scalar binder.
func TestBatch11TraversalLoans(t *testing.T) {
	const structs = "struct Cell { a: [u8; 1] } struct S { cells: [Cell; 1], n: u8 } "
	const makeS = "var s = S(cells: [Cell(a: [1u8])], n: 0u8); "
	tests := []struct {
		name, src string
		want      []string
	}{
		{"root replacement after last RHS use", structs + "fn f() { " + makeS + "for item in s.cells { s = S(cells: [Cell(a: [0u8])], n: item.a[0usize]); } }",
			[]string{"LOAN.0010@s"}},
		{"separate field", structs + "fn f() { " + makeS + "for item in s.cells { s.n = item.a[0usize]; } }",
			nil},
		{"scalar copy element store", "fn f() { var a = [1u8]; for x in a { a[0usize] = x; } }",
			[]string{"LOAN.0010@a[0usize]"}},
		{"store through a local in a nested traversal", structs + "fn f() { " + makeS + "for item in s.cells { for x in item.a { s.cells[0usize].a[0usize] = x; } } }",
			[]string{"LOAN.0010@s.cells[0usize].a[0usize]"}},
		{"scalar copy root replacement", "fn f() { var a = [1u8]; for x in a { a = [x]; } }",
			[]string{"LOAN.0010@a"}},
		{"compound element store before continue", "fn f() { var a = [1u8]; for x in a { a[0usize] += x; continue; } }",
			[]string{"LOAN.0010@a[0usize]"}},
		{"field replacement", structs + "fn f() { " + makeS + "for item in s.cells { s.cells = [Cell(a: [item.a[0usize]])]; } }",
			[]string{"LOAN.0010@s.cells"}},
		{"store after loop", "fn f() { var a = [1u8]; for x in a { _ = x; break; } a[0usize] = 2u8; }",
			nil},
		{"explicit view element store", "fn f() { var a = [1u8]; for x in a[..] { a[0usize] = x; } }",
			[]string{"LOAN.0001@a[0usize]"}},
		{"explicit view root replacement", "fn f() { var a = [1u8]; for x in a[..] { a = [x]; } }",
			[]string{"LOAN.0007@a"}},
		{"explicit view projected source", "fn f() { var a = [[1u8]]; let v = a[..]; for x in v[0usize] { a[0usize][0usize] = x; } }",
			[]string{"LOAN.0001@a[0usize][0usize]"}},
		{"explicit view outranks direct loan on replacement", "fn f() { var a = [1u8]; let v = a[..]; for x in a { a = [x]; _ = len(v); } }",
			[]string{"LOAN.0007@a"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := batch11LoanDiagnostics(t, test.src); !slices.Equal(got, test.want) {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

// S14, O13, I5, Q4 (VOTE11, VOTE12): the traversal loan remains live
// when an exclusive operand access happens in any expression context.
func TestBatch11TraversalAccessContexts(t *testing.T) {
	const prelude = `
fn set(x: write u8) -> u8 { x = 1u8; return x; }
fn set_result(x: write u8) -> Result<u8, u8> { return Ok(set(write x)); }
fn worker(x: u8) { _ = x; }
`
	tests := []struct{ name, body string }{
		{"statement", "_ = set(write a[0usize]);"},
		{"if condition", "if set(write a[0usize]) == 1u8 {}"},
		{"while condition", "while set(write a[0usize]) == 1u8 { break; }"},
		{"match subject", "match set(write a[0usize]) { _ => {} }"},
		{"lower range bound", "for _ in set(write a[0usize])..1u8 {}"},
		{"upper range bound", "for _ in 0u8..set(write a[0usize]) {}"},
		{"index", "_ = a[convert<usize>(set(write a[0usize]))];"},
		{"argument", "_ = convert<usize>(set(write a[0usize]));"},
		{"return", "return Ok(set(write a[0usize]));"},
		{"propagation", "_ = set_result(write a[0usize])?;"},
		{"spawn argument", "thread::spawn(t, worker(set(write a[0usize]))) as h { thread::join(move(h)); } else (_) {}"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			localParams, loanParams := "", "a: write [u8; 1]"
			if test.name == "spawn argument" {
				localParams = "t: read Threads"
				loanParams += ", " + localParams
			}
			for _, carrier := range []struct{ params, setup, code string }{
				{localParams, "var a = [1u8]; ", "LOAN.0010"},
				{loanParams, "", "LOAN.0008"},
			} {
				src := prelude + "fn f(" + carrier.params + ") -> Result<u8, u8> { " + carrier.setup + "for _ in a { " + test.body + " } return Ok(1u8); }"
				want := []string{carrier.code + "@write a[0usize]"}
				if got := batch11LoanDiagnostics(t, src); !slices.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			}
		})
	}
}

func batch11LoanDiagnostics(t *testing.T, src string) []string {
	t.Helper()
	prog := ownershipProgram(t, map[string]string{"app::a": src})
	bytes := prog.Packages[0].Modules[0].Src.Bytes
	var got []string
	for _, d := range Loans(prog) {
		sp := d.Span.(diag.Span)
		got = append(got, d.Code+"@"+string(bytes[sp.Start:sp.End]))
	}
	return got
}
