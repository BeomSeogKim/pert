package driver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"pert/internal/plan"
	"pert/internal/result"
)

// J17, J19, J20, J36, P18, P19, P22, V4: relocking a changed
// dependency changes the inherited fixture lock and hence the policy identity.
func TestDependencyPolicyRelock(t *testing.T) {
	fixtureToolchain(t)
	base := t.TempDir()
	root, dep := filepath.Join(base, "app"), filepath.Join(base, "dep")
	if err := os.CopyFS(root, os.DirFS(filepath.Join("testdata", "policy"))); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dep, "src"), 0755); err != nil {
		t.Fatal(err)
	}
	planPath := filepath.Join(root, "build.plan.json")
	p, err := os.ReadFile(planPath)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, planPath, strings.Replace(string(p), `"policy":`, `"dependencies": {"dep": {"path": "../dep"}}, "policy":`, 1))
	writeFile(t, filepath.Join(root, "src", "a.pert"), "@noalloc\nfn a() {}\n")
	writeFile(t, filepath.Join(dep, "build.plan.json"), `{"schema":"1.0","package":"dep","toolchain":"test","targets":[{"id":"aarch64-apple-darwin"}]}`)
	depSource := filepath.Join(dep, "src", "b.pert")
	writeFile(t, depSource, "@noalloc\npub fn b() {}\n")
	lockPath := filepath.Join(root, "build.lock.json")
	readLock := func() ([]byte, map[string]struct{ Path, Digest string }) {
		t.Helper()
		b, err := os.ReadFile(lockPath)
		if err != nil {
			t.Fatal(err)
		}
		var lock struct {
			Dependencies map[string]struct{ Path, Digest string } `json:"dependencies"`
		}
		if err := json.Unmarshal(b, &lock); err != nil {
			t.Fatal(err)
		}
		return b, lock.Dependencies
	}
	lock := func() {
		t.Helper()
		r := Plan(root, []string{"--write-lock"})
		if r.Outcome != "resolved" || result.ExitStatus(r.Outcome) != 0 {
			t.Fatalf("lock: %s %+v", r.Outcome, r.Diagnostics)
		}
	}
	check := func(wantLock []byte, outcome string, exit int, code string, args ...string) *result.Result {
		t.Helper()
		r := Check(root, args...)
		if r.Outcome != outcome || result.ExitStatus(r.Outcome) != exit {
			t.Fatalf("check: %s %+v policy=%+v", r.Outcome, r.Diagnostics, r.Policy)
		}
		if code == "" && len(r.Diagnostics) != 0 || code != "" && (len(r.Diagnostics) != 1 || r.Diagnostics[0].Code != code) {
			t.Fatalf("diagnostics: %+v", r.Diagnostics)
		}
		got, _ := readLock()
		if !bytes.Equal(got, wantLock) {
			t.Fatal("check changed lock")
		}
		return r
	}
	rowDigest := func() string {
		t.Helper()
		depPlan, err := os.ReadFile(filepath.Join(dep, "build.plan.json"))
		if err != nil {
			t.Fatal(err)
		}
		src, err := os.ReadFile(depSource)
		if err != nil {
			t.Fatal(err)
		}
		lines := []string{"file " + plan.FileDigest(depPlan) + " dep/build.plan.json\n", "file " + plan.FileDigest(src) + " dep/src/b.pert\n"}
		slices.Sort(lines)
		return plan.FileDigest([]byte(strings.Join(lines, "")))
	}
	lock()
	oldLock, oldRows := readLock()
	if len(oldRows) != 1 || oldRows["dep"].Path != "../dep" || oldRows["dep"].Digest != rowDigest() {
		t.Fatalf("old rows: %+v", oldRows)
	}
	initial := check(oldLock, "satisfied", 0, "")
	old, ok := initial.RuleSet.(string)
	if !ok || old == "" {
		t.Fatalf("old identity: %+v", initial.RuleSet)
	}
	checkPolicyRenderings(t, initial, policyRendering{outcome: "satisfied", identity: old, baseline: "absent", ruleResult: "satisfied", report: "no_baseline"})
	writeFile(t, depSource, "@noalloc\npub fn b() {}\n// changed\n")
	stale := check(oldLock, "missing_prerequisite", 2, "PLAN.0021")
	checkPolicyRenderings(t, stale, policyRendering{outcome: "missing_prerequisite", code: "PLAN.0021", unavailable: true})
	lock()
	newLock, newRows := readLock()
	if len(newRows) != 1 || newRows["dep"].Path != "../dep" || newRows["dep"].Digest != rowDigest() || newRows["dep"].Digest == oldRows["dep"].Digest || bytes.Equal(oldLock, newLock) {
		t.Fatalf("new rows: %+v", newRows)
	}
	control := check(newLock, "satisfied", 0, "")
	current, ok := control.RuleSet.(string)
	if !ok || current == "" || current == old {
		t.Fatalf("new identity: %+v old %s", control.RuleSet, old)
	}
	checkPolicyRenderings(t, control, policyRendering{outcome: "satisfied", identity: current, baseline: "absent", ruleResult: "satisfied", report: "no_baseline"})
	mismatch := check(newLock, "violated", 1, "RULE.0003", "--expect-policy", old)
	policy, ok := mismatch.Policy.(result.Policy)
	if !ok || policy.Identity != current || policy.Expected != old || policy.Baseline != "differs" || policy.Report != "mismatch" || !slices.Equal(mismatch.Diagnostics[0].Fact, []string{"expected", old, "identity", current}) {
		t.Fatalf("mismatch: %+v %+v", mismatch.Policy, mismatch.Diagnostics)
	}
	wantMismatch := policyRendering{outcome: "violated", code: "RULE.0003", identity: current, expected: old, baseline: "differs", ruleResult: "satisfied", report: "mismatch"}
	checkPolicyRenderings(t, mismatch, wantMismatch)
	checkPolicyRenderingMutations(t, mismatch, wantMismatch)
	match := check(newLock, "satisfied", 0, "", "--expect-policy", current)
	checkPolicyRenderings(t, match, policyRendering{outcome: "satisfied", identity: current, expected: current, baseline: "equal", ruleResult: "satisfied", report: "clean_match"})
	policy, ok = match.Policy.(result.Policy)
	if !ok || policy.Identity != current || policy.Expected != current || policy.Baseline != "equal" || policy.Report != "clean_match" || policy.RuleResult != "satisfied" {
		t.Fatalf("match: %+v", match.Policy)
	}
}

