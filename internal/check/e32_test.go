package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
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

// E32, I3: two stores in one iteration can select the same element;
// stores in different iterations cannot. E4, E5, E31: report each actual
// overwrite and any obligation still possible at normal exit.
func TestRangeStoreSites(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []int
	}{
		{"same element in one iteration", "rs[i] = Some(Ok(1u8));\n(rs)[(i)] = None; // error", []int{5}},
		{"range and constant element", "rs[i] = Some(Ok(1u8));\nrs[0usize] = None; // error", []int{5, 7}},
		{"constant then range element", "rs[0usize] = Some(Ok(1u8)); // error\nrs[i] = None; // error", []int{4, 5, 7}},
		{"exclusive statement arms", "if flag {\nrs[i] = Some(Ok(1u8));\n} else {\nrs[i] = None;\n}", []int{10}},
		{"store before branch", "rs[i] = Some(Ok(1u8));\nif flag {\nrs[i] = None; // error\n} else {\nrs[i] = None; // error\n}", []int{6, 8}},
		{"store after branch", "if flag {\nrs[i] = Some(Ok(1u8));\n}\nrs[i] = None; // error", []int{7}},
		{"continue before clear", "rs[i] = Some(Ok(1u8));\nif flag { continue; }\nrs[i] = None; // error", []int{6, 8}},
		{"break before clear", "rs[i] = Some(Ok(1u8));\nif flag { break; }\nrs[i] = None; // error", []int{6, 8}},
		{"return before clear", "rs[i] = Some(Ok(1u8));\nif flag { return; } // error\nrs[i] = None; // error", []int{5, 6}},
		{"inner range reuses outer element", "for j in 0usize..2usize {\n_ = j;\nrs[i] = Some(Ok(1u8)); // error\n}", []int{6, 9}},
		{"inner while reuses outer element", "while flag {\nrs[i] = Some(Ok(1u8)); // error\n}", []int{5, 8}},
		{"exclusive arms transfer", "if flag { rs[i] = Some(Ok(1u8)); } else { rs[i] = Some(Err(1u8)); }", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, exit := "", ""
			if tc.name == "exclusive arms transfer" {
				result, exit = " -> [Option<Result<u8, u8>>; 3]", "return move(rs);\n"
			}
			src := fmt.Sprintf("fn f(flag: bool)%s {\nvar rs: [Option<Result<u8, u8>>; 3] = [None, None, None];\nfor i in 0usize..3usize {\n%s\n}\n%s}\n", result, tc.body, exit)
			prog, ds, _ := targetProgram(t, src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			var got []int
			for _, d := range all {
				switch d.Code {
				case "RESULT.0001":
					got = append(got, 1+strings.Count(src[:d.Span.(diag.Span).Start], "\n"))
				case "NAME.0009":
				default:
					t.Errorf("unexpected diagnostic %s at %s: %s", d.Code, d.At, d.Msg)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("RESULT.0001 at lines %v, want %v", got, tc.want)
			}
		})
	}
}

// E32, I3: a field or an element of a fixed array can also be the array
// place that the range binding indexes.
func TestProjectedRangeStores(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      int
	}{
		{"field", `struct Holder { rs: [Option<Result<u8, u8>>; 3] }
fn f() {
    var h = Holder(rs: [None, None, None]);
    for i in 0usize..3usize {
        h.rs[i] = Some(Ok(1u8));
        h.rs[i] = None;
    }
}`, 1},
		{"constant array projection", `fn f() {
    var rs: [[Option<Result<u8, u8>>; 3]; 2] = [[None, None, None], [None, None, None]];
    for i in 0usize..3usize {
        rs[0usize][i] = Some(Ok(1u8));
        rs[0usize][i] = None;
    }
}`, 1},
		{"computed array projection", `fn f(j: usize) -> [[Option<Result<u8, u8>>; 3]; 2] {
    var rs: [[Option<Result<u8, u8>>; 3]; 2] = [[None, None, None], [None, None, None]];
    for i in 0usize..3usize {
        rs[j][i] = Some(Ok(1u8));
    }
    return move(rs);
}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prog, ds, _ := targetProgram(t, tc.src, macTarget)
			all := append(prog.TargetFindings(ds, macTarget), OwnershipTarget(prog, macTarget)...)
			got := 0
			for _, d := range all {
				if d.Code == "RESULT.0001" {
					got++
				} else {
					t.Errorf("unexpected diagnostic %s at %s: %s", d.Code, d.At, d.Msg)
				}
			}
			if got != tc.want {
				t.Errorf("%d RESULT.0001 diagnostics, want %d", got, tc.want)
			}
		})
	}
}
