package driver

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pert/internal/golden"
)

var fmtTextTimes = regexp.MustCompile(`(?m)(^time\tstage="[^"]+"\tms=).+$`)

func TestFmtCommandGoldens(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "pert")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/pert").CombinedOutput(); err != nil {
		t.Fatalf("build pert: %v\n%s", err, out)
	}
	const canonical = "fn canonical() {}\n"
	const dirty = "fn  messy(){\n  x;\n\n  //~ SYN.0001 ^\"x\"..\n}\n"
	const fixed = "fn messy() {\n    x;\n    //~ SYN.0001 ^\"x\"..\n}\n"
	const marked = "fn bad( x\r\n\t//~ SYN.0001 \"x\"\r\n"
	const program = `{"schema":"1.0","package":"app","targets":[{"id":"aarch64-apple-darwin"}],"toolchain":"test","fixtures":{"example":{"pass":"fixtures/pass","fail":"fixtures/fail","witness":"example"}},"dependencies":{"dep":{"path":"src/dep"}}}`

	for _, tc := range []struct {
		name  string
		args  []string
		files map[string]string
		wrote map[string]string
		exit  int
	}{
		{
			name: "default", args: []string{"--check"},
			files: map[string]string{
				"build.plan.json": program, "src/a.pert": canonical, "src/b.pert": marked,
				"fixtures/pass/src/a.pert": dirty, "fixtures/fail/src/a.pert": marked, "src/dep/src/a.pert": dirty,
			},
		},
		{
			name: "check", args: []string{"--check", "fixture/b.pert", "./a.pert", "marked.pert", "a.pert"},
			files: map[string]string{"a.pert": canonical, "fixture/b.pert": dirty, "marked.pert": marked}, exit: 1,
		},
		{
			name: "write", args: []string{"fixture/b.pert", "a.pert", "marked.pert"},
			files: map[string]string{"a.pert": canonical, "fixture/b.pert": dirty, "marked.pert": marked, "other.pert": dirty},
			wrote: map[string]string{"fixture/b.pert": fixed},
		},
		{
			name: "syntax", args: []string{"--check", "b.pert", "bad.pert", "marked.pert"},
			files: map[string]string{"b.pert": dirty, "bad.pert": "fn bad( {\n", "marked.pert": marked}, exit: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, ext := range []string{"txt", "json"} {
				t.Run(ext, func(t *testing.T) {
					dir := t.TempDir()
					for name, content := range tc.files {
						file := filepath.Join(dir, name)
						if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(file, []byte(content), 0o640); err != nil {
							t.Fatal(err)
						}
					}
					args := append([]string{"fmt"}, tc.args...)
					if ext == "json" {
						args = append(args, "--json")
					}
					cmd := exec.Command(bin, args...)
					cmd.Dir = dir
					out, err := cmd.Output()
					exit := 0
					if err != nil {
						var failure *exec.ExitError
						if !errors.As(err, &failure) || len(failure.Stderr) != 0 {
							t.Fatalf("pert %v: %v\n%s", args, err, out)
						}
						exit = failure.ExitCode()
					}
					if exit != tc.exit {
						t.Fatalf("exit %d, want %d\n%s", exit, tc.exit, out)
					}
					golden.Check(t, filepath.Join("testdata", "fmt", tc.name+"."+ext), stableFmtDurations(t, out, ext))
					for name, want := range tc.files {
						if changed, ok := tc.wrote[name]; ok {
							want = changed
						}
						file := filepath.Join(dir, name)
						got, err := os.ReadFile(file)
						if err != nil || string(got) != want {
							t.Fatalf("%s has %q, want %q: %v", name, got, want, err)
						}
						if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o640 {
							t.Fatalf("%s mode changed: %v %v", name, info, err)
						}
					}
				})
			}
		})
	}
}

func stableFmtDurations(t *testing.T, out []byte, ext string) []byte {
	t.Helper()
	if ext == "txt" {
		return fmtTextTimes.ReplaceAll(out, []byte("${1}0"))
	}
	prefix, _, ok := strings.Cut(string(out), `"elapsed_ms":`)
	var envelope struct {
		Elapsed map[string]float64 `json:"elapsed_ms"`
	}
	if err := json.Unmarshal(out, &envelope); err != nil || !ok || len(envelope.Elapsed) == 0 {
		t.Fatalf("invalid envelope: %s: %v", out, err)
	}
	for stage, ms := range envelope.Elapsed {
		if ms < 0 {
			t.Fatalf("%s duration is negative: %g", stage, ms)
		}
		envelope.Elapsed[stage] = 0
	}
	times, err := json.Marshal(envelope.Elapsed)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(prefix + `"elapsed_ms":` + string(times) + "}\n")
}