// V4, V11, V25–V27, P19, P22: compare each value in its own record.
type policyRendering struct {
	outcome, code, identity, expected, baseline, ruleResult, report string
	unavailable                                                     bool
}

func policyRenderingFields(w policyRendering) map[string]any {
	var expected any = map[string]any{"unavailable": "not_requested"}
	if w.expected != "" {
		expected = w.expected
	}
	return map[string]any{"identity": w.identity, "expected": expected, "baseline": w.baseline, "rule_result": w.ruleResult, "report": w.report}
}

func policyField(fields map[string]json.RawMessage, name string, want any) error {
	var got any
	raw, ok := fields[name]
	if !ok || json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, want) {
		return fmt.Errorf("field %s: got %s, want %v", name, raw, want)
	}
	return nil
}

func policyRecords(outcome string, policy map[string]json.RawMessage, diagnostics []map[string]json.RawMessage, w policyRendering) error {
	if outcome != w.outcome {
		return fmt.Errorf("outcome %q, want %q", outcome, w.outcome)
	}
	if w.unavailable {
		if err := policyField(policy, "unavailable", "stage_not_reached"); err != nil {
			return err
		}
	} else {
		for key, value := range policyRenderingFields(w) {
			if err := policyField(policy, key, value); err != nil {
				return err
			}
		}
	}
	if w.code == "" {
		if len(diagnostics) != 0 {
			return fmt.Errorf("unexpected diagnostics: %v", diagnostics)
		}
		return nil
	}
	if len(diagnostics) != 1 {
		return fmt.Errorf("diagnostic count %d", len(diagnostics))
	}
	if err := policyField(diagnostics[0], "code", w.code); err != nil {
		return err
	}
	if w.code == "RULE.0003" {
		if err := policyField(diagnostics[0], "fact", []any{"expected", w.expected, "identity", w.identity}); err != nil {
			return err
		}
	}
	return nil
}

