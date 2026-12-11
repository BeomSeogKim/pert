package driver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"pert/internal/check"
	"pert/internal/diag"
	"pert/internal/ir"
	"pert/internal/llvm"
	"pert/internal/lower"
	"pert/internal/plan"
	"pert/internal/result"
	"pert/internal/targetfile"
)

const darwinARM64 = "aarch64-apple-darwin"

// G3: stage 0 builds for arm64 macOS only; every other v0 target is a
// specification and check target.
func buildable(target string) bool { return target == darwinARM64 }

// buildProduct runs the later stages of one product and returns its A25
// record when its link is ok (V31), or the occurrence that stopped it.
func (c *checkRun) buildProduct(prog *check.Program, target plan.Target, product plan.Product, config string, stages *result.Stages) (*result.Product, *diag.Occurrence) {
	fail := func(stage *result.Stage, code, msg string) (*result.Product, *diag.Occurrence) {
		reason := "not_observable"
		stage.Outcome = "failed"
		if code == "TARGET.0004" {
			reason = "missing_prerequisite"
			stage.Outcome, stage.Reason = "unavailable", reason
		}
		stage.Artifact = unavailable(reason)
		return nil, &diag.Occurrence{Target: target.ID, Code: code, Sev: diag.Error, Span: unavailable(reason), Msg: msg}
	}
	if !buildable(target.ID) || prog.TargetDescriptor(target.ID).ObjectFormat != "macho" || product.Kind != "static_library" {
		return fail(&stages.Emit, "TARGET.0006", fmt.Sprintf("Cannot build %s product %q for %s.", product.Kind, product.Name, target.ID))
	}
	// G13, G20: a native prerequisite is independent of the checked inputs.
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		return fail(&stages.Emit, "TARGET.0004", "Cannot locate xcrun for the macOS SDK.")
	}
	sdkOutput, err := exec.Command(xcrun, "--sdk", "macosx", "--show-sdk-path").Output()
	if err != nil {
		return fail(&stages.Emit, "TARGET.0004", "Cannot locate the macOS SDK with xcrun.")
	}
	sdk := strings.TrimSpace(string(sdkOutput))
	if info, err := os.Stat(sdk); err != nil || !info.IsDir() {
		return fail(&stages.Emit, "TARGET.0004", "The macOS SDK directory is unavailable.")
	}
	if err := exec.Command(xcrun, "--find", "clang").Run(); err != nil {
		return fail(&stages.Emit, "TARGET.0004", "Cannot locate clang with xcrun.")
	}

	// Q-I, G23: use private intermediates and publish the archive only once
	// it is complete. A concurrent build never reads another build's objects.
	output := filepath.Join(c.dir, "build", target.ID, config)
	objects := filepath.Join(output, "obj")
	if err := os.MkdirAll(objects, 0o755); err != nil {
		return fail(&stages.Emit, "TARGET.0007", fmt.Sprintf("Cannot create object directory for %q: %v", product.Name, err))
	}
	work, err := os.MkdirTemp(objects, product.Name+"-")
	if err != nil {
		return fail(&stages.Emit, "TARGET.0007", fmt.Sprintf("Cannot stage objects for %q: %v", product.Name, err))
	}
	defer os.RemoveAll(work)

	emitDone := c.measure("emit")
	code, digest, record, err := emitObject(prog, product, target, config, xcrun, sdk, work)
	emitDone()
	if err != nil {
		return fail(&stages.Emit, code, err.Error())
	}
	stages.Emit = result.Stage{Outcome: "ok", Artifact: digest}

	defer c.measure("link")()
	if err := exec.Command(xcrun, "--find", "ar").Run(); err != nil {
		return fail(&stages.Link, "TARGET.0004", "Cannot locate ar with xcrun.")
	}
	archive := "lib" + product.Name + ".a"
	if err := archiveObjects(xcrun, work, archive, []string{product.Name + ".o"}); err != nil {
		return fail(&stages.Link, "TARGET.0007", err.Error())
	}
	path := filepath.Join(work, archive)
	data, err := os.ReadFile(path)
	if err != nil {
		return fail(&stages.Link, "TARGET.0007", fmt.Sprintf("Cannot read %s: %v", archive, err))
	}
	if err := os.Rename(path, filepath.Join(output, archive)); err != nil {
		return fail(&stages.Link, "TARGET.0007", fmt.Sprintf("Cannot publish %s: %v", archive, err))
	}
	stages.Link = result.Stage{Outcome: "ok", Artifact: plan.FileDigest(data)}
	stages.Exec = result.Stage{Outcome: "not_requested", Artifact: unavailable("not_requested")}
	// A25, V31: the path is relative to the root plan directory.
	record.Target, record.Product = target.ID, product.Name
	record.Path = "build/" + target.ID + "/" + config + "/" + archive
	record.Digest = plan.FileDigest(data)
	return record, nil
}

