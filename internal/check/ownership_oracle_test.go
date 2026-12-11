package check

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"pert/internal/diag"
)

// An oracle row is a source program and a specification judgment. Only
// observeOracle calls the checker. A nil set of error codes means accept.
type oracleRow struct {
	name, carrier, operand, edge, live, arm, rules string
	source                                         string
	modules                                        map[string]string
	target                                         string
	errors                                         []string
	vote                                           string
}

func TestOwnershipOracle(t *testing.T) {
	rows := append(oracleMatrix(), oracleSeeds()...)
	ratchet := NewOwnershipOracleRatchet(t)
	for _, row := range rows {
		if row.rules == "" {
			t.Fatalf("missing rule citation: %s", row.name)
		}
		ratchet.Run(row.name, func(t *testing.T, mismatch *OwnershipOracleMismatch) {
			got := observeOracle(t, row)
			want := slices.Sorted(slices.Values(row.errors))
			tags := fmt.Sprintf("carrier=%s operand=%s edge=%s live=%s arm=%s rules=%s",
				row.carrier, row.operand, row.edge, row.live, row.arm, row.rules)
			if row.vote != "" {
				// A vote can leave the entire judgment open or just
				// choose among codes for a provably invalid program.
				t.Logf("VOTE %s %s allowed=%v got=%s question=%s", row.name, tags, want, oracleVerdict(got), row.vote)
				if len(want) == 0 {
					return
				}
				if len(got) == 0 {
					mismatch.Addf(OracleAcceptsInvalid, "%s want=reject got=accept", tags)
				} else if slices.ContainsFunc(got, func(code string) bool { return !slices.Contains(want, code) }) {
					t.Errorf("WRONG_DIAGNOSTIC %s %s want=one-of-%v got=%s", row.name, tags, want, oracleVerdict(got))
				}
				return
			}
			t.Logf("CELL %s %s want=%s got=%s", row.name, tags, oracleVerdict(want), oracleVerdict(got))
			if slices.Equal(want, got) {
				return
			}
			kind := OracleWrongDiagnostic
			switch {
			case len(got) == 0:
				kind = OracleAcceptsInvalid
			case len(want) == 0:
				kind = OracleRejectsValid
			}
			mismatch.Addf(kind, "%s want=%s got=%s", tags, oracleVerdict(want), oracleVerdict(got))
		})
	}
}

func oracleVerdict(codes []string) string {
	if len(codes) == 0 {
		return "accept"
	}
	return strings.Join(codes, "+")
}

func observeOracle(t *testing.T, row oracleRow) []string {
	t.Helper()
	mods := row.modules
	if mods == nil {
		mods = map[string]string{"app::a": row.source}
	}
	p := program(t, mods)
	ds := Collect(p)
	ds = append(ds, Resolve(p)...)
	for _, mod := range p.Packages[0].Modules {
		ds = append(ds, Attributes(mod.File)...)
	}
	ds = append(ds, DeclTypes(p)...)
	ds = append(ds, Authority(p)...)
	target := row.target
	if target == "" {
		target = macTarget
	}
	ds = append(ds, Bodies(p, p.TargetDescriptor(target).PointerBits)...)

	// G9, G10, D5, D6: ordinary checking includes ownership and loans,
	// scoped to the declared target, with cascades and reports discarded.
	p.SelectTargetArms([]string{target})
	p.RecordCheckFailures(ds)
	ds = p.TargetFindings(ds, target)
	ds = append(ds, OwnershipTarget(p, target)...)
	ds = append(ds, LoansTarget(p, target)...)
	var codes []string
	for _, d := range Cascades(ds) {
		if d.Sev == diag.Error {
			codes = append(codes, d.Code)
		}
	}
	slices.Sort(codes)
	return codes
}

type oraclePlace struct {
	name, setup, read, access, disjoint string
	conditional                         bool
}

