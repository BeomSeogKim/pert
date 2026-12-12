package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/facts"
	"pert/internal/source"
)

func TestNoallocFailedImport(t *testing.T) {
	for _, pkg := range []string{"app", "dep"} {
		t.Run(pkg, func(t *testing.T) {
			const peer = `fn peer() -> u8 { return 1u8; }`
			// The exact R27-2 source and its root-package control.
			const call = `missing::callee()`
			path := pkg + "::missing"
			src := "import " + path + `;@noalloc pub fn f() -> u8 { return ` + call + `; }`
			prog := program(t, map[string]string{"app::peer": peer})
			mod := program(t, map[string]string{pkg + "::lib": src}).Packages[0].Modules[0]
			if pkg == "app" {
				mod.Package = prog.Packages[0]
				mod.Package.Modules = append(mod.Package.Modules, mod)
			} else {
				mod.Package.Name = pkg
				mod.Src.Path = "dep/src/lib.pert"
				prog.Packages = append(prog.Packages, mod.Package)
			}
			recordNoallocImportFailure(t, prog, macTarget, mod.Src, path)
			owner := pkg + "::lib::f"
			results, costs := NoallocTarget(prog, macTarget)
			checkDependencyResults(t, prog, results, []facts.Contract{
				{Owner: "app::peer::peer", Status: "verified"},
				{Owner: owner, Declared: true, Status: "unknown"},
			}, map[string][]WitnessStep{
				owner: {{Span: noallocSpan(t, mod.Src, call), Kind: "unavailable", Owner: owner}},
			})
			if len(costs) != 0 {
				t.Errorf("derivative cost diagnostics: %+v", costs)
			}
		})
	}
}

func TestNoallocFailedImportIndependentCosts(t *testing.T) {
	const blocked = `@noalloc pub fn f() -> u8 { return missing::callee(); }`
	const allocating = `@noalloc pub fn f(a: read Allocator) -> u8 {
    _ = missing::callee();
    match alloc_bytes(a, 10usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} }
    return 1u8;
}`
	const unknown = `@noalloc pub fn f(cb: fn() -> u8) -> u8 { return missing::callee(cb()); }`
	for _, tc := range []struct {
		name, decl, params, call, site, status, code, kind string
	}{
		{"blocked", blocked, "", "lib::f()", "missing::callee()", "unknown", "", "unavailable"},
		{"allocating", allocating, "a: read Allocator", "lib::f(a)", "alloc_bytes(a, 10usize, 0u8)", "may_allocate", "COST.0001", "allocation"},
		{"unknown", unknown, "cb: fn() -> u8", "lib::f(cb)", "cb()", "unknown", "COST.0002", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const caller = "app::a::caller"
			const callee = "dep::lib::f"
			callerDecl := "@noalloc fn caller(" + tc.params + ") -> u8 { return " + tc.call + "; }"
			prog := program(t, map[string]string{"app::a": "import dep::lib;\n" + callerDecl})
			dep := program(t, map[string]string{"dep::lib": "import dep::missing;\n" + tc.decl}).Packages[0]
			dep.Name = "dep"
			depFile := dep.Modules[0].Src
			depFile.Path = "dep/src/lib.pert"
			prog.Packages = append(prog.Packages, dep)
			appFile := prog.Packages[0].Modules[0].Src
			recordNoallocImportFailure(t, prog, macTarget, depFile, "dep::missing")

			// D6, C46 and P30: blocked and completed failures yield the
			// same caller witness, but only a completed failure emits COST.
			callerStep := WitnessStep{Span: noallocSpan(t, appFile, tc.call), Kind: "unavailable", Owner: caller, Callee: callee}
			calleeStep := WitnessStep{Span: noallocSpan(t, depFile, tc.site), Kind: tc.kind, Owner: callee}
			results, costs := NoallocTarget(prog, macTarget)
			checkDependencyResults(t, prog, results, []facts.Contract{
				{Owner: caller, Declared: true, Status: "unknown"},
				{Owner: callee, Declared: true, Status: tc.status},
			}, map[string][]WitnessStep{caller: {callerStep}, callee: {calleeStep}})
			if tc.code == "" {
				if len(costs) != 0 {
					t.Errorf("derivative cost diagnostics: %+v", costs)
				}
				return
			}
			if len(costs) != 2 {
				t.Fatalf("cost diagnostics: %+v, want one for %s and one for %s", costs, caller, callee)
			}
			checkDependencyCost(t, costs[0], "COST.0002", caller, noallocSpan(t, appFile, callerDecl), callerStep)
			checkDependencyCost(t, costs[1], tc.code, callee, noallocSpan(t, depFile, tc.decl), calleeStep)
		})
	}
}

