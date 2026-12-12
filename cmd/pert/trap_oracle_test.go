package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	trapOracleBlocked = "stage_not_reached"
	trapOracleReady   = "not_observable" // WP0 recognizes the definition before WP6 supplies analysis.
)

type trapOracleRoot struct {
	code string
	span []any
}

type trapOracleSelection struct {
	name, id, target, config, reason string
	exit                             int
	outcome                          string
}

func trapOracleUnavailable(id, reason string) trapOracleSelection {
	return trapOracleSelection{name: id, id: "probe::m::" + id, reason: reason, exit: 2, outcome: "unavailable"}
}

// D6, D27, I7, I19, T29, T35: a known name or declared type is not enough
// when the body being checked needs a failed binding, type, or constant value.
func TestCLITrapOracle(t *testing.T) {
	toolchain, err := filepath.Abs("../../internal/driver/testdata/toolchain")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PERT_TOOLCHAIN_ROOT", toolchain)
	known := trapOracleKnown(t)
	const missing = "import probe::missing;\n"
	const alias = "import probe::missing as absent;\n"
	const provided = "pub const VALUE: u8 = 2u8;\npub fn foo() {}\n"
	const sibling = "fn unrelated() {}\n"
	const badConstant = missing + "const BAD: u8 = missing::VALUE;\n"
	const badReturn = missing + "fn f() -> missing::Type { return 2u8; }\n"
	const goodReturn = "fn f() -> u8 { return 2u8; }\n"
	importRoot := trapOracleRoot{"NAME.0001", []any{"probe/src/m.pert", 7, 21}}

	premises := []struct {
		name, broken, healthy, signature, use string
		valueOnly                             bool
	}{
		{"direct_value", missing, missing, " -> u8", "return missing::VALUE;", false},
		{"direct_call", missing, missing, "", "missing::foo();", false},
		{"alias_value", alias, alias, " -> u8", "return absent::VALUE;", false},
		{"alias_call", alias, alias, "", "absent::foo();", false},
		{"named_return", badReturn, goodReturn, " -> u8", "return f();", false},
		{"constant", badConstant, badConstant, " -> u8", "return BAD;", true},
		{"constant_chain", badConstant + "const MID: u8 = BAD;\nconst TOP: u8 = MID;\n",
			badConstant + "const MID: u8 = BAD;\nconst TOP: u8 = MID;\n", " -> u8", "return TOP;", true},
	}

	// G9, G10, G30: only the target-dependent unselected arm is excluded
	// from checking. A G30 arm still needs its own bindings and types.
	arms := []struct{ name, condition, target string }{
		{"ordinary", "", ""},
		{"linux_checked", "target::os == target::Os::Linux", cliLinux},
		{"mac_excluded", "target::os == target::Os::Linux", cliMac},
		{"g30_checked", "false", ""},
	}
	for _, p := range premises {
		for _, state := range []string{"broken", "healthy"} {
			prefix, reason, files, root := p.broken, trapOracleBlocked, map[string]string(nil), importRoot
			if state == "healthy" {
				prefix, reason, root = p.healthy, trapOracleReady, trapOracleRoot{}
				if strings.HasPrefix(prefix, "import ") {
					files = map[string]string{"src/missing.pert": provided}
				}
			}
			for _, arm := range arms {
				if p.valueOnly && state == "broken" && arm.name == "g30_checked" {
					// Vote: whether the otherwise typed dead operation needs the value.
					continue
				}
				body := p.use
				if arm.condition != "" {
					body = "if " + arm.condition + " { " + body + " }"
					if p.signature != "" {
						body += " return 0u8;"
					}
				}
				selected := trapOracleUnavailable("selected", reason)
				if arm.name == "mac_excluded" {
					selected.reason = trapOracleReady
				}
				unrelated := trapOracleUnavailable("unrelated", trapOracleReady)
				selected.target, unrelated.target = arm.target, arm.target
				source := prefix + "fn selected()" + p.signature + " { " + body + " }\n" + sibling
				name := p.name + "/" + state + "/" + arm.name
				trapOracleFixture(t, known, name, source, files, root, selected, unrelated)
			}
		}
	}

	// R26-delta prints these reproductions without a sibling. Keep them byte
	// for byte as well as running their selected/sibling pairs in the matrix.
	trapOracleFixture(t, known, "r26_delta/named_return", badReturn+"fn selected() -> u8 { return f(); }\n",
		nil, importRoot, trapOracleUnavailable("selected", trapOracleBlocked), trapOracleUnavailable("f", trapOracleBlocked))
	trapOracleFixture(t, known, "r26_delta/required_constant", badConstant+"fn selected() -> u8 { return BAD; }\n",
		nil, importRoot, trapOracleUnavailable("selected", trapOracleBlocked))

	// R26-delta describes a nested Linux-only use without printing its source.
	linux := trapOracleUnavailable("selected", trapOracleBlocked)
	mac := trapOracleUnavailable("selected", trapOracleReady)
	linux.name, linux.target = "linux_checked", cliLinux
	mac.name, mac.target = "mac_excluded", cliMac
	trapOracleFixture(t, known, "r26_delta/nested_call", missing+
		"fn selected() { if target::os == target::Os::Linux { if true { missing::foo(); } } }\n",
		nil, importRoot, linux, mac)

	// C38: a failed callee body does not invalidate a usable signature.
	// TYPE.0001 points to the mismatched return expression, in D3 bytes.
	const badBody = "fn broken() -> u8 { return true; }\n"
	const caller = "fn caller() -> u8 { return broken(); }\n"
	start := strings.Index(badBody, "true")
	trapOracleFixture(t, known, "control/failed_body", badBody+caller+sibling, nil,
		trapOracleRoot{"TYPE.0001", []any{"probe/src/m.pert", start, start + len("true")}},
		trapOracleUnavailable("broken", trapOracleBlocked), trapOracleUnavailable("caller", trapOracleReady),
		trapOracleUnavailable("unrelated", trapOracleReady))
	trapOracleFixture(t, known, "control/healthy_body", "fn broken() -> u8 { return 2u8; }\n"+caller,
		nil, trapOracleRoot{}, trapOracleUnavailable("broken", trapOracleReady), trapOracleUnavailable("caller", trapOracleReady))
	trapOracleFixture(t, known, "control/other_module_error", sibling, map[string]string{"src/bad.pert": badBody},
		trapOracleRoot{"TYPE.0001", []any{"probe/src/bad.pert", start, start + len("true")}},
		trapOracleUnavailable("unrelated", trapOracleReady))

	// D25, D26, V4: TestCLITrapWitness retains the existing invocation,
	// ambiguity, parse, ordinary-view omission, and lock/plan controls.
	// These add the distinct R26 visibility, collision and absence cases.
	visible := trapOracleUnavailable("visible", trapOracleReady)
	visible.config = "release"
	trapOracleFixture(t, known, "control/selection", "pub fn visible() {}\npub(package) fn package_visible() {}\n"+
		"fn private_body() {}\nfn collision() {}\nenum Color { Red, Blue }\n",
		map[string]string{"src/m/collision.pert": "fn child() {}\n"}, trapOracleRoot{},
		visible, trapOracleUnavailable("package_visible", trapOracleReady), trapOracleUnavailable("private_body", trapOracleReady),
		trapOracleUnavailable("collision", trapOracleReady),
		trapOracleSelection{name: "enum", id: "probe::m::Color", exit: 1, outcome: "absent"},
		trapOracleSelection{name: "case_mismatch", id: "probe::m::Visible", exit: 1, outcome: "absent"})
	t.Run("control/malformed_lock", func(t *testing.T) {
		t.Chdir(t.TempDir())
		cliPackage(t, cliMac, "fn sample() {}\n", "")
		cliWrite(t, "build.lock.json", "{")
		trapOracleQuery(t, known, trapOracleSelection{id: "app::sample::sample", exit: 2, outcome: "invalid_invocation"},
			trapOracleRoot{"PLAN.0001", []any{"app/build.lock.json", 0, 1}}, nil)
	})

	trapOracleRequiredTypes(t, known, missing, importRoot)
	trapOracleRequiredLengths(t, known, missing, importRoot)

	for cell, mismatch := range known {
		t.Errorf("stale known mismatch: %s %s", cell, mismatch)
	}
}