var oraclePlaces = []oraclePlace{
	{"binding", "var x = 1u8; var y = 2u8; _ = y;", "x", "x", "y", false},
	{"field", "var p = Pair(a: 1u8, b: 2u8);", "p.a", "p.a", "p.b", false},
	{"nested-field", "var h = Holder(p: Pair(a: 1u8, b: 2u8));", "h.p.a", "h.p.a", "h.p.b", false},
	{"element", "var a = [1u8]; var b = [2u8]; _ = b;", "a[0usize]", "a[0usize]", "b[0usize]", false},
	{"if-place", "var x = 1u8; var y = 2u8; var z = 3u8; _ = z;", "if flag { x } else { y }", "x", "z", true},
	{"match-place", "var x = 1u8; var y = 2u8; var z = 3u8; _ = z;", "match flag { true => x, false => y }", "x", "z", true},
}

var oracleEdges = []string{"fall-through", "return", "break", "continue", "propagate"}

const oracleScalarHelpers = `
struct Pair { a: u8, b: u8 }
struct Holder { p: Pair }
fn touch(x: write u8) -> u8 { x = 7u8; return x; }
fn fail(x: u8) -> Result<u8, u8> { return Err(x); }
`

// S33, I2, E2: the effect occurs before the transfer on the selected path.
// The alternate path falls through so that the enclosing operator is typed.
func oracleEffect(edge, effect, fallback string) string {
	switch edge {
	case "fall-through":
		return effect
	case "return":
		return "if flag { return " + effect + " } else { " + fallback + " }"
	case "break", "continue":
		return fmt.Sprintf("if flag { if %s == 7u8 { %s } else { %s } } else { %s }", effect, edge, edge, fallback)
	case "propagate":
		return "fail(" + effect + ")?"
	}
	panic("unknown oracle edge")
}

func oracleFunction(edge, setup, statement string) string {
	if edge == "break" || edge == "continue" {
		statement = "for i in 0usize..2usize { _ = i; " + statement + " }"
	}
	result, last := "u8", "0u8"
	if edge == "propagate" {
		result, last = "Result<u8, u8>", "Ok(0u8)"
	}
	return fmt.Sprintf("fn f(flag: bool) -> %s { _ = flag; %s %s return %s; }", result, setup, statement, last)
}

func oracleMatrix() []oracleRow {
	var rows []oracleRow
	positions := []string{"first", "middle", "last"}
	for _, p := range oraclePlaces {
		for _, edge := range oracleEdges {
			for _, disjoint := range []bool{false, true} {
				access, relation := p.access, "overlap"
				var conflict []string
				if disjoint {
					access, relation = p.disjoint, "disjoint"
				} else {
					conflict = []string{"LOAN.0010"} // I5, O8, O12, Q4
				}
				effect := oracleEffect(edge, "touch(write "+access+")", "0u8")
				for first := 0; first < 2; first++ {
					for later := first + 1; later < 3; later++ {
						for _, mode := range []string{"read", "write"} {
							// Y23: conditional expressions are not written
							// places after an explicit write marker.
							if p.conditional && mode == "write" {
								continue
							}
							formals := []string{"a: u8", "b: u8", "c: u8"}
							formals[first] = string("abc"[first]) + ": " + mode + " u8"
							args := []string{"0u8", "0u8", "0u8"}
							args[first], args[later] = p.read, effect
							if mode == "write" {
								args[first] = "write " + p.read
							}
							call := "fn observe(" + strings.Join(formals, ", ") + ") { _ = a; _ = b; _ = c; } "
							order := positions[first] + "-to-" + positions[later]
							rows = append(rows, oracleRow{
								name:    "call/" + p.name + "/" + order + "/" + edge + "/" + mode + "/" + relation,
								carrier: p.name, operand: "call-" + order, edge: edge, live: mode + "-loan", arm: "ordinary",
								rules: "I1,I5,O8,O12,O14,Q4", errors: conflict,
								source: oracleScalarHelpers + call + oracleFunction(edge, p.setup, "observe("+strings.Join(args, ", ")+");"),
							})
						}
					}
				}
				// A scalar operator copies its first operand. An assignment
				// reserves its destination rather than copying it (I3, I6).
				rows = append(rows, oracleRow{
					name: "binary/" + p.name + "/" + edge + "/" + relation, carrier: p.name,
					operand: "binary-left-to-right", edge: edge, live: "scalar-copy", arm: "ordinary", rules: "I1,O1,E16",
					source: oracleScalarHelpers + oracleFunction(edge, p.setup, "_ = ("+p.read+") + ("+effect+");"),
				})
				if !p.conditional {
					rows = append(rows, oracleRow{
						name: "assignment/" + p.name + "/" + edge + "/" + relation, carrier: p.name,
						operand: "assignment-rhs", edge: edge, live: "reservation", arm: "ordinary",
						rules: "I3,I6,O14,Q4", errors: conflict,
						source: oracleScalarHelpers + oracleFunction(edge, p.setup, p.access+" = "+effect+"; _ = "+p.access+";"),
					})
				}
			}
		}
	}
	rows = append(rows, oracleComparisonRows()...)
	rows = append(rows, oracleIterationRows()...)
	rows = append(rows, oracleProjectedIterationRows()...)
	rows = append(rows, oraclePatternValueRows()...)
	rows = append(rows, oracleCarrierRows()...)
	return append(rows, oracleLifetimeRows()...)
}

