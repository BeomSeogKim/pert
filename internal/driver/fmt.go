package driver

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"pert/internal/diag"
	"pert/internal/format"
	"pert/internal/inputfs"
	"pert/internal/load"
	"pert/internal/result"
	"pert/internal/source"
)

type fmtInput struct {
	name string // slash-separated path relative to the invocation directory
	file *source.File
}

// Fmt runs the format command (X13, M28–M30), using the plan only for
// implicit module selection.
func Fmt(dir string, args []string) *result.Result {
	c := checkRun{fs: inputfs.Dir(dir), elapsed: make(map[string]float64)}
	evidence := fmtEvidence{Files: []fmtFile{}}
	inputs, check, outcome, findings := c.selectFmtInputs(args)
	reason := outcome
	status := "unavailable"
	complete := false
	if outcome == "" {
		reason = "not_requested"
		done := c.measure("format")
		for _, input := range inputs {
			status, ds, err := input.format(dir, check)
			findings = append(findings, ds...)
			if err != nil {
				outcome, reason = "internal_failure", "internal_failure"
				findings = append(findings, inputError("TOOL.0011", reason, "Cannot replace "+input.file.Path+".")...)
				evidence.Failure = &result.Failure{
					Stage: "format", Fingerprint: "source-replace-failed",
					Target: unavailable("not_requested"), Flags: unavailable("not_requested"),
					Replay: replayInvocation("fmt", args),
				}
				break
			}
			evidence.Files = append(evidence.Files, fmtFile{File: input.file.Path, Status: status})
		}
		done()
		if outcome == "" {
			outcome, status = summarizeFmt(evidence.Files)
			complete = true
		}
		// M28, V19: diagnostics identify files that did not parse. Only
		// parseable and verbatim files have a file status in the envelope.
		evidence.Files = slices.DeleteFunc(evidence.Files, func(f fmtFile) bool {
			return f.Status == "syntax_error"
		})
	} else if outcome == "invalid_invocation" {
		if _, planned := c.elapsed["plan"]; planned {
			reason = "plan_error"
		}
	}

	r := result.New("fmt", args, reason)
	r.Outcome, r.Format = outcome, status
	r.End.Complete, r.Evidence, r.ElapsedMS = complete, evidence, c.elapsed
	recordDiagnostics(r, nil, findings)
	return r
}

func (input fmtInput) format(dir string, check bool) (string, []diag.Occurrence, error) {
	if format.HasMarker(input.file) { // M30, before S5 parsing.
		return "verbatim", nil, nil
	}
	out, ds := format.Source(input.file)
	switch {
	case len(ds) != 0:
		return "syntax_error", ds, nil
	case bytes.Equal(out, input.file.Bytes):
		return "canonical", nil, nil
	case check:
		// S5, Q1: a formatting difference is a report, not an error.
		return "not_canonical", []diag.Occurrence{diag.At("TOOL.0014", diag.Report,
			source.Span{File: input.file, Start: 0, End: len(input.file.Bytes)},
			"Source does not match its canonical rendering.")}, nil
	}
	err := rewriteFmtFile(filepath.Join(dir, filepath.FromSlash(input.name)), out)
	return "rewritten", nil, err
}

// M28 and V4: the envelope records the S5 status of the input bytes;
// the outcome also accounts for whether a difference was corrected.
func summarizeFmt(files []fmtFile) (outcome, status string) {
	outcome, status = "canonical", "unavailable"
	for _, f := range files {
		switch f.Status {
		case "syntax_error":
			return "syntax_error", "unavailable"
		case "not_canonical":
			outcome, status = "not_canonical", "not_canonical"
		case "rewritten":
			status = "not_canonical"
		case "canonical":
			if status == "unavailable" {
				status = "canonical"
			}
		}
	}
	return outcome, status
}

// M29: named inputs bypass the plan and module naming rules. Implicit
// inputs use the own package's source root and omit fixture directories.
func (c *checkRun) selectFmtInputs(args []string) ([]fmtInput, bool, string, []diag.Occurrence) {
	var paths []string
	check := false
	for _, arg := range args {
		if arg == "--check" {
			check = true
			continue
		}
		name := filepath.ToSlash(filepath.Clean(arg))
		if strings.HasPrefix(arg, "-") || !filepath.IsLocal(arg) || name == "." ||
			!fs.ValidPath(name) || strings.ContainsFunc(name, unicode.IsControl) {
			return nil, check, "invalid_invocation", nil
		}
		if !slices.Contains(paths, name) {
			paths = append(paths, name)
		}
	}
	if len(paths) == 0 {
		inputs, outcome, ds := c.fmtModules()
		return inputs, check, outcome, ds
	}
	defer c.measure("load")()
	inputs := make([]fmtInput, 0, len(paths))
	for _, name := range paths {
		data, err := fs.ReadFile(c.fs, name)
		if err != nil {
			return nil, check, "invalid_invocation", inputError(inputCode(err, "PLAN.0022"), "invalid_invocation", "Cannot read source file "+name+".")
		}
		f := &source.File{Path: name, Bytes: data}
		if path.Ext(name) != ".pert" && !format.HasMarker(f) {
			return nil, check, "invalid_invocation", nil
		}
		inputs = append(inputs, fmtInput{name, f})
	}
	return inputs, check, "", nil
}

func (c *checkRun) fmtModules() ([]fmtInput, string, []diag.Occurrence) {
	if ds := c.readPlan(); len(ds) != 0 {
		return nil, "invalid_invocation", ds
	}
	defer c.measure("load")()
	p := c.plan
	excluded := make(map[string]bool)
	for _, f := range p.Fixtures {
		excluded[f.Pass], excluded[f.Fail] = true, true
	}
	for _, f := range p.CompileFixtures {
		excluded[f.Path] = true
	}
	for _, d := range p.Dependencies {
		if d.Path != "." && fs.ValidPath(d.Path) {
			excluded[d.Path] = true
		}
	}
	for dir := range excluded {
		if p.SourceRoot == dir || strings.HasPrefix(p.SourceRoot, dir+"/") {
			return nil, "", nil
		}
	}
	modules, ds := load.Modules(fmtPackageFS{c.fs, excluded}, p.Package, p.SourceRoot)
	if slices.ContainsFunc(ds, unreadablePlanInput) {
		return nil, "missing_prerequisite", ds
	}
	if len(ds) != 0 {
		return nil, "invalid_invocation", ds
	}
	inputs := make([]fmtInput, 0, len(modules))
	for _, m := range modules {
		inputs = append(inputs, fmtInput{strings.TrimPrefix(m.File.Path, p.Package+"/"), m.File})
	}
	return inputs, "", nil
}

type fmtPackageFS struct {
	fs.FS
	excluded map[string]bool
}

func (f fmtPackageFS) ReadFile(name string) ([]byte, error) { return fs.ReadFile(f.FS, name) }

func (f fmtPackageFS) ReadDir(dir string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(f.FS, dir)
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool {
		return f.excluded[path.Join(dir, e.Name())]
	}), err
}

// M28: replace a changed file only after its canonical bytes have been
// written and closed, so a failed write does not truncate the input.
func rewriteFmtFile(name string, data []byte) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fs.ErrInvalid
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".pert-fmt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(info.Mode().Perm())
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), name)
}