// R27-1: T9 and I19 require the length to establish an array type. G30
// still requires that type inside a statically checked, unexecuted arm.
func trapOracleRequiredTypes(t *testing.T, known map[string]string, missing string, importRoot trapOracleRoot) {
	t.Helper()
	const sibling = "fn sibling() {}\n"
	const caller = "fn selected() -> usize { return len(f()); }\n"
	const missingLength = "fn f() -> [u8; missing::VALUE] { return [2u8]; }\n"
	const aliasedLength = "const BAD: usize = missing::VALUE;\n"
	const constantCaller = "fn selected() -> u8 { return BAD; }\n"
	aliasResult := missing + aliasedLength + "fn f() -> [u8; BAD] { return [2u8]; }\n" + caller
	localArray := missing + aliasedLength +
		"fn selected() -> usize { if false { let x: [u8; BAD] = [2u8]; return len(x); } return 0usize; }\n"
	typedLength := map[string]string{"src/missing.pert": "pub const VALUE: usize = 1usize;\n"}
	for _, fixture := range []struct {
		name, broken, healthy string
		files                 map[string]string
	}{
		{"result_length", missing + missingLength + caller, missing + missingLength + caller, typedLength},
		{"declared_const_type", missing + "const BAD: missing::Type = 2u8;\n" + constantCaller,
			"const BAD: u8 = 2u8;\n" + constantCaller, nil},
		{"reached_alias_length", aliasResult, aliasResult, typedLength},
		{"g30_local_array", localArray, localArray, typedLength},
	} {
		name := "r27_1/" + fixture.name
		trapOracleFixture(t, known, name+"/broken", fixture.broken+sibling, nil, importRoot,
			trapOracleUnavailable("selected", trapOracleBlocked), trapOracleUnavailable("sibling", trapOracleReady))
		trapOracleFixture(t, known, name+"/healthy", fixture.healthy+sibling, fixture.files, trapOracleRoot{},
			trapOracleUnavailable("selected", trapOracleReady))
	}

	// C38: a usable array signature lets the caller type len(f()).
	const badBody = "fn f() -> [u8; 1usize] { return true; }\n"
	start := strings.Index(badBody, "true")
	trapOracleFixture(t, known, "r27_1/failed_body", badBody+caller+sibling, nil,
		trapOracleRoot{"TYPE.0001", []any{"probe/src/m.pert", start, start + len("true")}},
		trapOracleUnavailable("f", trapOracleBlocked), trapOracleUnavailable("selected", trapOracleReady))

	// G10: the signature use is checked on Linux and excluded on Darwin.
	linux := trapOracleUnavailable("selected", trapOracleBlocked)
	mac := trapOracleUnavailable("selected", trapOracleReady)
	linux.name, linux.target = "linux_checked", cliLinux
	mac.name, mac.target = "mac_excluded", cliMac
	trapOracleFixture(t, known, "r27_1/target_arm", missing+missingLength+
		"fn selected() -> usize { if target::os == target::Os::Linux { return len(f()); } return 0usize; }\n"+
		sibling, nil, importRoot, linux, mac)
}

