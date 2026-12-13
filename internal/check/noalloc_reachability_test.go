package check

import (
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

// C3, C27 and C52: the exact V288 source keeps cb() as its sole witness.
func TestNoallocReachabilityPostReturn(t *testing.T) {
	const src = `@trusted("raw obligation") fn f(p: RawPtr<u8>, cb: fn()) {
	cb();
	return;
	raw_store(p, 9u8);
}`
	results, costs := typedNoallocOrigins(t, program(t, map[string]string{"app::z": src}))
	if len(costs) != 0 {
		t.Fatalf("allocation diagnostics: %v", costs)
	}
	const owner = "app::z::f"
	f := results[owner]
	checkNoallocCallback(t, f, "unknown", []WitnessStep{
		{Owner: owner, Kind: "unavailable", Span: noallocSpan(t, f.Func.Module.Src, "cb()")},
	})
	checkNoallocOrigins(t, f, nil)
}

func TestNoallocReachabilityTransfers(t *testing.T) {
	const foreign = `@assume_noalloc("foreign basis") @unsafe_call("call") @authority(none) @assume_abi("ABI")
extern(C, "observe") fn observe() -> u8;`
	const src = `
@trusted("body obligation") fn reachable(p: RawPtr<u8>) { raw_store(p, 1u8); return; }
@trusted("body obligation") fn nested(p: RawPtr<u8>, flag: bool) {
    if flag {
        if flag { return; } else { return; }
        raw_store(p, 2u8);
    } else { return; }
    raw_store(p, 3u8);
}
@trusted("body obligation") fn both(p: RawPtr<u8>, flag: bool) {
    if flag { return; } else { return; }
    raw_store(p, 4u8);
}
@trusted("body obligation") fn partial(p: RawPtr<u8>, flag: bool) {
    if flag { return; }
    raw_store(p, 5u8);
}
@trusted("body obligation") fn ternary(p: RawPtr<u8>, flag: bool) -> u8 {
    _ = if flag { return 1u8 } else { return 2u8 };
    raw_store(p, 6u8);
    return 3u8;
}
@trusted("body obligation") fn dead_foreign() { return; _ = observe(); }
@trusted("body obligation") fn return_operand() -> u8 { return (observe)(); }
@trusted("body obligation") fn loop_transfer(p: RawPtr<u8>, flag: bool) {
    while flag {
        if flag { break; } else { continue; }
        raw_store(p, 7u8);
    }
    raw_store(p, 8u8);
}
@trusted("body obligation") fn infinite(p: RawPtr<u8>) {
    while true { continue; }
    raw_store(p, 9u8);
}
@trusted("body obligation") fn while_break(p: RawPtr<u8>) {
    while true { break; }
    raw_store(p, 10u8);
}
`
	rs, costs := typedNoallocOrigins(t, program(t, map[string]string{"app::z": src + foreign}))
	if len(costs) != 0 {
		t.Fatalf("allocation diagnostics: %v", costs)
	}
	const mod = "app::z::"
	for _, name := range []string{"nested", "both", "ternary", "dead_foreign", "infinite"} {
		checkNoallocCallback(t, rs[mod+name], "verified", nil)
		checkNoallocOrigins(t, rs[mod+name], nil)
	}
	for _, tc := range []struct{ name, call string }{
		{"reachable", "raw_store(p, 1u8)"},
		{"partial", "raw_store(p, 5u8)"},
		{"loop_transfer", "raw_store(p, 8u8)"},
		{"while_break", "raw_store(p, 10u8)"},
	} {
		checkReachableRawOrigin(t, rs[mod+tc.name], mod+tc.name, tc.call)
	}
	f := rs[mod+"return_operand"]
	file := f.Func.Module.Src
	origin := NoallocAssumption{Owner: mod + "observe", Span: noallocSpan(t, file, foreign), Basis: "foreign basis"}
	checkNoallocOrigins(t, f, []NoallocAssumption{origin})
	checkNoallocCallback(t, f, "trust_dependent", []WitnessStep{
		{Owner: mod + "return_operand", Callee: origin.Owner, Kind: "call", Span: noallocSpan(t, file, "(observe)()")},
		{Owner: origin.Owner, Kind: "unavailable", Span: origin.Span},
	})
}

func TestNoallocReachabilityBranches(t *testing.T) {
	const src = `
const LIMIT: u8 = 1u8 + 1u8;
@trusted("body obligation") fn literal(p: RawPtr<u8>) {
    if false { raw_store(p, 1u8); }
}
@trusted("body obligation") fn evaluated(p: RawPtr<u8>) {
    if LIMIT == 2u8 { return; }
    raw_store(p, 2u8);
}
@trusted("body obligation") fn while_false(p: RawPtr<u8>) {
    while LIMIT < 2u8 { raw_store(p, 3u8); }
}
@trusted("body obligation") fn match_value(p: RawPtr<u8>) {
    _ = match LIMIT { 2u8 => 0u8, _ => read_raw(p) };
}
@trusted("body obligation") fn short_circuit(p: RawPtr<u8>) {
    _ = LIMIT < 2u8 && read_raw(p) == 0u8;
    _ = LIMIT == 2u8 || read_raw(p) == 0u8;
}
@trusted("body obligation") fn target_call(p: RawPtr<u8>) {
    if target::os == target::Os::Linux { raw_store(p, 4u8); }
}
@trusted("body obligation") fn target_transfer(p: RawPtr<u8>) {
    if target::os == target::Os::Linux { return; }
    raw_store(p, 5u8);
}
@trusted("body obligation") fn target_loop(p: RawPtr<u8>) {
    while target::os == target::Os::Linux { raw_store(p, 6u8); break; }
}
@trusted("body obligation") fn trapping_test(p: RawPtr<u8>) {
    if 1u8 / 0u8 == 0u8 { raw_store(p, 7u8); }
}
@trusted("read obligation") fn read_raw(p: RawPtr<u8>) -> u8 {
    raw_store(p, 8u8);
    return 0u8;
}
`
	for _, target := range []string{macTarget, linuxTarget} {
		t.Run(target, func(t *testing.T) {
			prog := program(t, map[string]string{"app::z": src})
			collectReachabilityFindings(t, prog)
			if reports := prog.SelectTargetArms([]string{macTarget, linuxTarget}); len(reports) != 0 {
				t.Fatalf("target coverage: %v", reports)
			}
			results, costs := NoallocTarget(prog, target)
			if len(costs) != 0 {
				t.Fatalf("allocation diagnostics: %v", costs)
			}
			for _, r := range results {
				owner := "app::z::" + r.Func.Name()
				switch r.Func.Name() {
				case "target_call":
					if target == linuxTarget {
						checkReachableRawOrigin(t, r, owner, "raw_store(p, 4u8)")
						continue
					}
				case "target_transfer":
					if target == macTarget {
						checkReachableRawOrigin(t, r, owner, "raw_store(p, 5u8)")
						continue
					}
				case "target_loop":
					if target == linuxTarget {
						checkReachableRawOrigin(t, r, owner, "raw_store(p, 6u8)")
						continue
					}
				case "trapping_test":
					checkReachableRawOrigin(t, r, owner, "raw_store(p, 7u8)")
					continue
				case "read_raw":
					continue
				}
				checkNoallocCallback(t, r, "verified", nil)
				checkNoallocOrigins(t, r, nil)
			}
		})
	}
}

func TestNoallocReachabilityStaticChecks(t *testing.T) {
	const src = `
@assume_noalloc("foreign basis") @unsafe_call("call") @authority(none) @assume_abi("ABI")
extern(C, "observe") fn observe();
@trusted("body obligation") fn candidate() { observe(); }
@noalloc @trusted("body obligation") fn declared() { observe(); }
@noalloc fn calm() {}
fn dead_formation() {
    return;
    let direct = declared;
    let promoted: @noalloc fn() = candidate;
    _ = direct;
    _ = promoted;
}
fn dead_conversion(ordinary: fn()) {
    if false {
        let promoted: @noalloc fn() = (ordinary);
        _ = promoted;
    }
}
fn reached(cb: @noalloc fn()) { cb(); }
fn form_calm() { let cb = calm; _ = cb; }
`
	prog := program(t, map[string]string{"app::z": src})
	collectReachabilityFindings(t, prog)
	results, costs := NoallocTarget(prog, macTarget)
	file := prog.Packages[0].Modules[0].Src
	if len(costs) != 1 || costs[0].Code != "COST.0003" ||
		costs[0].Span != diag.FromSource(noallocSpan(t, file, "(ordinary)")) {
		t.Fatalf("allocation diagnostics: %v, want independent dead C6 error", costs)
	}
	for _, r := range results {
		switch r.Func.Name() {
		case "dead_formation", "reached":
			checkNoallocCallback(t, r, "verified", nil)
			checkNoallocOrigins(t, r, nil)
		}
	}

	invalid := program(t, map[string]string{"app::z": `
fn bad() {
    return;
    if false { let value: u8 = false; _ = value; }
}
`})
	ds := Collect(invalid)
	ds = append(ds, Resolve(invalid)...)
	ds = append(ds, DeclTypes(invalid)...)
	ds = append(ds, Bodies(invalid, 64)...)
	invalidFile := invalid.Packages[0].Modules[0].Src
	assignment := noallocSpan(t, invalidFile, "false; _ = value;")
	span := source.Span{File: invalidFile, Start: assignment.Start, End: assignment.Start + len("false")}
	if len(ds) != 1 || ds[0].Code != "TYPE.0001" || ds[0].Span != diag.FromSource(span) {
		t.Fatalf("static diagnostics: %v, want TYPE.0001 at %v", ds, span)
	}
}

func collectReachabilityFindings(t *testing.T, prog *Program) {
	t.Helper()
	ds := Collect(prog)
	ds = append(ds, Resolve(prog)...)
	ds = append(ds, DeclTypes(prog)...)
	ds = append(ds, Bodies(prog, 64)...)
	ds = append(ds, Authority(prog)...)
	if len(ds) != 0 {
		t.Fatalf("semantic diagnostics: %v", ds)
	}
}

func checkReachableRawOrigin(t *testing.T, r NoallocResult, owner, call string) {
	t.Helper()
	span := noallocSpan(t, r.Func.Module.Src, call)
	checkNoallocCallback(t, r, "trust_dependent", []WitnessStep{
		{Owner: owner, Kind: "unavailable", Span: span},
	})
	checkNoallocOrigins(t, r, []NoallocAssumption{
		{Owner: owner, Span: span, Basis: "body obligation"},
	})
}
