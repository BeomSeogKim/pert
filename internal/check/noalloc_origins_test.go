package check

import (
	"slices"
	"testing"

	"pert/internal/diag"
	"pert/internal/source"
)

// C32, C46, C47, C52 and V35: an M3-shaped chain follows a qualified
// ordinary binding across packages and retains both origins through a cycle.
func TestNoallocOriginsQualified(t *testing.T) {
	const alpha = `@assume_noalloc("alpha \"proof\"")
@unsafe_call("call contract") @authority(none) @assume_abi("alpha ABI")
extern(C, "alpha") fn alpha();`
	const beta = `@assume_noalloc("beta \\ proof")
@unsafe_call("call contract") @authority(none) @assume_abi("beta ABI")
extern(C, "beta") fn beta();`
	const overridden = `@noalloc fn overridden(cb: fn()) { q(); cb(); }`
	const broken = `@noalloc @trusted("wrapper") pub fn broken(cb: fn()) { alpha(); cb(); }`
	const allocated = `@noalloc fn allocated(a: read Allocator) {
    q();
    match alloc_bytes(a, 1usize, 0u8) { Ok(b) => { _ = b; }, Err(_) => {} }
}`
	app := program(t, map[string]string{
		"app::q": "import app::s;\n" + `
@noalloc pub fn q() { s::s(); }
` + overridden + "\n" + allocated + `
@noalloc fn verified() {}
`,
		"app::s": `import app::l;
@noalloc pub fn s() { l::l(); }`,
		"app::l": `import dep::lib;
@noalloc pub fn l() {
    let h: fn(bool) = (lib::h);
    ((h))(true);
}
fn hidden() { lib::hidden(); }
fn broken(cb: fn()) { lib::broken(cb); }
`,
	})
	dep := program(t, map[string]string{"dep::lib": alpha + "\n" + beta + `
@assume_noalloc("unrelated") @unsafe_call("call contract") @authority(none) @assume_abi("decoy ABI")
extern(C, "decoy") fn decoy();
@noalloc @trusted("wrapper") pub fn h(flag: bool) {
    (beta)();
    if flag { recur(); }
}
@trusted("recursive wrapper") fn recur() {
    alpha();
    beta();
    h(false);
}
@trusted("wrapper") pub fn hidden() { alpha(); }
` + broken}).Packages[0]
	dep.Name = "dep"
	file := dep.Modules[0].Src
	file.Path = "dep/src/lib.pert"
	app.Packages = append(app.Packages, dep)
	rs, costs := typedNoallocOrigins(t, app)
	if len(costs) != 3 {
		t.Fatalf("allocation diagnostic count: %d, want 3", len(costs))
	}
	const (
		q = "app::q::q"
		s = "app::s::s"
		l = "app::l::l"
		h = "dep::lib::h"
		a = "dep::lib::alpha"
		b = "dep::lib::beta"
	)
	want := []NoallocAssumption{
		{Owner: a, Span: noallocSpan(t, file, alpha), Basis: `alpha "proof"`},
		{Owner: b, Span: noallocSpan(t, file, beta), Basis: `beta \ proof`},
	}
	for _, id := range []string{q, s, l, h, "dep::lib::recur", "app::q::overridden", "app::q::allocated"} {
		checkNoallocOrigins(t, rs[id], want)
	}
	for _, id := range []string{a, "dep::lib::hidden", "dep::lib::broken"} {
		checkNoallocOrigins(t, rs[id], want[:1])
	}
	checkNoallocOrigins(t, rs[b], want[1:])
	for _, id := range []string{"app::q::verified", "app::l::hidden", "app::l::broken"} {
		checkNoallocOrigins(t, rs[id], nil)
	}

	qFile, sFile, lFile := rs[q].Func.Module.Src, rs[s].Func.Module.Src, rs[l].Func.Module.Src
	path := []WitnessStep{
		{Owner: q, Callee: s, Kind: "call", Span: noallocSpan(t, qFile, "s::s()")},
		{Owner: s, Callee: l, Kind: "call", Span: noallocSpan(t, sFile, "l::l()")},
		{Owner: l, Callee: h, Kind: "call", Span: noallocSpan(t, lFile, "((h))(true)")},
		{Owner: h, Callee: b, Kind: "call", Span: noallocSpan(t, file, "(beta)()")},
		{Owner: b, Kind: "unavailable", Span: want[1].Span},
	}
	for i, id := range []string{q, s, l, h, b} {
		checkNoallocCallback(t, rs[id], "trust_dependent", path[i:])
	}
	checkNoallocCallback(t, rs[a], "trust_dependent", []WitnessStep{
		{Owner: a, Kind: "unavailable", Span: want[0].Span},
	})
	if !rs[q].Declared || rs[a].Declared || rs[b].Declared {
		t.Error("wrong declared flags for the promise or foreign selections")
	}
	checkNoallocCallback(t, rs["app::q::verified"], "verified", nil)
	for _, tc := range []struct {
		id, callee, site, kind, status, code string
		file                                 *source.File
		decl                                 string
	}{
		{"app::q::overridden", "", "cb()", "unavailable", "unknown", "COST.0002", qFile, overridden},
		{"app::q::allocated", "", "alloc_bytes(a, 1usize, 0u8)", "allocation", "may_allocate", "COST.0001", qFile, allocated},
		{"app::l::hidden", "dep::lib::hidden", "lib::hidden()", "unavailable", "unknown", "", lFile, ""},
		{"app::l::broken", "dep::lib::broken", "lib::broken(cb)", "unavailable", "unknown", "", lFile, ""},
		{"dep::lib::broken", "", "cb()", "unavailable", "unknown", "COST.0002", file, broken},
	} {
		result := rs[tc.id]
		var span source.Span
		if tc.decl == "" {
			span = noallocSpan(t, tc.file, tc.site)
		} else {
			span = noallocSpan(t, tc.file, tc.decl)
			inner := noallocSpan(t, &source.File{Bytes: []byte(tc.decl)}, tc.site)
			span.Start, span.End = span.Start+inner.Start, span.Start+inner.End
		}
		step := WitnessStep{Owner: tc.id, Callee: tc.callee, Kind: tc.kind, Span: span}
		checkNoallocCallback(t, result, tc.status, []WitnessStep{step})
		if tc.code != "" {
			decl := noallocSpan(t, tc.file, tc.decl)
			var matched bool
			for _, cost := range costs {
				if cost.Code == tc.code && cost.Span == diag.FromSource(decl) {
					checkDependencyCost(t, cost, tc.code, tc.id, decl, step)
					matched = true
				}
			}
			if !matched {
				t.Errorf("%s: missing %s", tc.id, tc.code)
			}
		}
	}

	if len(rs[q].Assumptions) == len(want) {
		rs[q].Assumptions[0].Basis = "changed"
		checkNoallocOrigins(t, rs[s], want)
		checkNoallocOrigins(t, rs[a], want[:1])
	}
}

