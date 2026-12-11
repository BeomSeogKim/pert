package driver

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"pert/internal/diag"
	"pert/internal/interp"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/plan"
	"pert/internal/syntax"
	"pert/internal/types"
)

const referenceDir = "testdata/reference-interpreter"

const (
	referenceDecode    = "app::codec::hot::decode"
	referenceDecodeABI = "app::os::decoder_abi::decode_c"
	referenceObserve   = "fixture::arithmetic::observe"
	referenceCases     = "fixture::cases::"
)

type referenceCase struct {
	name string
	args []string
	want string
	trap *interp.Trap
}

// arithmeticRow is one "// case NAME X Y -> RESULT" line of a module under
// testdata/reference-interpreter/src/cases: the module's entry runs with x
// and y and returns the i64 RESULT or traps with the kind RESULT.
type arithmeticRow struct {
	module, name string
	x, y, want   int64
	trap         string
}

// I20, I22, I23: execute the actual checked milestone IR and compare its
// typed observations with the corresponding native children. The extra
// arithmetic inputs exercise traps and effects the decoder cannot reach;
// each lives in its own module under src/cases with its expected rows.
func TestReferenceInterpreter(t *testing.T) {
	module, cases, entry, minOS, rows := referenceMilestone(t)
	cases = append(cases, referenceDecodeCases(t, module)...)
	cases = append(cases, referenceArithmeticCases(t, module, rows)...)

	t.Run("native", func(t *testing.T) {
		if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
			t.Skip("native differential execution is unavailable without an arm64 macOS runner")
		}
		xcrun, err := exec.LookPath("xcrun")
		if err != nil {
			t.Skip("native differential execution is unavailable without xcrun")
		}
		ll, err := llvm.Emit(module, module.Target, minOS)
		if err != nil {
			t.Fatal(err)
		}
		for _, config := range []struct{ name, opt string }{{"debug", "-O0"}, {"release", "-O2"}} {
			t.Run(config.name, func(t *testing.T) {
				exe := buildReferenceHarness(t, xcrun, minOS, ll, entry, config.opt)
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						tc.compareNative(t, exe, ll)
					})
				}
			})
		}
	})
}

func referenceMilestone(t *testing.T) (*ir.Module, []referenceCase, string, string, []arithmeticRow) {
	t.Helper()
	dir := copyBuildMilestone(t, "clean")
	run := checkRun{dir: dir, fs: os.DirFS(dir), elapsed: make(map[string]float64), missingPins: make(map[string]bool)}
	if outcome, findings := run.run(); outcome != "satisfied" {
		t.Fatalf("milestone check: %s: %v", outcome, findings)
	}
	target := run.plan.Targets[0]
	tests, ds := selectTests(run.plan, run.program, nil)
	if len(ds) != 0 || len(tests) == 0 {
		t.Fatalf("select milestone tests: %v", ds)
	}
	selected := make(map[*syntax.FnDecl]bool)
	for _, test := range tests {
		selected[test.fn] = true
	}
	module := &ir.Module{Path: run.plan.Package, Target: target.ID}
	for _, checked := range run.program.Packages[0].Modules {
		m, err := lower.TestModule(run.program, checked, target.ID, selected)
		if err != nil {
			t.Fatal(err)
		}
		module.Funcs = append(module.Funcs, m.Funcs...)
	}

	harness, err := os.ReadFile(filepath.Join(referenceDir, "harness.c"))
	if err != nil {
		t.Fatal(err)
	}
	var entry strings.Builder
	entry.Write(harness)
	var cases []referenceCase
	for i, test := range tests {
		result := interp.Run(module, test.id, nil, nil)
		requireReferenceResult(t, test.id, result, test.trap)
		tc := referenceCase{name: test.fn.Name.Name, args: []string{"test", strconv.Itoa(i)}, trap: result.Trap}
		if result.Trap == nil {
			if result.Value.Type != types.Typ[types.Unit] {
				t.Fatalf("%s: want unit, got %v", test.id, result.Value)
			}
			tc.want = "return ()\n"
		}
		cases = append(cases, tc)
		symbol := fmt.Sprintf("fixture_test_%d", i)
		referenceFunction(t, module, test.id).Exported = symbol
		fmt.Fprintf(&entry, "extern void %s(void);\n", symbol)
	}
	entry.WriteString("static bool run_milestone_test(size_t index) {\n    switch (index) {\n")
	for i := range tests {
		fmt.Fprintf(&entry, "    case %d: fixture_test_%d(); return true;\n", i, i)
	}
	entry.WriteString("    default: return false;\n    }\n}\n")

	extra := checkRun{fs: os.DirFS(referenceDir), elapsed: make(map[string]float64),
		plan: &plan.Plan{Package: "fixture", SourceRoot: "src"}}
	program, findings, _ := extra.checkSources([]string{target.ID}, nil)
	if hasError(findings) {
		t.Fatalf("arithmetic fixture: %v", findings)
	}
	var rows []arithmeticRow
	entry.WriteString("static bool run_arithmetic_case(const char *name, int64_t x, int64_t y, int64_t *out) {\n")
	for _, checked := range program.Packages[0].Modules {
		m, err := lower.Module(program, checked, target.ID)
		if err != nil {
			t.Fatal(err)
		}
		module.Funcs = append(module.Funcs, m.Funcs...)
		name, ok := strings.CutPrefix(checked.Path, referenceCases)
		if !ok {
			continue
		}
		symbol := "fixture_case_" + name
		referenceFunction(t, module, checked.Path+"::entry").Exported = symbol
		fmt.Fprintf(&entry, "    extern int64_t %s(int64_t, int64_t);\n", symbol)
		fmt.Fprintf(&entry, "    if (strcmp(name, \"%s\") == 0) { *out = %s(x, y); return true; }\n", name, symbol)
		caseRows := arithmeticRows(t, checked.Path, name, checked.Src.Bytes)
		if len(caseRows) == 0 {
			t.Fatalf("%s: no case rows", checked.Path)
		}
		rows = append(rows, caseRows...)
	}
	entry.WriteString("    return false;\n}\n")
	return module, cases, entry.String(), target.MinOS, rows
}