func TestNoallocFailedImportTarget(t *testing.T) {
	const call = `(absent::callee)()`
	const src = `import app::missing as absent;
@noalloc fn f() -> u8 {
    if target::os == target::Os::Linux { return ` + call + `; }
    return 1u8;
}
@noalloc fn caller() -> u8 { return (f)(); }
@noalloc fn peer() -> u8 { return 2u8; }
`
	for _, target := range []string{macTarget, linuxTarget} {
		t.Run(target, func(t *testing.T) {
			prog := program(t, map[string]string{"app::a": src})
			file := prog.Packages[0].Modules[0].Src
			recordNoallocImportFailure(t, prog, target, file, "app::missing")
			results, costs := NoallocTarget(prog, target)
			if len(costs) != 0 {
				t.Errorf("derivative cost diagnostics: %+v", costs)
			}
			const callee = "app::a::f"
			const caller = "app::a::caller"
			status := "verified"
			witnesses := map[string][]WitnessStep{}
			if target == linuxTarget {
				status = "unknown"
				terminal := WitnessStep{Span: noallocSpan(t, file, call), Kind: "unavailable", Owner: callee}
				witnesses[callee] = []WitnessStep{terminal}
				witnesses[caller] = []WitnessStep{
					{Span: noallocSpan(t, file, "(f)()"), Kind: "call", Owner: caller, Callee: callee},
					terminal,
				}
			}
			want := []facts.Contract{
				{Owner: callee, Declared: true, Status: status},
				{Owner: caller, Declared: true, Status: status},
				{Owner: "app::a::peer", Declared: true, Status: "verified"},
			}
			var got []facts.Contract
			for _, result := range results {
				owner := result.Func.Module.Path + "::" + result.Func.Name()
				got = append(got, facts.Contract{Owner: owner, Declared: result.Declared, Status: result.Status})
				if !slices.Equal(result.Witness, witnesses[owner]) {
					t.Errorf("%s witness %+v, want %+v", owner, result.Witness, witnesses[owner])
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("results %+v, want %+v", got, want)
			}
			if rows := Facts(prog, target).Contracts; !slices.Equal(rows, want) {
				t.Errorf("contracts %+v, want %+v", rows, want)
			}
		})
	}
}

func recordNoallocImportFailure(t *testing.T, prog *Program, target string, file *source.File, path string) {
	t.Helper()
	findings := Collect(prog)
	findings = append(findings, Resolve(prog)...)
	findings = append(findings, DeclTypesTarget(prog, target)...)
	findings = append(findings, Bodies(prog, prog.TargetDescriptor(target).PointerBits)...)
	if reports := prog.SelectTargetArms([]string{macTarget, linuxTarget}); len(reports) != 0 {
		t.Fatalf("unchecked target arms: %+v", reports)
	}
	findings = Cascades(prog.TargetFindings(findings, target))
	if len(findings) != 1 || findings[0].Code != "NAME.0001" || findings[0].Sev != diag.Error ||
		findings[0].Target != target || findings[0].Span != diag.FromSource(noallocSpan(t, file, path)) {
		t.Fatalf("semantic diagnostics: %+v, want only NAME.0001 at the import of %s", findings, path)
	}
	prog.RecordCheckFailures(findings)
}