func oracleLifetimeRows() []oracleRow {
	var rows []oracleRow
	for _, edge := range oracleEdges {
		// I5/E4/E5: a passed-by-value Result is handled on the ordinary
		// path. On any earlier exit, its evaluated temporary is abandoned.
		want := []string{"RESULT.0001"}
		if edge == "fall-through" {
			want = nil
		}
		const consume = `
fn consume(r: Result<u8, u8>, n: u8) {
    match move(r) { Ok(_) => {}, Err(_) => {} }
    _ = n;
}
fn consume_last(n: u8, r: Result<u8, u8>) { consume(move(r), n); }
fn consume_middle(a: u8, r: Result<u8, u8>, n: u8) { _ = a; consume(move(r), n); }
fn consume_after(a: u8, n: u8, r: Result<u8, u8>) { _ = a; consume(move(r), n); }
fn mk() -> Result<u8, u8> { return Ok(1u8); }
`
		effect := oracleEffect(edge, "0u8", "1u8")
		if edge == "propagate" {
			effect = "Err(0u8)?" // E2: an explicit Err has no successful continuation.
		}
		for _, call := range []struct {
			pos, expr string
			errors    []string
		}{
			{"first", "consume(mk(), " + effect + ");", want},
			{"middle", "consume_middle(0u8, mk(), " + effect + ");", want},
			{"last", "consume_last(" + effect + ", mk());", nil},
			{"last-of-three", "consume_after(0u8, " + effect + ", mk());", nil},
		} {
			rows = append(rows, oracleRow{
				name: "result/call/" + call.pos + "/" + edge, carrier: "fresh-temporary", operand: "call-" + call.pos,
				edge: edge, live: "pending-result", arm: "ordinary", rules: "I1,I5,E4,E5",
				source: consume + oracleFunction(edge, "", call.expr), errors: call.errors,
			})
		}
		const readResult = `
fn observe(x: read Option<Result<u8, u8>>, n: u8) { _ = x; _ = n; }
`
		// Force a nonlocal transfer here. Otherwise a diagnostic from
		// normal call return could hide a missing check at the exit.
		readEffect := strings.Replace(effect, "if flag", "if true", 1)

		for _, arg := range []struct {
			name, value string
			errors      []string
		}{
			{"pending", "Some(Ok(1u8))", []string{"RESULT.0001"}},
			{"empty", "None", nil},
		} {
			rows = append(rows, oracleRow{
				name: "result/read/" + edge + "/" + arg.name, carrier: "fresh-temporary", operand: "call-first",
				edge: edge, live: "pending-result", arm: "ordinary", rules: "E4,E5,I5,O37",
				source: readResult + oracleFunction(edge, "", "observe("+arg.value+", "+readEffect+");"), errors: arg.errors,
			})
		}
		// I5/O22/O34: the caller releases a temporary Buffer if a later
		// argument exits before the callee takes ownership.
		const bufferCalls = `
fn create(a: read Allocator) -> Buffer {
    return match alloc_bytes(a, 0usize, 0u8) { Ok(b) => move(b), Err(_) => unreachable() };
}
fn take(b: Buffer, n: u8) { drop(move(b)); _ = n; }
`
		body := oracleFunction(edge, "", "take(create(a), "+effect+");")
		body = strings.Replace(body, "fn f(flag: bool)", "fn f(a: read Allocator, flag: bool)", 1)
		rows = append(rows, oracleRow{
			name: "cleanup/buffer/" + edge, carrier: "fresh-temporary", operand: "call-first",
			edge: edge, live: "buffer-owner", arm: "ordinary", rules: "I5,O22,O34", source: bufferCalls + body,
		})
	}
	return rows
}