// arithmeticRows reads the case rows of one module of src/cases.
func arithmeticRows(t *testing.T, path, module string, src []byte) []arithmeticRow {
	t.Helper()
	var rows []arithmeticRow
	for _, line := range strings.Split(string(src), "\n") {
		spec, ok := strings.CutPrefix(line, "// case ")
		if !ok {
			continue
		}
		f := strings.Fields(spec)
		if len(f) != 5 || f[3] != "->" {
			t.Fatalf("%s: malformed case row %q", path, line)
		}
		row := arithmeticRow{module: module, name: f[0]}
		var err error
		if row.x, err = strconv.ParseInt(f[1], 10, 64); err != nil {
			t.Fatalf("%s: %q: %v", path, line, err)
		}
		if row.y, err = strconv.ParseInt(f[2], 10, 64); err != nil {
			t.Fatalf("%s: %q: %v", path, line, err)
		}
		if row.want, err = strconv.ParseInt(f[4], 10, 64); err != nil {
			row.trap = f[4]
		}
		rows = append(rows, row)
	}
	return rows
}

func referenceFunction(t *testing.T, m *ir.Module, name string) *ir.Func {
	t.Helper()
	for _, fn := range m.Funcs {
		if fn.Name == name {
			return fn
		}
	}
	t.Fatalf("missing IR function %s", name)
	return nil
}

func requireReferenceResult(t *testing.T, name string, result interp.Result, kind string) {
	t.Helper()
	if result.Unavailable != "" {
		t.Fatalf("%s: interpreter unavailable: %s", name, result.Unavailable)
	}
	if kind == "" && result.Trap == nil || result.Trap != nil && result.Trap.Kind == kind {
		return
	}
	t.Fatalf("%s: trap = %v, want %q", name, result.Trap, kind)
}