// R28-1 (T9, T17, T29, I19): a layout operand can be a required type premise.
// R28-2 (G9, G10, G30, T9): a checked repeat needs its length even in an unselected arm.
func trapOracleRequiredLengths(t *testing.T, known map[string]string, missing string, importRoot trapOracleRoot) {
	t.Helper()
	const sibling = "fn sibling() {}\n"
	const caller = "fn selected() -> usize { return len(f()); }\n"
	const failedLength = "const N: usize = missing::VALUE;\n"
	const g30Repeat = "fn selected() { if false { let a = [1u8; N]; _ = a; } }\n"
	const activeRepeat = "fn selected() { let a = [1u8; N]; _ = a; }\n"
	for _, fixture := range []struct{ name, body string }{
		{"r28_1/direct_sizeof", "fn f() -> [u8; sizeof(missing::T)] { return [1u8]; }\n" + caller},
		{"r28_1/const_sizeof", "const N: usize = sizeof(missing::T);\n" +
			"fn f() -> [u8; N] { return [1u8]; }\n" + caller},
		{"r28_2/g30_repeat", failedLength + g30Repeat},
		{"r28_2/active_repeat", failedLength + activeRepeat},
	} {
		trapOracleFixture(t, known, fixture.name, missing+fixture.body+sibling, nil, importRoot,
			trapOracleUnavailable("selected", trapOracleBlocked), trapOracleUnavailable("sibling", trapOracleReady))
	}

	trapOracleFixture(t, known, "r28_1/healthy_sizeof", "fn f() -> [u8; sizeof(u8)] { return [1u8]; }\n"+caller+sibling,
		nil, trapOracleRoot{}, trapOracleUnavailable("selected", trapOracleReady))
	trapOracleFixture(t, known, "r28_2/healthy_repeat", "const N: usize = 1usize;\n"+g30Repeat+sibling,
		nil, trapOracleRoot{}, trapOracleUnavailable("selected", trapOracleReady))
}