// E27 compares a structural value through a shared loan. Lend the chosen
// aggregate before evaluating an overlapping or disjoint mutation.
func oracleComparisonRows() []oracleRow {
	var rows []oracleRow
	places := []oraclePlace{
		{"binding", "var p = Pair(a: 1u8, b: 2u8); var q = Pair(a: 3u8, b: 4u8); _ = q.a;", "p", "p.a", "q.a", false},
		{"nested-field", "var h = Holder(p: Pair(a: 1u8, b: 2u8)); var q = Pair(a: 3u8, b: 4u8); _ = q.a;", "h.p", "h.p.a", "q.a", false},
		{"element", "var a = [Pair(a: 1u8, b: 2u8)]; var b = [Pair(a: 3u8, b: 4u8)]; _ = b[0usize].a;", "a[0usize]", "a[0usize].a", "b[0usize].a", false},
		{"if-place", "var p = Pair(a: 1u8, b: 2u8); var q = Pair(a: 3u8, b: 4u8); var z = 0u8; _ = z;", "if flag { p } else { q }", "p.a", "z", true},
		{"match-place", "var p = Pair(a: 1u8, b: 2u8); var q = Pair(a: 3u8, b: 4u8); var z = 0u8; _ = z;", "match flag { true => p, false => q }", "p.a", "z", true},
	}
	const construct = "fn make_pair(a: u8) -> Pair { return Pair(a: a, b: 0u8); } "
	for _, p := range places {
		for _, edge := range oracleEdges {
			for _, disjoint := range []bool{false, true} {
				access, relation := p.access, "overlap"
				want := []string{"LOAN.0010"}
				if disjoint {
					access, relation, want = p.disjoint, "disjoint", nil
				}
				effect := oracleEffect(edge, "touch(write "+access+")", "0u8")
				rows = append(rows, oracleRow{
					name: "comparison/" + p.name + "/" + edge + "/" + relation, carrier: p.name, operand: "structural-left-to-right",
					edge: edge, live: "read-loan", arm: "ordinary", rules: "I1,E27,O12,O36,Q4", errors: want,
					source: oracleScalarHelpers + construct + oracleFunction(edge, p.setup, "_ = ("+p.read+") == make_pair("+effect+");"),
				})
			}
		}
	}
	return rows
}

// S14 holds the loan across every traversed body's exit. Explicit views
// make the specific LOAN.0001 diagnostic independent of the S14/Q4 vote.
func oracleIterationRows() []oracleRow {
	var rows []oracleRow
	for _, edge := range oracleEdges {
		exit := oracleEffect(edge, "touch(write a[0usize])", "0u8")
		for _, selector := range []struct{ name, expr string }{
			{"binding", "a[..]"},
			{"if-place", "if flag { a[..] } else { b[..] }"},
			{"match-place", "match flag { true => a[..], false => b[..] }"},
		} {
			setup := "var a = [1u8]; var b = [2u8]; _ = b;"
			stmt := "for item in " + selector.expr + " { _ = item; _ = " + exit + "; }"
			// The iteration itself supplies break/continue's enclosing loop.
			result, last := "u8", "0u8"
			if edge == "propagate" {
				result, last = "Result<u8, u8>", "Ok(0u8)"
			}
			rows = append(rows, oracleRow{
				name: "iteration/" + selector.name + "/" + edge, carrier: selector.name, operand: "iteration-body",
				edge: edge, live: "shared-view", arm: "ordinary", rules: "S14,O18,O21,Q4", errors: []string{"LOAN.0001"},
				source: oracleScalarHelpers + fmt.Sprintf("fn f(flag: bool) -> %s { _ = flag; %s %s return %s; }", result, setup, stmt, last),
			})
		}
	}
	return rows
}