func referenceDecodeCases(t *testing.T, m *ir.Module) []referenceCase {
	t.Helper()
	decoder := referenceFunction(t, m, referenceDecode)
	abi := referenceFunction(t, m, referenceDecodeABI)
	var cases []referenceCase
	for _, input := range []struct {
		name, hex string
		limit     uint32
		status    uint64
		payload   string
	}{
		{"null-header", "null", 16, 1, ""},
		{"empty-header", "", 16, 1, ""},
		{"short-header", "000000", 16, 1, ""},
		{"short-payload", "000000022a", 16, 1, ""},
		{"oversized-before-short-payload", "ffffffff", 16, 2, ""},
		{"largest-length-within-limit", "ffffffff", math.MaxUint32, 1, ""},
		{"zero-length", "00000000", 0, 0, ""},
		{"one-byte", "000000012a", 1, 0, "2a"},
		{"trailing-bytes", "0000000380ff0042", 3, 0, "80ff00"},
	} {
		encoded := input.hex
		var data []byte
		var address interp.Address
		if encoded != "null" {
			var err error
			data, err = hex.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			address = interp.Address{Region: interp.NewRegion(append([]byte{0}, data...)), Offset: 1}
		}
		limit := interp.Value{Type: decoder.Params[1].Type, Bits: uint64(input.limit)}
		result := interp.Run(m, decoder.Name, []interp.Value{
			{Type: decoder.Params[0].Type, Address: address, Length: uint64(len(data))}, limit,
		}, nil)
		requireReferenceResult(t, input.name, result, "")
		if !types.Identical(result.Value.Type, decoder.Result) || result.Value.Payload == nil || len(result.Observations) != 0 {
			t.Fatalf("%s: unexpected decode result: %+v", input.name, result)
		}
		payload := result.Value.Payload
		want := ""
		switch result.Value.Tag {
		case 0:
			p := payload.Address
			if input.status != 0 || p.Region != address.Region || p.Region == nil ||
				p.Offset != address.Offset+4 || p.Offset+payload.Length > uint64(len(data)+1) {
				t.Fatalf("%s: invalid successful view: %+v", input.name, payload)
			}
			content := hex.EncodeToString(p.Region.Bytes()[p.Offset : p.Offset+payload.Length])
			if content != input.payload {
				t.Fatalf("%s: view contents %s, want %s", input.name, content, input.payload)
			}
			want = fmt.Sprintf("decode Ok View<Bytes> input %d %d %s\n", p.Offset, payload.Length, content)
		case 1:
			if input.status == 0 || uint64(payload.Tag+1) != input.status {
				t.Fatalf("%s: wrong DecodeError: %+v", input.name, payload)
			}
			want = fmt.Sprintf("decode Err DecodeError %d\n", payload.Tag)
		default:
			t.Fatalf("%s: unexpected Result tag %d", input.name, result.Value.Tag)
		}

		const sentinel = 0x1122334455667788
		initialLength := binary.LittleEndian.AppendUint64(nil, sentinel)
		initialPointer := interp.Address{Region: interp.NewRegion([]byte{0})}
		out, outLength := interp.NewPointerCell(initialPointer), interp.NewRegion(initialLength)
		foreign := interp.Run(m, abi.Name, []interp.Value{
			{Type: abi.Params[0].Type, Address: address},
			{Type: abi.Params[1].Type, Bits: uint64(len(data))},
			limit,
			{Type: abi.Params[3].Type, Address: interp.Address{Region: out}},
			{Type: abi.Params[4].Type, Address: interp.Address{Region: outLength}},
		}, nil)
		requireReferenceResult(t, input.name+"/abi", foreign, "")
		if foreign.Value.Type != types.Typ[types.U8] || foreign.Value.Bits != input.status || len(foreign.Observations) != 0 {
			t.Fatalf("%s: wrong ABI result: %+v", input.name, foreign)
		}
		p, hasPointer := out.PointerAt(0)
		n := binary.LittleEndian.Uint64(outLength.Bytes())
		if !hasPointer || input.status == 0 && (p != payload.Address || n != payload.Length) ||
			input.status != 0 && (p != initialPointer || n != sentinel) {
			t.Fatalf("%s: wrong ABI out cells: %v %v %d", input.name, p, hasPointer, n)
		}
		cases = append(cases, referenceCase{name: input.name,
			args: []string{"decode", encoded, strconv.FormatUint(uint64(input.limit), 10)},
			want: fmt.Sprintf("status u8 %d\n%s", foreign.Value.Bits, want)})
	}
	return cases
}