// C6, C48–C53: only invoked formations of the right type supply raw
// origins. The A11 obligation belongs to each reached primitive call.
func TestNoallocOriginsCallbacksAndExclusions(t *testing.T) {
	const abi = `@unsafe_call("call contract") @authority(none) @assume_abi("ABI only")
extern(C, "abi") fn abi();`
	rs, costs := typedNoallocOrigins(t, program(t, map[string]string{
		"app::a": `
@noalloc @trusted("call \"raw\"") pub fn direct(p: RawPtr<u8>) {
    ((raw_store(p, 1u8)));
    raw_store(p, 2u8);
}
@noalloc @trusted("exact-type decoy") fn unused(p: RawPtr<u8>) { raw_store(p, 3u8); }
@noalloc @trusted("different type") fn wrong(p: RawPtr<u16>) { raw_store(p, 4u16); }
fn form_wrong() { let cb = wrong; _ = cb; }
@trusted("binding") fn ordinary(p: RawPtr<u8>) {
    let cb: fn(RawPtr<u8>) = (direct);
    ((cb))(p);
}
@trusted("parameter validity") fn general(callback: @noalloc fn(RawPtr<u8>), p: RawPtr<u8>) { callback(p); }
@trusted("annotation only") fn annotation() {}
@trusted("C callback lifetime") fn c_callback(cb: extern(C) fn(u8)) { (cb)(5u8); }
@trusted("ABI is separate") fn call_abi() { abi(); }
` + abi,
		"app::z": `
@trusted("returned evidence") fn local(p: RawPtr<u8>) { raw_store(p, 6u8); }
@trusted("conversion") fn promoted(p: RawPtr<u8>) {
    let contracted: @noalloc fn(RawPtr<u8>) = (local);
    (contracted)(p);
}
`,
	}))
	const mod = "app::a::"
	const local = "app::z::local"
	const promoted = "app::z::promoted"
	if len(costs) != 0 {
		t.Fatalf("allocation diagnostics: %d, want 0", len(costs))
	}
	file := rs[mod+"direct"].Func.Module.Src
	zFile := rs[local].Func.Module.Src
	direct := []NoallocAssumption{
		{Owner: mod + "direct", Span: noallocSpan(t, file, "raw_store(p, 1u8)"), Basis: `call "raw"`},
		{Owner: mod + "direct", Span: noallocSpan(t, file, "raw_store(p, 2u8)"), Basis: `call "raw"`},
	}
	fromZ := []NoallocAssumption{
		{Owner: local, Span: noallocSpan(t, zFile, "raw_store(p, 6u8)"), Basis: "returned evidence"},
	}
	checkNoallocOrigins(t, rs[mod+"direct"], direct)
	checkNoallocOrigins(t, rs[mod+"ordinary"], direct)
	checkNoallocOrigins(t, rs[promoted], fromZ)
	checkNoallocOrigins(t, rs[mod+"general"], append(slices.Clone(direct), fromZ...))
	checkNoallocOrigins(t, rs[mod+"form_wrong"], nil)
	checkNoallocCallback(t, rs[promoted], "trust_dependent", []WitnessStep{
		{Owner: promoted, Callee: local, Kind: "call", Span: noallocSpan(t, zFile, "(contracted)(p)")},
		{Owner: local, Kind: "unavailable", Span: fromZ[0].Span},
	})
	checkNoallocCallback(t, rs[mod+"general"], "trust_dependent", []WitnessStep{
		{Owner: mod + "general", Callee: mod + "direct", Kind: "call", Span: noallocSpan(t, file, "callback(p)")},
		{Owner: mod + "direct", Kind: "unavailable", Span: direct[0].Span},
	})
	for _, name := range []string{"annotation", "c_callback", "call_abi", "abi"} {
		checkNoallocOrigins(t, rs[mod+name], nil)
	}
	checkNoallocCallback(t, rs[mod+"annotation"], "verified", nil)
	checkNoallocCallback(t, rs[mod+"c_callback"], "unknown", []WitnessStep{
		{Owner: mod + "c_callback", Kind: "unavailable", Span: noallocSpan(t, file, "(cb)(5u8)")},
	})
	if rs[mod+"call_abi"].Status != "unknown" || rs[mod+"abi"].Status != "unknown" {
		t.Fatal("an ABI assumption supplied an allocation guarantee")
	}
}