// S14, O13, O18, O21: a loop over a projected array, a field, a nested
// field, an element or a field of a write parameter, lends that storage
// through every exit of the body. A write into the traversed array
// conflicts; a write to a disjoint sibling does not. VOTE11 Q3 pins bare
// local traversal to LOAN.0010. An explicit view gives LOAN.0001, and bare
// traversal through a write parameter remains open.
func oracleProjectedIterationRows() []oracleRow {
	const helpers = oracleScalarHelpers + `
struct Row { a: [u8; 2], n: u8 }
struct Grid { r: Row, m: [[u8; 2]; 2] }
`
	const grid = "var g = Grid(r: Row(a: [1u8, 2u8], n: 0u8), m: [[1u8, 2u8], [3u8, 4u8]]);"
	var rows []oracleRow
	for _, c := range []struct{ carrier, source, overlap, disjoint, param, setup string }{
		{"field", "r.a", "r.a[0usize]", "r.n", "", "var r = Row(a: [1u8, 2u8], n: 0u8);"},
		{"nested-field", "g.r.a", "g.r.a[1usize]", "g.r.n", "", grid},
		{"element", "g.m[1usize]", "g.m[1usize][0usize]", "g.r.n", "", grid},
		{"write-parameter", "p.a", "p.a[0usize]", "p.n", ", p: write Row", ""},
	} {
		for _, edge := range oracleEdges {
			for _, form := range []struct{ name, suffix string }{{"bare", ""}, {"view", "[..]"}} {
				for _, relation := range []string{"overlap", "disjoint"} {
					access := c.overlap
					if relation == "disjoint" {
						access = c.disjoint
					}
					exit := oracleEffect(edge, "touch(write "+access+")", "0u8")
					result, last := "u8", "0u8"
					if edge == "propagate" {
						result, last = "Result<u8, u8>", "Ok(0u8)"
					}
					row := oracleRow{
						name:    "iteration-projected/" + c.carrier + "/" + form.name + "/" + edge + "/" + relation,
						carrier: c.carrier, operand: "iteration-body", edge: edge, live: "shared-view", arm: "ordinary",
						rules: "S14,O13,O18,O21,Q4",
						source: helpers + fmt.Sprintf("fn f(flag: bool%s) -> %s { _ = flag; %s for item in %s%s { _ = item; _ = %s; } return %s; }",
							c.param, result, c.setup, c.source, form.suffix, exit, last),
					}
					switch {
					case relation == "disjoint":
					case form.name == "view":
						row.errors = []string{"LOAN.0001"}
					case c.carrier == "write-parameter":
						row.errors = []string{"LOAN.0001", "LOAN.0010"}
						row.vote = "S14/Q4: does implicit iteration count as a view for LOAN.0001, or use LOAN.0010?"
					default:
						row.live = "shared-loan"
						row.rules += ",VOTE11 Q3"
						row.errors = []string{"LOAN.0010"}
					}
					rows = append(rows, row)
				}
			}
		}
	}
	return rows
}

