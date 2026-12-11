package check

import (
	"slices"
	"testing"
)

// E32, E31, I3 (T162): in one execution of an integer-range loop, a store
// to a[i] with i the loop binding selects a different element each
// iteration; a store that may overwrite an obligation still reports.
func TestRangeStores(t *testing.T) {
	mk := "fn mk(n: u8) -> Result<u8, u8> { if n == 0u8 { return Err(n); } return Ok(n); }\n"
	cases := []struct {
		name, src string
		want      []string
	}{
		// Only the exit abandons the stored obligations.
		{"distinct elements", "fn f() { var rs: [Option<Result<u8, u8>>; 3] = [None, None, None]; for i in 0usize..3usize { rs[i] = Some(mk(1u8)); } }", []string{"RESULT.0001"}},
		{"same element", "fn f() { var rs: [Option<Result<u8, u8>>; 3] = [None, None, None]; for i in 0usize..3usize { _ = i; rs[0usize] = Some(mk(1u8)); } }", []string{"RESULT.0001", "RESULT.0001"}},
		{"pending at entry", "fn f() { var rs: [Option<Result<u8, u8>>; 3] = [Some(mk(1u8)), None, None]; for i in 0usize..3usize { rs[i] = None; } }", []string{"RESULT.0001", "RESULT.0001"}},
		{"second store", "fn f() { var rs: [Option<Result<u8, u8>>; 3] = [None, None, None]; for i in 0usize..3usize { rs[i] = Some(mk(1u8)); rs[0usize] = None; } }", []string{"RESULT.0001", "RESULT.0001", "RESULT.0001"}},
		{"other index", "fn f(j: usize) { var rs: [Option<Result<u8, u8>>; 3] = [None, None, None]; for i in 0usize..3usize { _ = i; rs[j] = Some(mk(1u8)); } }", []string{"RESULT.0001", "RESULT.0001"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prog, ds, _ := targetProgram(t, mk+tc.src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			var got []string
			for _, d := range all {
				if d.Code != "NAME.0009" {
					got = append(got, d.Code)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("codes %v, want %v", got, tc.want)
			}
		})
	}
}