func trapOracleFixture(t *testing.T, known map[string]string, name, source string, files map[string]string,
	root trapOracleRoot, selections ...trapOracleSelection) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		t.Chdir(t.TempDir())
		targets := `{"id":"` + cliMac + `"}`
		planTargets := []string{cliMac}
		if selections[0].target != "" {
			targets += `,{"id":"` + cliLinux + `"}`
			planTargets = append(planTargets, cliLinux)
		}
		cliWrite(t, "build.plan.json", `{"schema":"1.0","package":"probe","toolchain":"test","targets":[`+targets+`]}`)
		cliWrite(t, "src/m.pert", source)
		for path, content := range files {
			cliWrite(t, path, content)
		}
		cliInvoke(t, []string{"plan", "--write-lock"}, 0)
		for _, selection := range selections {
			t.Run(selection.name, func(t *testing.T) {
				trapOracleQuery(t, known, selection, root, planTargets)
			})
		}
	})
}

// V4, V24, V36: use the CLI harness for the envelope and compact grammar,
// then assert evidence and diagnostic records, including compact diagnostics.
func trapOracleQuery(t *testing.T, known map[string]string, selection trapOracleSelection, root trapOracleRoot, planTargets []string) {
	t.Helper()
	args := []string{"query", "trap-witness"}
	target, config := cliMac, "debug"
	if selection.target != "" {
		target = selection.target
		args = append(args, "--target", target)
	}
	if selection.config != "" {
		config = selection.config
		args = append(args, "--config", config)
	}
	args = append(args, selection.id)
	wire := cliInvoke(t, cliJSONArgs(args), selection.exit)
	envelope := cliJSON(t, wire, args, selection.outcome)
	compact := cliInvoke(t, args, selection.exit)
	cliText(t, compact, args, selection.outcome, envelope)
	var scope string
	if selection.reason != "" {
		var planID string
		cliDecode(t, envelope["plan_id"], &planID)
		cliEqual(t, "configuration", envelope["configuration"], config)
		scope = planID + " " + target + " " + config
	}

	var evidence struct{ Rows []map[string]json.RawMessage }
	var diagnostics []map[string]json.RawMessage
	var end map[string]json.RawMessage
	cliDecode(t, envelope["evidence"], &evidence)
	cliDecode(t, envelope["diagnostics"], &diagnostics)
	cliDecode(t, envelope["end"], &end)
	if selection.outcome == "unavailable" {
		cliEqual(t, "end.complete", end["complete"], false)
	}
	wantErrors := 0
	if root.code != "" {
		wantErrors = max(1, len(planTargets))
	}
	cliEqual(t, "end.omitted", end["omitted"], 0)
	cliEqual(t, "end.reports", end["reports"], 0)

	for _, format := range []struct {
		name       string
		rows, diag []map[string]json.RawMessage
	}{
		{"json", evidence.Rows, diagnostics},
		{"text", trapOracleTextRecords(compact, "row"), trapOracleTextRecords(compact, "diag")},
	} {
		t.Run(format.name, func(t *testing.T) {
			cell := strings.TrimPrefix(t.Name(), "TestCLITrapOracle/")
			trapOracleCheckDiagnostics(t, known, cell, format.diag, root, planTargets, format.name == "text",
				end["errors"], wantErrors)
			if selection.reason == "" {
				if len(format.rows) != 0 {
					t.Fatalf("want no rows, got %v", format.rows)
				}
				return
			}
			if len(format.rows) != 1 {
				t.Fatalf("want one row, got %d", len(format.rows))
			}
			row := format.rows[0]
			cliEqual(t, "kind", row["kind"], "trap-witness")
			cliEqual(t, "scope", row["scope"], scope)
			if format.name == "json" || row["data"] != nil {
				cliEqual(t, "data", row["data"], map[string]any{})
			}
			if format.name == "json" && len(row) != 5 {
				t.Errorf("want five row keys, got %v", row)
			}
			id := trapOracleReason(t, "id", row["id"])
			span := trapOracleReason(t, "span", row["span"])
			if id != selection.reason || span != selection.reason {
				mismatch := fmt.Sprintf("want id=%s span=%s, got id=%s span=%s", selection.reason, selection.reason, id, span)
				trapOracleMismatch(t, known, cell, mismatch)
			}
		})
	}
}