func checkPolicyJSON(data []byte, w policyRendering) error {
	var envelope struct {
		Outcome     string                     `json:"outcome"`
		Policy      map[string]json.RawMessage `json:"policy"`
		Diagnostics json.RawMessage            `json:"diagnostics"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return err
	}
	var diagnostics []map[string]json.RawMessage
	if len(envelope.Diagnostics) == 0 || envelope.Diagnostics[0] != '[' {
		return fmt.Errorf("missing diagnostics array")
	}
	if err := json.Unmarshal(envelope.Diagnostics, &diagnostics); err != nil {
		return err
	}
	return policyRecords(envelope.Outcome, envelope.Policy, diagnostics, w)
}

func checkPolicyText(data []byte, w policyRendering) error {
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) == 0 {
		return fmt.Errorf("missing header")
	}
	header := strings.Split(lines[0], " ")
	if len(header) != 4 || header[0] != "result" || header[1] != "1.1" || header[2] != "check" {
		return fmt.Errorf("invalid header %q", lines[0])
	}
	var policy map[string]json.RawMessage
	var diagnostics []map[string]json.RawMessage
	for _, line := range lines[1:] {
		parts := strings.Split(line, "\t")
		if parts[0] != "policy" && parts[0] != "diag" {
			continue
		}
		fields := make(map[string]json.RawMessage)
		for _, part := range parts[1:] {
			key, value, ok := strings.Cut(part, "=")
			if !ok || !json.Valid([]byte(value)) {
				return fmt.Errorf("invalid field %q", part)
			}
			if _, exists := fields[key]; exists {
				return fmt.Errorf("duplicate field %q", key)
			}
			fields[key] = json.RawMessage(value)
		}
		if parts[0] == "policy" {
			if policy != nil {
				return fmt.Errorf("duplicate policy record")
			}
			policy = fields
		} else {
			diagnostics = append(diagnostics, fields)
		}
	}
	if w.unavailable {
		if policy != nil {
			return fmt.Errorf("unexpected policy record")
		}
		policy = map[string]json.RawMessage{"unavailable": json.RawMessage(`"stage_not_reached"`)}
	}
	return policyRecords(header[3], policy, diagnostics, w)
}

func checkPolicyRenderings(t *testing.T, r *result.Result, w policyRendering) {
	t.Helper()
	var jsonOutput, textOutput bytes.Buffer
	if err := r.WriteJSON(&jsonOutput); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteText(&textOutput); err != nil {
		t.Fatal(err)
	}
	if err := checkPolicyJSON(jsonOutput.Bytes(), w); err != nil {
		t.Fatalf("JSON: %v", err)
	}
	if err := checkPolicyText(textOutput.Bytes(), w); err != nil {
		t.Fatalf("text: %v", err)
	}
}

// Mutations preserve the original digest elsewhere in the result and prove
// that the checks bind each value to its own policy or diagnostic field.
func checkPolicyRenderingMutations(t *testing.T, r *result.Result, w policyRendering) {
	t.Helper()
	var jb, tb bytes.Buffer
	if err := r.WriteJSON(&jb); err != nil {
		t.Fatal(err)
	}
	if err := r.WriteText(&tb); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"identity", "expected", "baseline", "rule_result", "report"} {
		var root map[string]any
		if err := json.Unmarshal(jb.Bytes(), &root); err != nil {
			t.Fatal(err)
		}
		delete(root["policy"].(map[string]any), field)
		data, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		if checkPolicyJSON(data, w) == nil {
			t.Errorf("JSON accepted absent policy.%s", field)
		}
		lines := strings.Split(tb.String(), "\n")
		for i, line := range lines {
			if !strings.HasPrefix(line, "policy\t") {
				continue
			}
			parts := strings.Split(line, "\t")
			parts = slices.DeleteFunc(parts, func(p string) bool { return strings.HasPrefix(p, field+"=") })
			lines[i] = strings.Join(parts, "\t")
		}
		if checkPolicyText([]byte(strings.Join(lines, "\n")), w) == nil {
			t.Errorf("text accepted absent policy.%s", field)
		}
	}
	var root map[string]any
	if err := json.Unmarshal(jb.Bytes(), &root); err != nil {
		t.Fatal(err)
	}
	policy := root["policy"].(map[string]any)
	policy["identity"], policy["expected"] = policy["expected"], policy["identity"]
	data, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	if checkPolicyJSON(data, w) == nil {
		t.Error("JSON accepted swapped policy operands")
	}
	text := strings.Replace(tb.String(), `identity="`+w.identity+`"`, `identity="`+w.expected+`"`, 1)
	text = strings.Replace(text, `expected="`+w.expected+`"`, `expected="`+w.identity+`"`, 1)
	if checkPolicyText([]byte(text), w) == nil {
		t.Error("text accepted swapped policy operands")
	}
	for _, mode := range []string{"absent", "swapped"} {
		if err := json.Unmarshal(jb.Bytes(), &root); err != nil {
			t.Fatal(err)
		}
		d := root["diagnostics"].([]any)[0].(map[string]any)
		if mode == "absent" {
			delete(d, "fact")
		} else {
			d["fact"] = []string{"expected", w.identity, "identity", w.expected}
		}
		data, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		if checkPolicyJSON(data, w) == nil {
			t.Errorf("JSON accepted %s fact", mode)
		}
		oldFact, _ := json.Marshal([]string{"expected", w.expected, "identity", w.identity})
		newFact, _ := json.Marshal([]string{"expected", w.identity, "identity", w.expected})
		replacement := ""
		if mode == "swapped" {
			replacement = "\tfact=" + string(newFact)
		}
		text := strings.Replace(tb.String(), "\tfact="+string(oldFact), replacement, 1)
		if checkPolicyText([]byte(text), w) == nil {
			t.Errorf("text accepted %s fact", mode)
		}
	}
	for _, field := range []string{"outcome", "code"} {
		if err := json.Unmarshal(jb.Bytes(), &root); err != nil {
			t.Fatal(err)
		}
		if field == "outcome" {
			delete(root, field)
		} else {
			delete(root["diagnostics"].([]any)[0].(map[string]any), field)
		}
		data, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}
		if checkPolicyJSON(data, w) == nil {
			t.Errorf("JSON accepted absent %s", field)
		}
		text := tb.String()
		if field == "outcome" {
			text = strings.Replace(text, "result 1.1 check violated\n", "result 1.1 check\n", 1)
		} else {
			text = strings.Replace(text, "\tcode=\"RULE.0003\"", "", 1)
		}
		if checkPolicyText([]byte(text), w) == nil {
			t.Errorf("text accepted absent %s", field)
		}
	}

}