// emitObject writes the product's object and returns its digest and the A25
// record of what it exports and imports.
func emitObject(prog *check.Program, product plan.Product, target plan.Target, config, xcrun, sdk, work string) (code, digest string, record *result.Product, err error) {
	// A18: lower the import closure separately, then emit a single LLVM
	// unit so Pert calls can resolve while their definitions stay internal.
	native := &ir.Module{Path: product.Entry, Target: target.ID}
	exports := make(map[string]bool)
	for _, module := range productModules(moduleByPath(prog, product.Entry)) {
		lowered, err := lower.Module(prog, module, target.ID)
		if err != nil {
			return "TARGET.0007", "", nil, err
		}
		for _, fn := range lowered.Funcs {
			if fn.Exported == "" {
				continue
			}
			if exports[fn.Exported] {
				return "ABI.0005", "", nil, fmt.Errorf("duplicate external definition %q", fn.Exported)
			}
			exports[fn.Exported] = true
		}
		native.Funcs = append(native.Funcs, lowered.Funcs...)
	}
	ll, err := llvm.Emit(native, target.ID, target.MinOS)
	if err != nil {
		return "TARGET.0007", "", nil, err
	}
	llvmFile, object := product.Name+".ll", product.Name+".o"
	if err := os.WriteFile(filepath.Join(work, llvmFile), []byte(ll), 0o644); err != nil {
		return "TARGET.0007", "", nil, err
	}
	// G20, G23, G24: use stable relative inputs and the target's default
	// CPU baseline. No debug information is requested in either configuration.
	opt := "-O0"
	if config == "release" {
		opt = "-O2"
	}
	absWork, err := filepath.Abs(work)
	if err != nil {
		return "TARGET.0007", "", nil, err
	}
	descriptor := prog.TargetDescriptor(target.ID)
	cmd := exec.Command(xcrun, "clang", "-target", "arm64-apple-macosx"+target.MinOS,
		"-c", opt, "-mcpu="+descriptor.CPUBaseline, "-isysroot", sdk, "-ffile-prefix-map="+absWork+"=.", llvmFile, "-o", object)
	cmd.Dir = work
	if output, err := cmd.CombinedOutput(); err != nil {
		return "TARGET.0007", "", nil, fmt.Errorf("clang: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	data, err := os.ReadFile(filepath.Join(work, object))
	if err != nil {
		return "TARGET.0007", "", nil, err
	}
	record, err = objectRecord(xcrun, filepath.Join(work, object), exports, ll, descriptor)
	if err != nil {
		return "TARGET.0007", "", nil, err
	}
	return "", plan.FileDigest(data), record, nil
}

// A25: the external symbols are the @export names (A18). Every function
// the LLVM module declares, the trap helper's write and abort (E12) and
// extern declarations, is resolved against the system library, the only
// native library stage 0 uses; an undefined symbol of the object that the
// module does not declare was introduced by code generation and is a
// compiler helper.
func objectRecord(xcrun, object string, exports map[string]bool, ll string, descriptor targetfile.Descriptor) (*result.Product, error) {
	output, err := exec.Command(xcrun, "nm", "-u", "-j", object).Output()
	if err != nil {
		return nil, fmt.Errorf("nm: %w", err)
	}
	declared := make(map[string]bool)
	for _, line := range strings.Split(ll, "\n") {
		if rest, ok := strings.CutPrefix(line, "declare "); ok {
			if _, name, ok := strings.Cut(rest, " @"); ok {
				name, _, _ = strings.Cut(name, "(")
				if !strings.HasPrefix(name, "llvm.") {
					declared[strings.Trim(name, `"`)] = true
				}
			}
		}
	}
	record := &result.Product{ABI: strings.ToLower(descriptor.ABI), ExternalSymbols: []string{}, NativeLibraries: []string{}, CompilerHelpers: []string{}}
	for name := range exports {
		record.ExternalSymbols = append(record.ExternalSymbols, name)
	}
	slices.Sort(record.ExternalSymbols)
	if len(declared) != 0 {
		record.NativeLibraries = append(record.NativeLibraries, descriptor.SystemLibrary)
	}
	for _, symbol := range strings.Fields(string(output)) {
		// Mach-O prefixes C names with an underscore.
		if name := strings.TrimPrefix(symbol, "_"); !declared[name] {
			record.CompilerHelpers = append(record.CompilerHelpers, name)
		}
	}
	slices.Sort(record.CompilerHelpers)
	record.CompilerHelpers = slices.Compact(record.CompilerHelpers)
	return record, nil
}

func productModules(entry *check.Module) []*check.Module {
	seen := make(map[*check.Module]bool)
	var modules []*check.Module
	var visit func(*check.Module)
	visit = func(m *check.Module) {
		if seen[m] {
			return
		}
		seen[m] = true
		modules = append(modules, m)
		for _, imp := range m.Imports {
			visit(imp.Target)
		}
	}
	visit(entry)
	slices.SortFunc(modules, func(a, b *check.Module) int { return strings.Compare(a.Path, b.Path) })
	return modules
}

// G23: ar receives members in bytewise order and writes zeroed timestamps.
func archiveObjects(xcrun, work, name string, objects []string) error {
	slices.Sort(objects)
	cmd := exec.Command(xcrun, append([]string{"ar", "rcs", name}, objects...)...)
	cmd.Dir = work
	cmd.Env = append(cmd.Environ(), "ZERO_AR_DATE=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ar: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
