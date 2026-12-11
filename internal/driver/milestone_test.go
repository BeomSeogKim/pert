package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pert/internal/golden"
	"pert/internal/plan"
	"pert/internal/source"
	"pert/internal/toolchain"
)

const milestoneDir = "testdata/milestone"

// J15–J20, J22, J36: only the two owning packages have locks. Use
// -run TestMilestoneLocks -update to refresh them independently of check.
func TestMilestoneLocks(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	tc, ds := toolchain.Open(toolchain.Root("milestone"))
	if len(ds) != 0 {
		t.Fatalf("open milestone toolchain: %v", ds)
	}
	for _, name := range []string{"clean", "mutant"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(milestoneDir, name)
			planPath := filepath.Join(dir, "build.plan.json")
			data, err := os.ReadFile(planPath)
			if err != nil {
				t.Fatal(err)
			}
			p, ds := plan.Parse(&source.File{Path: "app/build.plan.json", Bytes: data})
			if len(ds) != 0 {
				t.Fatalf("parse %s: %v", planPath, ds)
			}
			lock, err := toolchain.WriteLock(p, tc, dir)
			if err != nil {
				t.Fatal(err)
			}
			golden.Check(t, filepath.Join(dir, "build.lock.json"), lock)
		})
	}
}

// milestonePolicy is the P18 identity of the milestone policy, shared by
// the clean and the mutant package.
const milestonePolicy = "sha256:23547bbada729c109dda4c7be9d2c57d65a0aab1c575f01f8691e8cb04220aae"

// P16, V14–V16, V19–V20, V25: compare check's compact text through the
// same renderer used by the command, including the fixtures' diagnostics.
// P19, P22: the --expect-policy cases add a match, a mismatch on each
// package and a malformed digest; without the option the report is
// no_baseline and the outcome is unchanged.
func TestMilestoneAcceptance(t *testing.T) {
	t.Setenv("PERT_TOOLCHAIN_ROOT", filepath.Join(milestoneDir, "toolchain"))
	other := "sha256:" + strings.Repeat("0", 64)
	for _, tc := range []struct {
		name, dir string
		args      []string
	}{
		{"clean", "clean", nil},
		{"mutant", "mutant", nil},
		{"clean-match", "clean", []string{"--expect-policy", milestonePolicy}},
		{"clean-mismatch", "clean", []string{"--expect-policy", other}},
		{"mutant-mismatch", "mutant", []string{"--config", "debug", "--expect-policy", other}},
		{"clean-malformed", "clean", []string{"--expect-policy", "sha256:" + strings.ToUpper(milestonePolicy[len("sha256:"):])}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(milestoneDir, "expected", tc.name+".txt")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			r := Check(filepath.Join(milestoneDir, tc.dir), tc.args...)
			var got bytes.Buffer
			if err := r.WriteText(&got); err != nil {
				t.Fatal(err)
			}
			if diff := milestoneDiff(milestoneRecords(string(want)), milestoneRecords(got.String())); diff != "" {
				t.Errorf("%s differs (- expected, + actual):\n%s", path, diff)
			}
		})
	}
}

// Match whole JSON strings, so message-like text inside a string cannot
// be mistaken for the msg key of a fixture diagnostic (V14, V19).
var milestoneJSONStrings = regexp.MustCompile(`"msg":"(?:[^"\\]|\\.)*"|"(?:[^"\\]|\\.)*"`)

// V3, V14, V26: retain the fields and all surrounding bytes, masking only
// diagnostic wording and observed durations. Keep the final LF significant.
func milestoneRecords(text string) []string {
	records := strings.Split(text, "\n")
	for i, record := range records {
		fields := strings.Split(record, "\t")
		tag := fields[0]
		for j := 1; j < len(fields); j++ {
			key, value, ok := strings.Cut(fields[j], "=")
			if !ok {
				continue
			}
			switch {
			case tag == "diag" && key == "msg", tag == "time" && key == "ms":
				fields[j] = key + "=*"
			case tag == "item" && key == "diagnostics":
				fields[j] = key + "=" + milestoneJSONStrings.ReplaceAllStringFunc(value, func(token string) string {
					if strings.HasPrefix(token, `"msg":`) {
						return `"msg":"*"`
					}
					return token
				})
			}
		}
		records[i] = strings.Join(fields, "\t")
	}
	return records
}

// Align equal records so one omitted record does not shift every later
// line in the diff. Both sides retain the original V25 record order.
func milestoneDiff(want, got []string) string {
	common := make([][]int, len(want)+1)
	for i := range common {
		common[i] = make([]int, len(got)+1)
	}
	for i := len(want) - 1; i >= 0; i-- {
		for j := len(got) - 1; j >= 0; j-- {
			if want[i] == got[j] {
				common[i][j] = 1 + common[i+1][j+1]
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var diff strings.Builder
	for i, j := 0, 0; i < len(want) || j < len(got); {
		switch {
		case i < len(want) && j < len(got) && want[i] == got[j]:
			i++
			j++
		case j == len(got) || i < len(want) && common[i+1][j] >= common[i][j+1]:
			diff.WriteString("- " + want[i] + "\n")
			i++
		default:
			diff.WriteString("+ " + got[j] + "\n")
			j++
		}
	}
	return diff.String()
}
