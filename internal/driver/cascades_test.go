package driver

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
	"pert/internal/result"
)

// checkModules checks a one-target package whose modules are mods, keyed
// by file name under src/, and returns the diagnostic codes in order.
func checkModules(t *testing.T, mods map[string]string) string {
	t.Helper()
	fixtureToolchain(t)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "conformance", "mutation-while-borrowed"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"result.json", "result.txt", filepath.Join("src", "a.pert")} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, src := range mods {
		writeFile(t, filepath.Join(dir, "src", name), src)
	}
	return diagnosticCodes(Check(dir))
}

func diagnosticCodes(r *result.Result) string {
	var codes []string
	for _, d := range r.Diagnostics {
		codes = append(codes, d.Code)
	}
	return strings.Join(codes, " ")
}

// D6, Q2: each pair of stages that diagnosed one problem twice reports it
// once, under the code D6 designates; independent problems stay reported.
func TestCascades(t *testing.T) {
	const take = "fn take(b: Bytes) { _ = b; } "
	const eatArray = "fn eat(a: [u8; 2]) { _ = a; } "
	cases := []struct {
		name string
		mods map[string]string
		want string
	}{
		// NAME.0001 and LOAN.0005: Q2 keeps the specific origin row.
		{"unbound result origin", map[string]string{"a.pert": "fn f(v: read [u8; 1]) -> View<Bytes> from q { return v[..]; }"}, "LOAN.0005"},
		{"unbound misplaced origin", map[string]string{"a.pert": "fn f(v: View<Bytes> from q) { _ = v; }"}, "LOAN.0005"},
		{"unbound origin on a result without views", map[string]string{"a.pert": "fn f() -> u8 from q { return 0u8; }"}, "LOAN.0005"},
		// NAME.0001 and LOAN.0005: the origin parameter's type is the
		// failed premise, so the origin check is unknown.
		{"origin parameter of unbound type", map[string]string{"a.pert": "fn f(x: Nope) -> View<Bytes> from x { return x; }"}, "NAME.0001"},
		{"origin parameter with an unbound component", map[string]string{"a.pert": "fn f(x: Option<Nope>) -> Option<View<Bytes>> from x { return None; }"}, "NAME.0001"},
		// NAME.0001 and TYPE.0001: an invalid component is unknown.
		{"invalid view in a return", map[string]string{"a.pert": "fn f(v: read [u8; 1]) -> View<Nope> from v { return v[..]; }"}, "NAME.0001"},
		{"invalid view in an argument", map[string]string{"a.pert": "fn g(x: View<Nope>) { _ = x; } fn f(v: read [u8; 1]) { g(v[..]); }"}, "NAME.0001"},
		{"invalid option in a binding", map[string]string{"a.pert": "fn f() { let x: Option<Nope> = Some(1u8); _ = x; }"}, "NAME.0001"},
		{"invalid array in a binding", map[string]string{"a.pert": "fn f() { let x: [Nope; 1] = [1u8]; _ = x; }"}, "NAME.0001"},
		// OWN.0008 and LOAN.0004: the escape depends on the rejected take.
		{"borrowed value returned", map[string]string{"a.pert": "fn f(x: read Bytes) -> Bytes { return x; }"}, "OWN.0008"},
		{"borrowed value passed", map[string]string{"a.pert": take + "fn f(x: read Bytes) { take(x); }"}, "OWN.0008"},
		{"borrowed value moved", map[string]string{"a.pert": take + "fn f(x: read Bytes) { take(move(x)); }"}, "OWN.0008"},
		{"borrowed value bound", map[string]string{"a.pert": "fn f(x: read Bytes) { let y = move(x); _ = y; }"}, "OWN.0008"},
		{"borrowed value wrapped", map[string]string{"a.pert": "fn f(x: read Bytes) -> Option<Bytes> { return Some(x); }"}, "OWN.0008"},
		{"borrowed payload returned", map[string]string{"a.pert": "fn f(o: read Option<Bytes>) -> Bytes { return match o { Some(p) => p, None => return f(o) }; }"}, "OWN.0008"},
		// D6, Q2, O7: the rejected move is the premise of the next
		// iteration's OWN.0003, for traversal loans and worker loans alike.
		{"move during a traversal loan", map[string]string{
			"a.pert": eatArray + "fn f() { let a = [1u8, 2u8]; for x in a { eat(move(a)); _ = x; } }",
		}, "LOAN.0010"},
		{"move during a worker loan", map[string]string{
			"a.pert": eatArray + "fn w(a: read [u8; 2]) { _ = a[0usize]; } " +
				"fn f(t: Threads, c: bool) { let a = [1u8, 2u8]; thread::spawn(t, w(a)) as h { while c { eat(move(a)); } thread::join(move(h)); } else (_) {} }",
		}, "LOAN.0010"},
		// TYPE.0001 and RESULT.0001: a match expression whose arm fails to
		// type still moves its subject, so no pending Result is abandoned.
		{"failed arm of a Result match", map[string]string{"a.pert": "fn f(r: Result<u8, Buffer>) -> bool { return match move(r) { Ok(b) => b, Err(_) => false }; }"}, "TYPE.0001"},
		{"failed Err arm of a Result match", map[string]string{"a.pert": "fn f(r: Result<Buffer, u8>) -> bool { return match move(r) { Ok(_) => true, Err(e) => e }; }"}, "TYPE.0001"},
		{"failed shared arm of a Result match", map[string]string{"a.pert": "fn n(b: Buffer) -> u8 { drop(move(b)); return 0u8; } fn f(r: Result<Buffer, Buffer>) -> bool { return match move(r) { Ok(b) | Err(b) => n(move(b)) }; }"}, "TYPE.0001"},
		{"failed arm of a bound Result match", map[string]string{"a.pert": "fn f(r: Result<u8, Buffer>) -> bool { let x: bool = match move(r) { Ok(b) => b, Err(_) => false }; return x; }"}, "TYPE.0001"},
		{"failed arm of a statement match", map[string]string{"a.pert": "fn f(r: Result<u8, Buffer>) { match move(r) { Ok(b) => { let x: bool = b; _ = x; }, Err(_) => {}, } }"}, "TYPE.0001"},
		{"failed arm of an Option match", map[string]string{"a.pert": "fn f(r: Option<Buffer>) -> bool { return match move(r) { Some(_) => 1u8, None => false }; }"}, "TYPE.0001"},
		// An independent pending Result is kept beside the type error.
		{"type error beside an abandoned Result", map[string]string{"a.pert": "fn f(r: Result<u8, Buffer>) { let x: bool = 1u8; _ = x; }"}, "NAME.0009 TYPE.0001 RESULT.0001"},
		// SYN.0001 stops the semantic stages (S19, D6).
		{"syntax error before a name error", map[string]string{"a.pert": "fn f() { zz(); }", "b.pert": "fn g() {"}, "SYN.0001"},
		// A failed declaration is a failed premise of its callers' contracts
		// (D6, P24): no COST diagnostic follows it.
		{"failed callee in the same module", map[string]string{"a.pert": "@noalloc fn f() { g(); } fn g() { let x: u8 = true; _ = x; }"}, "TYPE.0001"},
		{"failed declared callee in another module", map[string]string{
			"a.pert": "import app::b; @noalloc fn f() { b::g(); }",
			"b.pert": "@noalloc pub fn g() { let x: u8 = true; _ = x; }",
		}, "TYPE.0001"},
		// Independent problems are kept.
		{"unbound type and unbound origin", map[string]string{"a.pert": "fn f(v: read [u8; 1]) -> View<Nope> from q { return v[..]; }"}, "NAME.0001 LOAN.0005"},
		{"two borrowed values passed", map[string]string{"a.pert": take + "fn f(x: read Bytes) { take(x); take(x); }"}, "OWN.0008 OWN.0008"},
		{"name error and later explicit move", map[string]string{"a.pert": take + "fn f() { let x: Bytes = zz; take(x); }"}, "NAME.0001 OWN.0001"},
		// C7: an undeclared callee of another module is unknown whether or
		// not it checks, so COST.0002 is independent of its type error.
		{"failed undeclared callee in another module", map[string]string{
			"a.pert": "import app::b; @noalloc fn f() { b::g(); }",
			"b.pert": "pub fn g() { let x: u8 = true; _ = x; }",
		}, "TYPE.0001 COST.0002"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkModules(t, tc.mods); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// D6, P8, P24: a rule whose subject failed checking stays indeterminate
// without a RULE.0002 of its own; an independent rule violation is kept.
func TestCascadePolicy(t *testing.T) {
	fixtureToolchain(t)
	dir := copyPolicyPackage(t)
	writeFile(t, filepath.Join(dir, "src", "a.pert"), "@noalloc\nfn a() { let x: u8 = true; _ = x; }\nfn b() {}\n")
	r := Check(dir)
	p, ok := r.Policy.(result.Policy)
	if got := diagnosticCodes(r); got != "TYPE.0001 RULE.0001" || !ok || p.RuleResult != "violated" ||
		!slices.ContainsFunc(r.Diagnostics, func(d diag.Occurrence) bool { return d.Subject == "app::a::b" }) {
		t.Fatalf("got %q, policy %+v", got, r.Policy)
	}
	if len(p.Rules) != 1 || p.Rules[0].Outcome != "violated" || p.Rules[0].Subjects != 2 {
		t.Fatalf("rule rows: %+v", p.Rules)
	}
}
