package check

import (
	"slices"
	"testing"
)

// C32 and C48–C51: a named call uses its own declaration, while a general
// call sees matching formed values and adds exactly one invocation step.
func TestNoallocCallbackCalls(t *testing.T) {
	rs, codes := noallocTyped(t, map[string]string{
		"app::codec": `
@noalloc pub fn calm(p: RawPtr<u8>) {}
@noalloc @trusted("fixture") pub fn assumed(p: RawPtr<u8>) { raw_store(p, 1u8); }
`,
		"app::hot": `
import app::codec;
@noalloc @trusted("different signature") fn a_decoy(p: RawPtr<u16>) { raw_store(p, 2u16); }
@noalloc @trusted("never formed") fn b_unformed(p: RawPtr<u8>) { raw_store(p, 3u8); }
@noalloc fn ordinary(p: RawPtr<u8>) {
    let cb: fn(RawPtr<u8>) = (codec::calm);
    ((cb))(p);
}
@noalloc fn named(p: RawPtr<u8>) {
    let cb: @noalloc fn(RawPtr<u8>) = (codec::calm);
    ((cb))(p);
}
@noalloc fn imported(p: RawPtr<u8>) {
    let cb: @noalloc fn(RawPtr<u8>) = (codec::assumed);
    (((cb)))(p);
}
@noalloc fn general(cb: @noalloc fn(RawPtr<u8>), p: RawPtr<u8>) { (cb)(p); }
@noalloc fn isolate(cb: @noalloc fn(RawPtr<u32>), p: RawPtr<u32>) { cb(p); }
@noalloc fn cycle(p: RawPtr<u8>) { general(cycle, p); }
fn form() { let cb = a_decoy; _ = cb; }
`,
	})
	if codes != "" {
		t.Fatalf("diagnostics: %s", codes)
	}
	const hot = "app::hot::"
	const codec = "app::codec::"
	for _, name := range []string{"ordinary", "named", "isolate"} {
		checkNoallocCallback(t, rs[hot+name], "verified", nil)
	}
	checkNoallocCallback(t, rs[hot+"imported"], "trust_dependent", []WitnessStep{
		{Span: noallocSpan(t, rs[hot+"imported"].Func.Module.Src, "(((cb)))(p)"), Kind: "call", Owner: hot + "imported", Callee: codec + "assumed"},
		{Span: noallocSpan(t, rs[codec+"assumed"].Func.Module.Src, "raw_store(p, 1u8)"), Kind: "unavailable", Owner: codec + "assumed"},
	})
	general := WitnessStep{Span: noallocSpan(t, rs[hot+"general"].Func.Module.Src, "(cb)(p)"), Kind: "call", Owner: hot + "general", Callee: codec + "assumed"}
	terminal := WitnessStep{Span: noallocSpan(t, rs[codec+"assumed"].Func.Module.Src, "raw_store(p, 1u8)"), Kind: "unavailable", Owner: codec + "assumed"}
	checkNoallocCallback(t, rs[hot+"general"], "trust_dependent", []WitnessStep{general, terminal})
	checkNoallocCallback(t, rs[hot+"cycle"], "trust_dependent", []WitnessStep{
		{Span: noallocSpan(t, rs[hot+"cycle"].Func.Module.Src, "general(cycle, p)"), Kind: "call", Owner: hot + "cycle", Callee: hot + "general"},
		general, terminal,
	})
}

