package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/syntax"
	"pert/internal/types"
)

const (
	macTarget   = "aarch64-apple-darwin"
	linuxTarget = "x86_64-unknown-linux-gnu"
)

// targetProgram checks src up to Bodies and selects the arms of targets.
func targetProgram(t *testing.T, src string, targets ...string) (*Program, []diag.Occurrence, []diag.Occurrence) {
	t.Helper()
	prog := program(t, map[string]string{"app::a": src})
	ds := Collect(prog)
	ds = append(ds, Resolve(prog)...)
	ds = append(ds, DeclTypes(prog)...)
	ds = append(ds, Bodies(prog, 64)...)
	return prog, ds, prog.SelectTargetArms(targets)
}

func occurrenceCodes(ds []diag.Occurrence) []string {
	var codes []string
	for _, d := range ds {
		codes = append(codes, d.Code+"@"+d.Target)
	}
	return codes
}

// G8, G27: the pinned constants and the target enum members resolve and
// have the built-in enum types.
func TestTargetConstantTypes(t *testing.T) {
	src := "fn f() -> u8 { let a: target::Arch = target::arch; _ = a; _ = target::abi == target::Abi::Gnu; " +
		"if target::os == target::Os::Linux { return 1; } return 2; }"
	prog, ds, _ := targetProgram(t, src, macTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	got := map[string]string{}
	for e, typ := range prog.Info.Types {
		if p, ok := e.(*syntax.PathExpr); ok && len(p.Path.Segs) > 1 {
			got[p.Path.Segs[len(p.Path.Segs)-1].Name] = typ.String()
		}
	}
	want := map[string]string{"arch": "target::Arch", "abi": "target::Abi", "Gnu": "target::Abi", "os": "target::Os", "Linux": "target::Os"}
	for name, typ := range want {
		if got[name] != typ {
			t.Errorf("%s has type %q, want %q", name, got[name], typ)
		}
	}
	if obj, ok := prog.Info.Uses[findIdent(prog, "os")].(*TargetConst); !ok || obj.Type.Obj.Kind != types.EnumType {
		t.Errorf("target::os resolves to %T", prog.Info.Uses[findIdent(prog, "os")])
	}
}

func findIdent(prog *Program, name string) *syntax.Ident {
	for id := range prog.Info.Uses {
		if id.Name == name {
			return id
		}
	}
	return nil
}

// G10, F13: a match on target::os checks one arm per target, and an arm
// that no declared target selects is reported once without a target.
func TestTargetMatchSelectsOneArmPerTarget(t *testing.T) {
	src := "fn width() -> usize { return match target::os { target::Os::Windows => 2, target::Os::Linux => 1, target::Os::Macos => 1 }; }"
	prog, ds, unchecked := targetProgram(t, src, macTarget, linuxTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	if len(unchecked) != 1 || unchecked[0].Code != "TARGET.0002" || unchecked[0].Sev != diag.Report || unchecked[0].Target != "" {
		t.Fatalf("unchecked arms %+v", unchecked)
	}
	span := unchecked[0].Span.(diag.Span)
	if text := spanText(prog, 0, span.Start, span.End); text != "target::Os::Windows => 2" {
		t.Errorf("reported arm %q", text)
	}
	for target, excluded := range map[string]int{macTarget: 2, linuxTarget: 2} {
		if n := len(prog.excludedArms[target].spans); n != excluded {
			t.Errorf("%s excludes %d arms, want %d", target, n, excluded)
		}
	}
	if _, _, unchecked := targetProgram(t, src, macTarget, linuxTarget, "x86_64-pc-windows-msvc"); len(unchecked) != 0 {
		t.Errorf("all three targets leave %+v", unchecked)
	}
}

// G9: a finding inside an arm belongs only to the targets that check it.
func TestTargetFindingsInsideArm(t *testing.T) {
	src := "fn f() { if target::os == target::Os::Linux { let y: u8 = true; _ = y; } }"
	prog, ds, unchecked := targetProgram(t, src, macTarget, linuxTarget)
	if len(unchecked) != 0 {
		t.Fatalf("unchecked arms %+v", unchecked)
	}
	var got []diag.Occurrence
	for _, target := range []string{macTarget, linuxTarget} {
		got = append(got, prog.TargetFindings(ds, target)...)
	}
	if codes := occurrenceCodes(got); !slices.Equal(codes, []string{"TYPE.0001@" + linuxTarget}) {
		t.Fatalf("findings %v", codes)
	}
}

// G10 and the checked-arm term: only a target-dependent condition
// excludes an arm, also through a named constant or an operand that
// evaluation does not reach.
func TestTargetDependence(t *testing.T) {
	cases := []struct {
		name, src string
		unchecked int
	}{
		{"ordinary constant", "fn f() { if false { _ = 1u8; } }", 0},
		{"short circuit", "fn f() { if false && target::os == target::Os::Linux { _ = 1u8; } }", 1},
		{"through a constant", "const LINUX: bool = target::os == target::Os::Windows; fn f() { if LINUX { _ = 1u8; } else { _ = 2u8; } }", 1},
		{"shared match alternative", "fn f() { if match target::os { target::Os::Windows | target::Os::Linux => true, target::Os::Macos => true } { _ = 1u8; } else { _ = 2u8; } }", 1},
		{"else if", "fn f() { if target::os == target::Os::Windows { _ = 1u8; } else if target::arch == target::Arch::Aarch64 { _ = 2u8; } else { _ = 3u8; } }", 1},
		{"value", "fn f() -> u8 { return if target::abi != target::Abi::Msvc { 1 } else { 2 }; }", 1},
		{"not constant", "fn f(b: bool) { if b && target::os == target::Os::Linux { _ = 1u8; } }", 0},
		{"not constant after a decided operand", "fn f(b: bool) { if target::os == target::Os::Windows && b { _ = 1u8; } }", 0},
		{"call", "fn g() -> bool { return true; } fn f() { if target::os == target::Os::Windows && g() { _ = 1u8; } }", 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, ds, unchecked := targetProgram(t, test.src, macTarget, linuxTarget)
			if len(ds) != 0 {
				t.Fatalf("diagnostics %+v", ds)
			}
			if len(unchecked) != test.unchecked {
				t.Fatalf("unchecked arms %+v, want %d", unchecked, test.unchecked)
			}
		})
	}
}

// G9, G10: a move in an arm a target excludes does not reach that
// target's later read.
func TestTargetOwnershipSkipsExcludedArm(t *testing.T) {
	src := "fn f(x: [u8; 1]) { if target::os == target::Os::Linux { _ = ((x)); } _ = x; }"
	prog, ds, _ := targetProgram(t, src, macTarget, linuxTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	for expr, typ := range prog.Info.Types {
		if outer, ok := expr.(*syntax.ParenExpr); ok {
			if marker, ok := outer.X.(*syntax.ParenExpr); ok {
				move := &syntax.MoveExpr{Place: marker.X, Sp: marker.Sp}
				outer.X = move
				prog.Info.Types[move] = typ
			}
		}
	}
	var got []diag.Occurrence
	for _, target := range []string{macTarget, linuxTarget} {
		got = append(got, OwnershipTarget(prog, target)...)
	}
	if codes := occurrenceCodes(got); !slices.Equal(codes, []string{"OWN.0002@" + linuxTarget}) {
		t.Fatalf("ownership %v", codes)
	}
}

// P24: an excluded arm contributes no fact row for its target, and an
// error recorded for one target leaves the other target's facts complete.
func TestTargetFactsExcludeArm(t *testing.T) {
	src := "fn g() {} fn f() { if target::os == target::Os::Linux { g(); } }"
	prog, ds, _ := targetProgram(t, src, macTarget, linuxTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	calls := func(target string) int {
		n := 0
		for _, c := range Facts(prog, target).Calls {
			if c.Owner == "app::a::f" && c.To == "app::a::g" {
				n++
			}
		}
		return n
	}
	if mac, linux := calls(macTarget), calls(linuxTarget); mac != 0 || linux != 1 {
		t.Fatalf("calls of g: %d on %s, %d on %s", mac, macTarget, linux, linuxTarget)
	}

	failure := diag.Occurrence{Code: "TYPE.0001", Sev: diag.Error, Target: linuxTarget,
		Span: diag.FromSource(prog.Packages[0].Modules[0].File.Decls[1].(*syntax.FnDecl).Sp)}
	prog.RecordCheckFailures([]diag.Occurrence{failure})
	if len(Facts(prog, macTarget).Incomplete) != 0 || len(Facts(prog, linuxTarget).Incomplete) == 0 {
		t.Fatalf("incomplete edges: %v on %s, %v on %s",
			Facts(prog, macTarget).Incomplete, macTarget, Facts(prog, linuxTarget).Incomplete, linuxTarget)
	}
}

// T29, G10: a condition with a non-constant operand excludes nothing, even
// where evaluation would stop before reaching it.
func TestTargetNonConstantConditionKeepsArm(t *testing.T) {
	src := "fn f(b: bool) { if target::os == target::Os::Linux && b { let y: u8 = true; _ = y; } }"
	prog, ds, unchecked := targetProgram(t, src, macTarget)
	if len(unchecked) != 0 {
		t.Fatalf("unchecked arms %+v", unchecked)
	}
	if codes := occurrenceCodes(prog.TargetFindings(ds, macTarget)); !slices.Equal(codes, []string{"TYPE.0001@" + macTarget}) {
		t.Fatalf("findings %v", codes)
	}
}

// G9, G10: an assignment in an arm a target excludes does not reach that
// target's later return, so only Linux returns a view of the wrong origin.
func TestTargetLoansSkipExcludedArm(t *testing.T) {
	src := "fn f(x: View<Text>, y: View<Text>) -> View<Text> from x { var z = x; " +
		"if target::os == target::Os::Linux { z = y; } return z; }"
	prog, ds, _ := targetProgram(t, src, macTarget, linuxTarget)
	if len(ds) != 0 {
		t.Fatalf("diagnostics %+v", ds)
	}
	var got []diag.Occurrence
	for _, target := range []string{macTarget, linuxTarget} {
		got = append(got, LoansTarget(prog, target)...)
	}
	if codes := occurrenceCodes(got); !slices.Equal(codes, []string{"LOAN.0006@" + linuxTarget}) {
		t.Fatalf("loans %v", codes)
	}
}
