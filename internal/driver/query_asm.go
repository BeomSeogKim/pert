package driver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/plan"
	"pert/internal/result"
)

// C15, G3, G20: disassemble a private query object for the module's
// import closure, using the target and configuration of this lookup.
func (q *queryRun) assembly(module *check.Module, at diag.Span, findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	descriptor := q.program().TargetDescriptor(q.target)
	missingMapping := func(reason string) (string, []queryRow, bool, []diag.Occurrence) {
		row := q.row(q.sel.id, at, map[string]any{
			"stage": "object_disassembly", "reason": reason, "assembly": unavailable("not_observable"),
			"instruction_ranges": unavailable("not_observable"), "inline_origins": unavailable("not_observable"),
		})
		return "unavailable", []queryRow{row}, false, findings
	}
	if !buildable(q.target) || descriptor.ObjectFormat != "macho" {
		return missingMapping("unsupported_target")
	}
	xcrun, sdk, err := nativeSDK()
	if err != nil {
		d := executionFinding(q.target, "TARGET.0004", err.Error(), diag.Error)
		q.emit = &result.Stage{Outcome: "unavailable", Artifact: unavailable("missing_prerequisite"), Reason: "missing_prerequisite"}
		return "missing_prerequisite", []queryRow{}, false, append(findings, d)
	}
	if exec.Command(xcrun, "--find", "llvm-objdump").Run() != nil {
		return missingMapping("disassembler_unavailable")
	}

	unit := &ir.Module{Path: module.Path, Target: q.target}
	var selected *ir.Func
	for _, m := range productModules(module) {
		lowered, err := lower.Module(q.program(), m, q.target)
		if err != nil {
			return missingMapping("lowering_unavailable")
		}
		unit.Funcs = append(unit.Funcs, lowered.Funcs...)
		for _, f := range lowered.Funcs {
			if f.Name == q.sel.id {
				selected = f
			}
		}
	}
	if selected == nil {
		return missingMapping("no_lowered_definition")
	}
	symbol := querySymbol(selected)
	for _, f := range unit.Funcs {
		if f != selected && !f.Extern && querySymbol(f) == symbol {
			return missingMapping("ambiguous_symbol")
		}
	}

	var minOS string
	for _, t := range q.c.plan.Targets {
		if t.ID == q.target {
			minOS = t.MinOS
			break
		}
	}
	ll, err := llvm.Emit(unit, q.target, minOS)
	if err != nil {
		return missingMapping("emission_unavailable")
	}
	// Retain one addressable copy without changing the Pert calling
	// convention. It belongs to the query object and may be optimized
	// differently from an emitted product (I17, I18).
	ll += "\n@llvm.compiler.used = appending global [1 x ptr] [ptr " + llvmQuerySymbol(symbol) + "], section \"llvm.metadata\"\n"
	work, err := os.MkdirTemp("", "pert-query-")
	if err != nil {
		return q.artifactFailure("emit", "query-object-directory", findings)
	}
	defer os.RemoveAll(work)
	const object = "query.o"
	opt := "-O0"
	if q.config == "release" {
		opt = "-O2"
	}
	flags := []string{"-target", "arm64-apple-macosx" + minOS, opt, "-mcpu=" + descriptor.CPUBaseline,
		"-isysroot", sdk, "-x", "ir", "-c", "-", "-o", object}
	cmd := exec.Command(xcrun, append([]string{"clang"}, flags...)...)
	cmd.Dir, cmd.Stdin = work, strings.NewReader(ll)
	if err := cmd.Run(); err != nil {
		return missingMapping("emission_unavailable")
	}
	encoded, err := os.ReadFile(filepath.Join(work, object))
	if err != nil {
		return q.artifactFailure("emit", "query-object-read", findings)
	}
	digest := plan.FileDigest(encoded)
	q.emit = &result.Stage{Outcome: "ok", Artifact: digest}
	cmd = exec.Command(xcrun, "llvm-objdump", "--macho", "--disassemble", "--dis-symname", "_"+symbol, object)
	cmd.Dir = work
	out, err := cmd.Output()
	if err != nil {
		return missingMapping("disassembly_unavailable")
	}
	lines, addresses := arm64Instructions(string(out), "_"+symbol)
	if len(addresses) == 0 {
		return missingMapping("no_addressed_instructions")
	}
	ranges := make([][2]uint64, 0, len(addresses))
	const instructionBytes = 4 // AArch64 instructions have fixed width.
	for _, address := range addresses {
		if len(ranges) > 0 && ranges[len(ranges)-1][1] == address {
			ranges[len(ranges)-1][1] += instructionBytes
		} else {
			ranges = append(ranges, [2]uint64{address, address + instructionBytes})
		}
	}
	row := q.row(q.sel.id, at, map[string]any{
		"stage": "object_disassembly", "symbol": "_" + symbol, "object_digest": digest,
		"address_space": "object_text", "assembly": strings.Join(lines, "\n"),
		"instruction_ranges": ranges, "inline_origins": unavailable("not_observable"),
		"inline_origins_reason": "object_has_no_inline_debug_mapping",
	})
	return "answered", []queryRow{row}, true, findings
}

func querySymbol(fn *ir.Func) string {
	if fn.Exported != "" {
		return fn.Exported
	}
	return fn.Name
}

func llvmQuerySymbol(name string) string {
	var b strings.Builder
	b.WriteString(`@"`)
	for _, c := range []byte(name) {
		if c < 32 || c > 126 || c == '"' || c == '\\' {
			fmt.Fprintf(&b, "\\%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func arm64Instructions(disassembly, symbol string) ([]string, []uint64) {
	var lines []string
	var addresses []uint64
	found := false
	for _, line := range strings.Split(disassembly, "\n") {
		if !found {
			found = line == symbol+":"
			continue
		}
		text := strings.TrimSpace(line)
		address, _, ok := strings.Cut(text, ":")
		if !ok {
			continue
		}
		offset, err := strconv.ParseUint(address, 16, 64)
		if err == nil {
			lines = append(lines, text)
			addresses = append(addresses, offset)
		}
	}
	return lines, addresses
}

// D22: failure to manage a query object is a tool failure, independent
// of the function's evidence or the installed native SDK.
func (q *queryRun) artifactFailure(stage, fingerprint string, findings []diag.Occurrence) (string, []queryRow, bool, []diag.Occurrence) {
	q.failure = executionFailure("query", q.args, stage, fingerprint, q.target)
	d := executionFinding(q.target, "TOOL.0011", "Cannot manage the query object.", diag.Error)
	return "internal_failure", []queryRow{}, false, append(findings, d)
}