func typedNoallocOrigins(t *testing.T, prog *Program) (map[string]NoallocResult, []diag.Occurrence) {
	t.Helper()
	findings := Collect(prog)
	findings = append(findings, Resolve(prog)...)
	findings = append(findings, DeclTypesTarget(prog, macTarget)...)
	findings = append(findings, Bodies(prog, prog.TargetDescriptor(macTarget).PointerBits)...)
	for _, pkg := range prog.Packages {
		for _, mod := range pkg.Modules {
			findings = append(findings, Attributes(mod.File)...)
		}
		findings = append(findings, Authority(&Program{Packages: []*Package{pkg}, Info: prog.Info})...)
	}
	if len(findings) != 0 {
		t.Fatalf("semantic diagnostics: %+v", findings)
	}
	results, costs := NoallocTarget(prog, macTarget)
	byID := make(map[string]NoallocResult)
	for _, result := range results {
		byID[result.Func.Module.Path+"::"+result.Func.Name()] = result
	}
	return byID, costs
}

func checkNoallocOrigins(t *testing.T, got NoallocResult, want []NoallocAssumption) {
	t.Helper()
	if got.Func == nil {
		t.Fatal("missing result")
	}
	if !slices.Equal(got.Assumptions, want) {
		t.Errorf("%s assumptions %+v, want %+v", got.Func.Name(), got.Assumptions, want)
	}
}