// D6: check the root independently and record any surplus diagnostics
// separately from the unavailable reason for the same cell.
func trapOracleCheckDiagnostics(t *testing.T, known map[string]string, cell string, diagnostics []map[string]json.RawMessage,
	root trapOracleRoot, targets []string, text bool, errors json.RawMessage, wantErrors int) {
	t.Helper()
	wantRecords := wantErrors
	targetKey := "target"
	if text {
		wantRecords = min(1, wantErrors)
		targetKey = "targets"
	}
	if len(diagnostics) <= wantRecords {
		cliEqual(t, "end.errors", errors, wantErrors)
		trapOracleDiagnostics(t, diagnostics, root, targets, text)
		return
	}
	trapOracleDiagnostics(t, diagnostics[:wantRecords], root, targets, text)
	var extra []map[string]json.RawMessage
	for _, diagnostic := range diagnostics[wantRecords:] {
		extra = append(extra, map[string]json.RawMessage{
			"code": diagnostic["code"], "severity": diagnostic["sev"],
			"span": diagnostic["span"], "target": diagnostic[targetKey],
		})
	}
	raw, err := json.Marshal(extra)
	if err != nil {
		t.Fatal(err)
	}
	mismatch := fmt.Sprintf("want errors=%d records=%d, got errors=%s records=%d, extra=%s",
		wantErrors, wantRecords, errors, len(diagnostics), raw)
	trapOracleMismatch(t, known, cell+"/diagnostics", mismatch)
}

func trapOracleMismatch(t *testing.T, known map[string]string, cell, mismatch string) {
	t.Helper()
	if known[cell] != mismatch {
		t.Errorf("unlisted mismatch: %s %s", cell, mismatch)
		return
	}
	delete(known, cell)
	t.Logf("known mismatch: %s %s", cell, mismatch)
}

// D2, D3, D6, D7, V16: one occurrence per checked target for these global
// errors, grouped into one compact record when the targets share the root.
func trapOracleDiagnostics(t *testing.T, diagnostics []map[string]json.RawMessage, root trapOracleRoot, targets []string, text bool) {
	t.Helper()
	if root.code == "" {
		if len(diagnostics) != 0 {
			t.Errorf("want no diagnostics, got %v", diagnostics)
		}
		return
	}
	wantRecords := 1
	if !text {
		wantRecords = max(1, len(targets))
	}
	if len(diagnostics) != wantRecords {
		t.Errorf("want %d %s root records, got %d", wantRecords, root.code, len(diagnostics))
		return
	}
	for i, diagnostic := range diagnostics {
		cliEqual(t, "root code", diagnostic["code"], root.code)
		if !text || diagnostic["sev"] != nil {
			cliEqual(t, "root severity", diagnostic["sev"], "error")
		}
		cliEqual(t, "root span", diagnostic["span"], root.span)
		if len(targets) == 0 {
			continue // V4 rejected the malformed lock before target checking.
		}
		if text {
			cliEqual(t, "root targets", diagnostic["targets"], targets)
		} else {
			cliEqual(t, "root target", diagnostic["target"], targets[i])
		}
	}
}

func trapOracleReason(t *testing.T, field string, raw json.RawMessage) string {
	t.Helper()
	var reason map[string]string
	cliDecode(t, raw, &reason)
	if len(reason) != 1 || reason["unavailable"] == "" {
		t.Fatalf("%s must be an unavailable value, got %s", field, raw)
	}
	return reason["unavailable"]
}

// V25–V27: cliText already validates ordering and the compact JSON values.
func trapOracleTextRecords(out []byte, tag string) []map[string]json.RawMessage {
	var records []map[string]json.RawMessage
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		fields := bytes.Split(line, []byte{'\t'})
		if string(fields[0]) != tag {
			continue
		}
		record := make(map[string]json.RawMessage, len(fields)-1)
		for _, field := range fields[1:] {
			key, value, _ := bytes.Cut(field, []byte{'='})
			record[string(key)] = value
		}
		records = append(records, record)
	}
	return records
}

func trapOracleKnown(t *testing.T) map[string]string {
	t.Helper()
	known := make(map[string]string)
	const path = "testdata/trap_oracle_known.txt"
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return known
	}
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cell, mismatch, ok := strings.Cut(line, " ")
		if !ok || cell == "" || mismatch == "" || known[cell] != "" {
			t.Fatalf("%s:%d: expected a unique cell and exact mismatch", path, i+1)
		}
		known[cell] = mismatch
	}
	return known
}