// S16, Y24, G30, R09-delta: a literal pattern matches its subject by
// value, so equal values written differently select the same arm. The
// selected arm moves p (OWN.0002 at the later read); a pattern of another
// value leaves the arm unselected and p usable (accept).
func oraclePatternValueRows() []oracleRow {
	const helpers = "struct P { x: u8 } fn sink(p: P) { _ = p.x; } fn see(p: read P) { _ = p.x; } fn eat(b: Buffer) { drop(move(b)); } "
	type spelling struct{ name, subject, pattern, other string }
	var cases []spelling
	for _, c := range []spelling{
		{"escape-u", "'a'", "'\\u{61}'", "'b'"},
		{"u-escape", "'\\u{61}'", "'a'", "'\\u{62}'"},
		{"non-ascii", "'é'", "'\\u{e9}'", "'e'"},
		{"quote", "'\\''", "'\\u{27}'", "'\\\"'"},
		{"newline", "'\\n'", "'\\u{a}'", "'\\r'"},
		{"backslash", "'\\\\'", "'\\u{5c}'", "'/'"},
		{"nul", "'\\0'", "'\\u{0}'", "'0'"},
	} {
		c.name = "char/" + c.name
		cases = append(cases, c)
	}
	for _, t := range []string{"u8", "u16", "u32", "u64", "usize", "i8", "i16", "i32", "i64", "isize"} {
		cases = append(cases,
			spelling{"int/" + t + "/hex", "10" + t, "0xa", "0xb"},
			spelling{"int/" + t + "/binary", "0b1010" + t, "10", "0b1011"},
			spelling{"int/" + t + "/octal", "0o12" + t, "1_0", "0o13"},
			spelling{"int/" + t + "/suffix", "1_0" + t, "10" + t, "11" + t},
		)
		if t[0] == 'i' {
			cases = append(cases, spelling{"int/" + t + "/negative", "-10" + t, "-0xa", "-0xb"})
		}
	}
	cases = append(cases,
		spelling{"bool/grouped", "(true)", "true", "false"},
		spelling{"bool/negated", "!false", "true", "false"},
	)
	var rows []oracleRow
	for _, c := range cases {
		for _, tc := range []struct {
			name, pattern string
			errors        []string
		}{
			{"same-value", c.pattern, []string{"OWN.0002"}},
			{"other-value", c.other, nil},
		} {
			rows = append(rows, oracleRow{
				name: "pattern-value/" + c.name + "/" + tc.name, carrier: "binding", operand: "match", edge: "fall-through",
				live: "ownership", arm: "constant-pruned", rules: "S16,Y24,G30,O4", errors: tc.errors,
				source: helpers + fmt.Sprintf("fn f() { let p = P(x: 1u8); match %s { %s => { sink(move(p)); }, _ => {} } see(p); }", c.subject, tc.pattern),
			})
		}
	}
	// R09-delta m02, m05: a Buffer moved in the arm that runs, and a write
	// in it under a live view.
	rows = append(rows,
		oracleRow{name: "pattern-value/char/buffer-move", carrier: "binding", operand: "match", edge: "fall-through",
			live: "ownership", arm: "constant-pruned", rules: "S16,Y24,G30,O4", errors: []string{"OWN.0002"},
			source: helpers + "fn f(b: Buffer) -> usize { match 'a' { '\\u{61}' => { eat(move(b)); }, _ => {} } return len(b.bytes); }"},
		oracleRow{name: "pattern-value/char/write-under-view", carrier: "element", operand: "match", edge: "fall-through",
			live: "shared-view", arm: "constant-pruned", rules: "S16,Y24,G30,O21", errors: []string{"LOAN.0001"},
			source: "fn f() -> u8 { var a = [1u8, 2u8]; let v = a[..]; match 'a' { '\\u{61}' => { a[0usize] = 9u8; }, _ => {} } return v[0usize]; }"},
	)
	return rows
}

func oracleCarrierRows() []oracleRow {
	const helpers = `
struct Box { value: Option<Result<u8, u8>> }
struct List { values: [Option<Result<u8, u8>>; 1] }
enum Value { Empty, Holds(Result<u8, u8>) }
fn observe(x: read Option<Result<u8, u8>>) { _ = x; }
`
	var rows []oracleRow
	for _, carrier := range []struct {
		name, kind, pending, empty string
	}{
		{"fresh", "fresh-temporary", "Some(Ok(1u8))", "None"},
		{"projected-field", "projected-temporary", "Box(value: Some(Ok(1u8))).value", "Box(value: None).value"},
		{"projected-element", "projected-temporary", "List(values: [Some(Ok(1u8))]).values[0usize]", "List(values: [None]).values[0usize]"},
	} {
		for _, use := range []struct{ name, prefix, suffix string }{
			{"read", "observe(", ");"},
			{"discard", "_ = ", ";"},
		} {
			for _, value := range []struct {
				name, expr string
				want       []string
			}{
				{"pending", carrier.pending, []string{"RESULT.0001"}},
				{"empty", carrier.empty, nil},
			} {
				// A standalone discard supplies no generic constructor
				// context (T22). Use declared variant payload types.
				expr := value.expr
				if carrier.name == "fresh" && use.name == "discard" {
					expr = "Value::Empty"
					if value.name == "pending" {
						expr = "Value::Holds(Ok(1u8))"
					}
				}
				rows = append(rows, oracleRow{
					name:    "result/carrier/" + carrier.name + "/" + use.name + "/" + value.name,
					carrier: carrier.kind, operand: use.name, edge: "fall-through", live: "pending-result",
					arm: "ordinary", rules: "E4,E5,O36,O37", errors: value.want,
					source: helpers + "fn f() { " + use.prefix + expr + use.suffix + " }",
				})
			}
		}
	}
	return rows
}
