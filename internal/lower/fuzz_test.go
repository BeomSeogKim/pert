package lower_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/lex"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/source"
	"pert/internal/syntax"
)

// maxFuzzLen bounds the work of one fuzz input. The checker tracks every
// element of an array, so the time of the pipeline grows with the longest
// array: the T135 seed's 1048576-element arrays took 8 s unloaded and
// failed the deadline under load (B-8). 70000 is the longest array the
// seeds need to cross the in-memory threshold of T135 (8192) and keeps
// the work of an input far below the hang deadline. The large-array
// behaviour at full size is run natively by large_arrays_native_test.go.
const maxFuzzLen = 70000

// arrayLen matches the length of an array type or repeat expression: a
// decimal literal after the semicolon of `[T; N]` and `[v; N]`.
var arrayLen = regexp.MustCompile(`(;\s*)(\d[\d_]*)`)

// boundArrays rewrites every array length above maxFuzzLen to maxFuzzLen,
// so the work of an input does not depend on how large an array it names.
func boundArrays(s string) string {
	return arrayLen.ReplaceAllStringFunc(s, func(m string) string {
		parts := arrayLen.FindStringSubmatch(m)
		n, err := strconv.ParseUint(strings.ReplaceAll(parts[2], "_", ""), 10, 64)
		if err == nil && n <= maxFuzzLen {
			return m
		}
		return parts[1] + strconv.Itoa(maxFuzzLen)
	})
}

// FuzzPipeline checks that one module's source gets an answer from every
// stage of pert check, and, when the check finds no error, from lowering
// and LLVM emission: no stage panics (D22: a panic is an internal failure)
// and the whole pipeline terminates within a deadline. The stages run in
// the order of the driver's checkProgram. Array lengths above maxFuzzLen
// are lowered to it first, so that the work of an input is bounded; the
// deadline only detects a hang and is far above the work of any seed. The seeds are every .pert file
// under a testdata directory of internal/; testdata/fuzz/FuzzPipeline holds
// the inputs that once crashed or hung a stage.
func FuzzPipeline(f *testing.F) {
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(path) != ".pert" ||
			!slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "testdata") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f.Add(string(data))
		return nil
	})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var stage atomic.Value
		stage.Store("lex")
		done := make(chan string, 1)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- fmt.Sprintf("panic in %s: %v\n%s", stage.Load(), r, debug.Stack())
				}
			}()
			runPipeline(boundArrays(s), func(name string) { stage.Store(name) })
			done <- ""
		}()
		select {
		case failure := <-done:
			if failure != "" {
				t.Fatalf("%s\ninput: %q", failure, s)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("no termination in %s on %q", stage.Load(), s)
		}
	})
}

// runPipeline runs the stages of pert check on s as module app::fuzz for
// one target, then lowers and emits it when no stage reported an error.
func runPipeline(s string, enter func(stage string)) {
	src := &source.File{Path: "app/src/fuzz.pert", Bytes: []byte(s)}
	tokens, ds := lex.Lex(src)
	enter("parse")
	file, syntactic := syntax.Parse(src, tokens)
	ds = append(ds, syntactic...)
	if failed(ds) {
		return // the driver checks no package whose front end failed
	}
	pkg := &check.Package{Name: "app"}
	module := &check.Module{Path: "app::fuzz", Package: pkg, Src: src, File: file}
	pkg.Modules = []*check.Module{module}
	prog := &check.Program{Packages: []*check.Package{pkg}}
	targets := []string{target}

	for _, step := range []struct {
		name string
		run  func(*check.Program) []diag.Occurrence
	}{
		{"Collect", check.Collect},
		{"Resolve", check.Resolve},
		{"Attributes", func(p *check.Program) []diag.Occurrence { return check.Attributes(module.File) }},
		{"DeclTypes", check.DeclTypes},
		{"Authority", check.Authority},
		{"Bodies", func(p *check.Program) []diag.Occurrence { return check.Bodies(p, 64) }},
	} {
		enter(step.name)
		ds = append(ds, step.run(prog)...)
	}
	enter("SelectTargetArms")
	unchecked := prog.SelectTargetArms(targets)
	enter("Ownership")
	own := prog.TargetFindings(ds, target)
	own = append(own, check.OwnershipTarget(prog, target)...)
	enter("Loans")
	own = append(own, check.LoansTarget(prog, target)...)
	enter("Cascades")
	ds = check.Cascades(own)
	prog.RecordCheckFailures(ds)
	enter("Noalloc")
	_, costs := check.NoallocTarget(prog, target)
	ds = append(append(ds, costs...), unchecked...)
	enter("Facts")
	check.Facts(prog, target)
	if failed(ds) {
		return
	}
	enter("lower.Module")
	lowered, err := lower.Module(prog, module, target)
	if err != nil {
		return
	}
	enter("llvm.Emit")
	llvm.Emit(lowered, target, "13.0")
}

func failed(ds []diag.Occurrence) bool {
	return slices.ContainsFunc(ds, func(d diag.Occurrence) bool {
		return d.Sev == diag.Error || d.Code == check.UnsupportedCode
	})
}

func TestBoundArrays(t *testing.T) {
	for in, want := range map[string]string{
		"[7u8; 1048576]":                "[7u8; 70000]",
		"[u8; 1_048_576]":               "[u8; 70000]",
		"[0u16; 70000]":                 "[0u16; 70000]",
		"[1u8;99999999999999999999999]": "[1u8;70000]",
		"[0u8; 16]":                     "[0u8; 16]",
		"let x = 1048576;":              "let x = 1048576;",
	} {
		if got := boundArrays(in); got != want {
			t.Errorf("boundArrays(%q) = %q, want %q", in, got, want)
		}
	}
}