// referenceArithmeticCases runs the entry of every case row. The entry
// observes effect 1 before the operation and effect 2 after it, then
// asserts and observes cleanup 3, so a trap of the operation leaves
// effect 1 and a failed assertion effects 1 and 2.
func referenceArithmeticCases(t *testing.T, m *ir.Module, rows []arithmeticRow) []referenceCase {
	t.Helper()
	doubles := map[string]interp.Double{
		referenceObserve: func(args []interp.Value) (interp.Value, []interp.Observation) {
			kind := "effect"
			if args[0].Bits == 3 {
				kind = "cleanup"
			}
			event := interp.Observation{Kind: kind, Detail: strconv.FormatUint(args[0].Bits, 10)}
			return interp.Value{Type: types.Typ[types.Unit]}, []interp.Observation{event}
		},
	}
	var cases []referenceCase
	names := make(map[string]bool)
	for _, row := range rows {
		if names[row.name] {
			t.Fatalf("case %s is defined twice", row.name)
		}
		names[row.name] = true
		fn := referenceFunction(t, m, referenceCases+row.module+"::entry")
		effects := "effect 1\neffect 2\ncleanup 3\n"
		switch row.trap {
		case "":
		case "assert_failed":
			effects = "effect 1\neffect 2\n"
		default:
			effects = "effect 1\n"
		}
		args := []interp.Value{
			{Type: fn.Params[0].Type, Bits: uint64(row.x)},
			{Type: fn.Params[1].Type, Bits: uint64(row.y)},
		}
		result := interp.Run(m, fn.Name, args, doubles)
		requireReferenceResult(t, row.name, result, row.trap)
		var observed strings.Builder
		for _, event := range result.Observations {
			fmt.Fprintf(&observed, "%s %s\n", event.Kind, event.Detail)
		}
		if observed.String() != effects {
			t.Fatalf("%s: observations %q, want %q", row.name, observed.String(), effects)
		}
		if result.Trap == nil {
			if result.Value.Type != types.Typ[types.I64] || result.Value.Bits != uint64(row.want) {
				t.Fatalf("%s: returned %+v, want i64 %d", row.name, result.Value, row.want)
			}
			fmt.Fprintf(&observed, "return i64 %016x\n", result.Value.Bits)
		}
		cases = append(cases, referenceCase{name: row.name, args: []string{"arithmetic",
			row.module, strconv.FormatInt(row.x, 10), strconv.FormatInt(row.y, 10)},
			want: observed.String(), trap: result.Trap})
	}
	fn := referenceFunction(t, m, referenceCases+rows[0].module+"::entry")
	missing := interp.Run(m, fn.Name, []interp.Value{{Type: fn.Params[0].Type}, {Type: fn.Params[1].Type}}, nil)
	if !strings.Contains(missing.Unavailable, "no test double for foreign call "+referenceObserve) ||
		missing.Trap != nil || missing.Value.Type != nil || len(missing.Observations) != 0 {
		t.Fatalf("missing observation double must make the run unavailable: %+v", missing)
	}
	return cases
}

func buildReferenceHarness(t *testing.T, xcrun, minOS, ll, entry, opt string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"fixture.ll": ll, "entry.c": entry} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(xcrun, "clang", "-target", "arm64-apple-macosx"+minOS, opt, "fixture.ll", "entry.c", "-o", "fixture")
	cmd.Dir = dir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native fixture build: %v\n%s", err, output)
	}
	return filepath.Join(dir, "fixture")
}

func (tc referenceCase) compareNative(t *testing.T, exe, ll string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, exe, tc.args...)
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if got := string(stdout); got != tc.want {
		t.Errorf("native observations %q, interpreter %q", got, tc.want)
	}
	if tc.trap == nil {
		if err != nil || stderr.Len() != 0 {
			t.Fatalf("native return: %v\n%s", err, stderr.String())
		}
		return
	}
	if exit, ok := err.(*exec.ExitError); !ok || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGABRT {
		t.Fatalf("native trap did not terminate through SIGABRT: %v\n%s", err, stderr.String())
	}
	runner := testRun{ll: ll}
	trap := runner.trapEvidence(stderr.Bytes())
	site := tc.trap.Site
	if trap == nil || site.File == nil {
		t.Fatalf("missing trap evidence: native %q, interpreter %+v", stderr.String(), tc.trap)
	}
	span, ok := trap.Span.(diag.Span)
	if !ok || trap.Kind != tc.trap.Kind || span.Path != site.File.Path || span.Start != site.Start || span.End != site.End ||
		bytes.Count(stderr.Bytes(), []byte("pert-trap ")) != 1 {
		t.Fatalf("native trap %s, interpreter %s [%d,%d): %s", stderr.String(),
			tc.trap.Kind, site.Start, site.End, site.File.Path)
	}
}