func TestNoallocCallbackConversion(t *testing.T) {
	rs, codes := noallocTyped(t, map[string]string{
		"app::codec": `
@noalloc @trusted("different result") fn a_decoy(p: RawPtr<u8>) -> u8 { raw_store(p, 2u8); return 2u8; }
@trusted("admitted on return") fn returned(p: RawPtr<u8>) { raw_store(p, 3u8); }
fn form() { let cb = a_decoy; _ = cb; }
fn promote() -> @noalloc fn(RawPtr<u8>) {
    let cb: fn(RawPtr<u8>) = (returned);
    return (cb);
}
`,
		"app::hot": `
@trusted("fixture") fn admitted(p: RawPtr<u8>) { raw_store(p, 1u8); }
@noalloc fn named(p: RawPtr<u8>) {
    let cb: @noalloc fn(RawPtr<u8>) = ((admitted));
    (cb)(p);
}
@noalloc fn invoke(cb: @noalloc fn(RawPtr<u8>), p: RawPtr<u8>) { cb(p); }
`,
	})
	if codes != "" {
		t.Fatalf("diagnostics: %s", codes)
	}
	const mod = "app::hot::"
	const returned = "app::codec::returned"
	file := rs[mod+"admitted"].Func.Module.Src
	checkNoallocCallback(t, rs[mod+"named"], "trust_dependent", []WitnessStep{
		{Span: noallocSpan(t, file, "(cb)(p)"), Kind: "call", Owner: mod + "named", Callee: mod + "admitted"},
		{Span: noallocSpan(t, file, "raw_store(p, 1u8)"), Kind: "unavailable", Owner: mod + "admitted"},
	})
	checkNoallocCallback(t, rs[mod+"invoke"], "trust_dependent", []WitnessStep{
		{Span: noallocSpan(t, file, "cb(p)"), Kind: "call", Owner: mod + "invoke", Callee: returned},
		{Span: noallocSpan(t, rs[returned].Func.Module.Src, "raw_store(p, 3u8)"), Kind: "unavailable", Owner: returned},
	})
}

// C46 and D6 still apply to a C32 call across modules. A completed bad
// proof reports at the invocation, while a blocked proof keeps its premise.
func TestNoallocCallbackBoundary(t *testing.T) {
	const bad = `@noalloc fn bad() -> u8 { let cb = (lib::bad); return (cb)(1u8); }`
	prog, app, dep := noallocDependencyProgram(t, "import dep::lib;\n"+bad+`
@noalloc fn blocked() -> u8 { let cb = (lib::blocked); return (cb)(2u8); }
`, `
@noalloc pub fn bad(x: u8) -> u8 { drop(x); return x; }
@noalloc pub fn blocked(x: u8) -> u8 { return x == 0u8; }
`)
	if ds := DeclTypesTarget(prog, macTarget); len(ds) != 0 {
		t.Fatalf("declaration types: %v", ds)
	}
	findings := prog.TargetFindings(Bodies(prog, 64), macTarget)
	if len(findings) != 1 || findings[0].Code != "TYPE.0001" {
		t.Fatalf("typing: %v, want TYPE.0001", findings)
	}
	prog.RecordCheckFailures(findings)
	results, costs := NoallocTarget(prog, macTarget)
	badCall := WitnessStep{Span: noallocSpan(t, app, "(cb)(1u8)"), Kind: "unavailable", Owner: "app::a::bad", Callee: "dep::lib::bad"}
	blockedCall := WitnessStep{Span: noallocSpan(t, app, "(cb)(2u8)"), Kind: "unavailable", Owner: "app::a::blocked", Callee: "dep::lib::blocked"}
	checkNoallocCallback(t, results[0], "unknown", []WitnessStep{badCall})
	checkNoallocCallback(t, results[1], "unknown", []WitnessStep{blockedCall})
	if len(costs) != 2 {
		t.Fatalf("allocation diagnostics: %v, want COST.0002 in bad and its caller", costs)
	}
	checkDependencyCost(t, costs[0], "COST.0002", "app::a::bad", noallocSpan(t, app, bad), badCall)
	checkDependencyCost(t, costs[1], "COST.0002", "dep::lib::bad", noallocSpan(t, dep, `@noalloc pub fn bad(x: u8) -> u8 { drop(x); return x; }`),
		WitnessStep{Span: noallocSpan(t, dep, "drop(x)"), Kind: "unavailable", Owner: "dep::lib::bad"})
}

func checkNoallocCallback(t *testing.T, got NoallocResult, status string, witness []WitnessStep) {
	t.Helper()
	if got.Status != status || !slices.Equal(got.Witness, witness) {
		t.Errorf("%s: %s %v, want %s %v", got.Func.Name(), got.Status, got.Witness, status, witness)
	}
}
