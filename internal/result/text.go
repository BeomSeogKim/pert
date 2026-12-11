package result

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"sort"
	"strings"

	"pert/internal/diag"
)

// Value renders v as compact JSON for a text record (V26): no spaces
// outside strings, no HTML escaping, and every character below U+0020 and
// U+007F written as a \u escape with four lowercase hex digits.
func Value(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	in := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	const hex = "0123456789abcdef"
	var out strings.Builder
	out.Grow(len(in))
	u := func(c byte) {
		out.WriteString(`\u00`)
		out.WriteByte(hex[c>>4])
		out.WriteByte(hex[c&15])
	}
	for i := 0; i < len(in); i++ {
		c := in[i]
		switch {
		case c == '\\' && i+1 < len(in):
			i++
			switch in[i] {
			case 'b':
				u(0x08)
			case 't':
				u(0x09)
			case 'n':
				u(0x0a)
			case 'f':
				u(0x0c)
			case 'r':
				u(0x0d)
			case 'u':
				out.WriteString(`\u`)
			default: // \\ \" \/ stay as the encoder wrote them
				out.WriteByte(c)
				out.WriteByte(in[i])
			}
		case c < 0x20 || c == 0x7f:
			u(c)
		default:
			out.WriteByte(c)
		}
	}
	return out.String(), nil
}

// Field is one key of a text record.
type Field struct {
	Key string
	Val any
}

// absent reports whether a value is absent or empty (V27): nil, "", an
// empty slice, an empty map. 0, false and a diag.Unavailable are not.
func absent(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Pointer, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// Record renders one record: the tag, then for each field whose value is
// not absent or empty, a tab and key=Value(val), then LF (V26, V27).
// Absent or empty: nil, "", an empty slice, an empty map. 0 and false are
// written. A diag.Unavailable is always written.
func Record(tag string, fields []Field) (string, error) {
	var b strings.Builder
	b.WriteString(tag)
	for _, f := range fields {
		if absent(f.Val) {
			continue
		}
		s, err := Value(f.Val)
		if err != nil {
			return "", err
		}
		b.WriteByte('\t')
		b.WriteString(f.Key)
		b.WriteByte('=')
		b.WriteString(s)
	}
	b.WriteByte('\n')
	return b.String(), nil
}

// diagGroup is the occurrences that differ only in target and ID (V16).
type diagGroup struct {
	key string
	occ []diag.Occurrence
}

// groupDiagnostics merges occurrences that differ only in Target and ID
// (V16). A group takes the position of its first occurrence. An occurrence
// whose target is already in a group starts a new group, so that two
// occurrences of one target are never merged; V15 and V16 do not say what
// the text does with them (reported as a question).
func groupDiagnostics(ds []diag.Occurrence) ([]*diagGroup, error) {
	var groups []*diagGroup
Next:
	for _, o := range ds {
		k := o
		k.Target, k.ID = "", ""
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		key := string(kb)
		for _, g := range groups {
			if g.key != key {
				continue
			}
			dup := false
			for _, e := range g.occ {
				if e.Target == o.Target {
					dup = true
					break
				}
			}
			if !dup {
				g.occ = append(g.occ, o)
				continue Next
			}
		}
		groups = append(groups, &diagGroup{key: key, occ: []diag.Occurrence{o}})
	}
	for _, g := range groups {
		sort.SliceStable(g.occ, func(i, j int) bool { return g.occ[i].Target < g.occ[j].Target })
	}
	return groups, nil
}

// textValue is the compact stage tuple (V28).
func (s Stage) textValue() [2]any {
	if s.Outcome == "unavailable" {
		return [2]any{s.Outcome, s.Reason}
	}
	return [2]any{s.Outcome, s.Artifact}
}

// WriteText writes the text rendering of r (X17, V25). Nothing is written
// if a record cannot be rendered.
func (r *Result) WriteText(w io.Writer) error {
	var b strings.Builder
	rec := func(tag string, fields ...Field) error {
		s, err := Record(tag, fields)
		b.WriteString(s)
		return err
	}

	cmd, ok := r.Command.(string)
	if !ok {
		var err error
		if cmd, err = Value(r.Command); err != nil {
			return err
		}
	}
	b.WriteString("result " + r.Schema + " " + cmd + " " + r.Outcome + "\n")

	// V28: the keys id, inputs, config and rules are plan_id, input_hash,
	// configuration and rule_set; view is the plan view of a plan result.
	var view any
	if e, ok := r.Evidence.(PlanEvidence); ok {
		view = e.Plan
	}
	if err := rec("plan",
		Field{"id", r.PlanID}, Field{"inputs", r.InputHash},
		Field{"config", r.Configuration}, Field{"toolchain", r.Toolchain},
		Field{"rules", r.RuleSet}, Field{"format", r.Format},
		Field{"selectors", r.Selectors}, Field{"view", view}); err != nil {
		return err
	}

	if p, ok := r.Policy.(Policy); ok {
		if err := rec("policy", Field{"identity", p.Identity}, Field{"expected", p.Expected},
			Field{"baseline", p.Baseline}, Field{"rule_result", p.RuleResult},
			Field{"report", p.Report}, Field{"exemptions", p.Exemptions}); err != nil {
			return err
		}
		for _, rule := range p.Rules {
			if err := rec("rule", Field{"rule", rule.Rule}, Field{"target", rule.Target},
				Field{"outcome", rule.Outcome}, Field{"subjects", rule.Subjects},
				Field{"uncertain", rule.Uncertain}, Field{"violations", rule.Violations},
				Field{"exempted", rule.Exempted}); err != nil {
				return err
			}
		}
		for _, exempt := range p.Exempted {
			if err := rec("exempt", Field{"rule", exempt.Rule}, Field{"target", exempt.Target},
				Field{"witness", exempt.Witness}, Field{"spans", exempt.Spans}, Field{"because", exempt.Because}); err != nil {
				return err
			}
		}
	}

	// V25: text target records are ordered by target and product.
	var targets []Target
	for _, entry := range r.Targets {
		if target, ok := entry.(Target); ok {
			targets = append(targets, target)
		}
	}
	sort.SliceStable(targets, func(i, j int) bool {
		left, right := targets[i], targets[j]
		if left.Target != right.Target {
			return left.Target < right.Target
		}
		leftProduct, _ := left.Product.(string)
		rightProduct, _ := right.Product.(string)
		return leftProduct < rightProduct
	})
	for _, target := range targets {
		if err := rec("target",
			Field{"target", target.Target}, Field{"product", target.Product},
			Field{"build", target.Build}, Field{"runner", target.Runner},
			Field{"check", target.Stages.Check.textValue()}, Field{"emit", target.Stages.Emit.textValue()},
			Field{"link", target.Stages.Link.textValue()}, Field{"exec", target.Stages.Exec.textValue()}); err != nil {
			return err
		}
	}

	groups, err := groupDiagnostics(r.Diagnostics)
	if err != nil {
		return err
	}
	for _, g := range groups {
		first := g.occ[0]
		targets := make([]string, len(g.occ))
		ids := make([]string, len(g.occ))
		for i, o := range g.occ {
			targets[i], ids[i] = o.Target, o.ID
		}
		var sev any
		if first.Sev != diag.Error {
			sev = string(first.Sev)
		}
		var ruleSpan any
		if first.RuleSpan != nil {
			ruleSpan = *first.RuleSpan
		}
		if err := rec("diag",
			Field{"code", first.Code}, Field{"sev", sev},
			Field{"targets", targets}, Field{"at", first.At},
			Field{"span", first.Span}, Field{"msg", first.Msg},
			Field{"related", first.Related}, Field{"rule", first.Rule},
			Field{"fact", first.Fact}, Field{"subject", first.Subject},
			Field{"witness", first.Witness}, Field{"rule_span", ruleSpan},
			Field{"because", first.Because}, Field{"repair", first.Repair},
			Field{"exempt", first.Exempt}, Field{"id", ids}); err != nil {
			return err
		}
	}

	var failure *Failure
	switch evidence := r.Evidence.(type) {
	case CheckEvidence:
		if items, ok := evidence.Items.([]CheckFixture); ok {
			for _, item := range items {
				if err := rec("item", Field{"id", item.ID}, Field{"kind", item.Kind},
					Field{"selected_by", item.SelectedBy}, Field{"target", item.Target},
					Field{"outcome", item.Outcome}, Field{"reason", item.Reason},
					Field{"entered", item.Entered}, Field{"deadline_ms", item.DeadlineMS},
					Field{"stdout", item.Stdout}, Field{"stderr", item.Stderr},
					Field{"occurrences", item.Occurrences}, Field{"diagnostics", item.Diagnostics}); err != nil {
					return err
				}
			}
		}
		failure = evidence.Failure
	case BuildEvidence:
		for _, p := range evidence.Products {
			if err := rec("product", Field{"target", p.Target}, Field{"product", p.Product},
				Field{"path", p.Path}, Field{"digest", p.Digest}, Field{"abi", p.ABI},
				Field{"external_symbols", p.ExternalSymbols}, Field{"native_libraries", p.NativeLibraries},
				Field{"compiler_helpers", p.CompilerHelpers}); err != nil {
				return err
			}
		}
		failure = evidence.Failure
	case PlanEvidence:
		failure = evidence.Failure
	case RunEvidence:
		run := evidence.Run
		if err := rec("run", Field{"attempted", run.Attempted}, Field{"launched", run.Launched},
			Field{"exit", run.Exit}, Field{"trap", run.Trap}, Field{"signal", run.Signal},
			Field{"timeout", run.Timeout}, Field{"stdout", run.Stdout}, Field{"stderr", run.Stderr}); err != nil {
			return err
		}
		failure = evidence.Failure
	case BenchEvidence:
		for _, b := range evidence.Bench {
			if err := rec("bench", Field{"id", b.ID}, Field{"target", b.Target}, Field{"build", b.Build},
				Field{"unit", b.Unit}, Field{"units", b.Units}, Field{"batch", b.Batch}, Field{"warmup", b.Warmup},
				Field{"checksum", b.Checksum}, Field{"samples_ns", b.SamplesNS}, Field{"stats", b.Stats},
				Field{"allocation", b.Allocation}, Field{"compare", b.Compare}, Field{"host", b.Host}); err != nil {
				return err
			}
		}
		failure = evidence.Failure
	}
	if f := failure; f != nil {
		if err := rec("failure",
			Field{"stage", f.Stage}, Field{"fingerprint", f.Fingerprint},
			Field{"target", f.Target}, Field{"flags", f.Flags}, Field{"replay", f.Replay}); err != nil {
			return err
		}
	}

	stages := make([]string, 0, len(r.ElapsedMS))
	for s := range r.ElapsedMS {
		stages = append(stages, s)
	}
	sort.Strings(stages)
	for _, s := range stages {
		if err := rec("time", Field{"stage", s}, Field{"ms", r.ElapsedMS[s]}); err != nil {
			return err
		}
	}

	if err := rec("end",
		Field{"complete", r.End.Complete}, Field{"errors", r.End.Errors},
		Field{"reports", r.End.Reports}, Field{"omitted", r.End.Omitted},
		Field{"more", r.End.More}); err != nil {
		return err
	}
	_, err = io.WriteString(w, b.String())
	return err
}
