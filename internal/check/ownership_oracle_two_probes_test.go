package check

// T158: the review that wrote each probe group, the dimension it
// exercises and the rules it cites (from the R07 to R14 reports).
var oracleProbeGroups = map[string]oracleProbeGroup{
	"r07/b1":    {"R07", "loans", "O4,O5,O6,O13,O14,O21,I5,I6,Q4"},                 // Ownership and loans through nested fields, elements, loops inside arms, back-edge moves, operand exits and reinitialization
	"r07/b2":    {"R07", "results", "E4,E5,E28,E30,F1,F2,O2,S28"},                  // Result obligations: nested and element overwrites, ?/break/continue with pending locals, drop, copy, equality, borrowed match, enum payloads
	"r07/b3":    {"R07", "threads", "H1,H2,H3,H4,H9,O4,O13,I5,E4"},                 // Scoped threads: parent/worker loan overlap, spawn arguments across exits, moves into workers in loops, join rules on every exit kind
	"r07/b4":    {"R07", "cleanup", "O7,O34,T25,S14,O5,O13,O21,I5,E4,E31"},         // Mixed: O7 cleanup joins of Buffer in arms/loops/structs/Option/spawn, indirect calls through function values, and for-loop iteration loans
	"r07/b5":    {"R07", "unselected", "G10,G30,I2,O4,O6,O21,E4,O19"},              // Unselected and shadowed if/match arms (constant conditions): internal loops, exits and obligations kept, no edges to enclosing code
	"r07/b6":    {"R07", "unselected", "G30,I2,O4,O7,O13,E4,E5,S28"},               // Literal-constant short-circuit operands (false &&, true ||, const D) and empty unselected arms with live Results/Buffers (R07 finding 1)
	"r07/cases": {"R07", "other", "O4"},                                            // Harness sanity case: read after move
	"r07/d1":    {"R07-delta", "unselected", "G30,I2,O4,O6,O7,E4,H4,O21"},          // T105 fix probes: while false / !true bodies and && operands keep internal exits and checks, leak nothing to later code
	"r07/f1":    {"R07", "results", "E31,E4,E5,O36,O37"},                           // T104 fence on projections of temporaries holding Option<Result> with unknown variant (index, field, mixed arms, let, comparison, for, match, return)
	"r07/f2":    {"R07", "results", "E31,E4,E5,O36,O37,H2"},                        // The same projected-temporary fence in further contexts: struct/array init, assignment, compound, while condition, value arms, spawn argument, ?-then-project, operators, indirect call, assert
	"r07/f3":    {"R07", "unselected", "G30,I2,E31,E4,O4"},                         // The projected-temporary fence and pending temporaries inside unselected && / || operands and if arms
	"r07/f4":    {"R07", "unselected", "G30,I2,O4,O13,S11,G31"},                    // while false / while !true bodies (finding 1) and while true after unreachable code
	"r07/h":     {"R07", "constants", "T29,T34,I19"},                               // CLI repro of finding 3: a call in an unselected arm of a required constant
	"r07/k1":    {"R07", "constants", "T29,T17,E22,E20,I19"},                       // Built-in scalar operations and layout queries in const initializers and array lengths
	"r07/k2":    {"R07", "constants", "T29,T34,I19"},                               // User calls in selected, unselected and unused required constants
	"r07/n1":    {"R07", "results", "E4,E5,E28,I5"},                                // Pending Results abandoned through nested loops, returns, operand exits and comparisons
	"r07/p1":    {"R07", "loans", "F1,O13,O14,O15,O21,I5"},                         // Payload loans of a matched named place against writes of the owner, operand exits, ?, loop break; nested element views; split_write
	"r07/t2":    {"R07", "threads", "H1,H2,I5,E4"},                                 // Spawn arguments with ? and Result arguments, evaluation order of temporaries before an exit
	"r07/x1":    {"R07", "results", "E4,O37,S28,F2"},                               // Pending Result as a fresh read argument; drop of Buffer and scalar
	"r09/c1":    {"R09", "constants", "T29,T34,T35,I19,I2"},                        // Forms outside T29 (unreachable, len, static read, fn value, ?, copy, calls, params) in skipped and selected constant positions give CONST.0002; permitted scalar/layout/ctor forms in skipped arms are accepted
	"r09/c2":    {"R09", "constants", "T34,T29,T21,T36"},                           // Disallowed forms (user call, unreachable) in a skipped arm of an enum discriminant expression
	"r09/c3":    {"R09", "constants", "T29,I19,T9,T36,Q3"},                         // Float and wrapping scalar operations in array lengths: f32/f64 rounding, -0.0, subnormals, mixed float types, out-of-range float literal
	"r09/c4":    {"R09", "constants", "Q32,Q34,T29,T34,I19"},                       // One CONST.0003 per distinct failing defining operation across lengths, chains, repeat lengths, discriminants and unused constants; cycles
	"r09/c5":    {"R09", "results", "E4,E5,E31,I5,O5"},                             // Pending Results in nested fields and array elements overwritten through parent replacement, conditional and loop stores, write parameters and unknown indices; sibling stores accepted
	"r09/c6":    {"R09", "results", "E4,E5,T13,I5"},                                // Index literal spellings (hex, octal, binary, leading zero, underscore) alias the same element when a pending Result element is overwritten
	"r09/c7":    {"R09", "unselected", "G30,G10,G31,I19,S11"},                      // Arms, short-circuit operands and while bodies not selected by a named or computed constant: moves there are isolated; FLOW.0001 from S11 with constant and target-dependent conditions
	"r09/c8":    {"R09", "loans", "S14,O11,O19,O21,O5,O8,Q4"},                      // Iteration over projected array places (T115): writes, moves and replacement of the root during the loop, item views escaping, wrong origins, constant roots, Buffer elements
	"r09/c9":    {"R09-delta", "unselected", "G30,S16,Y14,O4,O21"},                 // Char patterns spelled differently from the subject (escape vs \u{...}) must select the arm by value for ownership and loan isolation
	"r09/c10":   {"R09-delta2", "unselected", "G30,S16,O4"},                        // Unusual literal spelling pairs (emoji, \u{10FFFF}, u64 max, i64 min, quote, NUL): move in the matching arm then read is OWN.0002, move in the other arm accepted
	"r09/c11":   {"R09-delta2", "constants", "T29,T34,Y8,F2,H4,H22,O4,O8,E31"},     // Payload-variant constants matched in array lengths across eleven type contexts (T120 deferred length diagnostic), and drop semantics: use after drop, drop of borrowed value, Option with pending Result, non-unit handle, drop in loop
	"r10/c12":   {"R10", "loans", "H5,E28,O19,O21,O37,Q4,O8,O35,S14,A19"},          // T122/T124: abandoned joined Results, views through read array parameters, writes to constants, iteration over non-copy temporaries (view escape, item move, Buffer and Result element fences)
	"r10/c13":   {"R10", "loans", "S14,O21,O3"},                                    // Rewrite of c12/t01 with a local: an item view of an iterated temporary escaping the loop, and a use only inside the loop
	"r10/c14":   {"R10", "other", "S11,G31,S15"},                                   // Normal-completion of while-true loops in non-unit functions, with and without a break
	"r10/c15":   {"R10", "unselected", "G30,G10,T35,S16"},                          // Match subjects that are a field of a constant struct, a constant array element and len of a constant array select the arm by value for ownership isolation
	"r11/c16":   {"R11", "cleanup", "S14,O22,O23,O5,O8,O19,O20,O21,E4,E5,E30"},     // for loops over temporaries needing cleanup or holding Results: loop variable moved/passed owned, views of it returned or kept, Result temporaries on every exit
	"r11/c17":   {"R11", "split", "O15,O13,O20,O21,O19,S14,Q4"},                    // views stored through split_write halves into the split array, dying in body/loop/arm/else, origin written after or inside, copies between halves, iteration and nested splits
	"r11/c18":   {"R11", "split", "O15,O20,O21,Q4"},                                // R11 finding 1: a view stored through a split half into a nested element (l[0][1]) and its no-split controls
	"r11/c19":   {"R11", "other", "S11,G31,I2,I19,T29,T34,S15,S33"},                // while loop normal completion for FLOW.0001: while true with returns, breaks in nested loops/arms/values, continue, constant conditions
	"r11/c20":   {"R11", "constants", "I19,T9,T35,O1,Q32"},                         // repeat-array constants near the evaluator element limit (CONST.0004), nested and struct repeats
	"r11/c21":   {"R11", "other", "S38,T10,O18,O35,Y23"},                           // S38 TYPE.0028 assignment to a slice place in every destination form, plus accepted element/whole-array writes
	"r11/c22":   {"R11-delta", "split", "O15,O20,O21,O13,K9,Q4"},                   // T132 fix: views stored into nested elements through split halves and by fill (three-level, variable indices, struct fields, fill in loops)
	"r12/c23":   {"R12", "views", "T9,O1,O4,O18,O19,O21,E26,E27,H1"},               // large arrays (10000 elements): loans of views into them and every whole-value use (by-value arg, let, assign, ==, copy, if/match value, spawn, struct field)
	"r12/c24":   {"R12", "cleanup", "O36,O37,F1,O5,O18,O19,O21,O22,E4,E5,E31"},     // projections out of fresh cleanup temporaries in every full-expression context, including match subjects binding payloads
	"r12/c25":   {"R12", "cleanup", "O22,O36,E4,E5,E31,O15"},                       // projected temporaries with a pending Result in for range bounds and split_write indices
	"r12/c26":   {"R12", "other", "Y24,Q35,O39,E31"},                               // spec batch 8 forms before the checker implemented them (SYN.0005, NAME.0001, TYPE.0029, RESULT.0001)
	"r12/c27":   {"R12-delta", "cleanup", "F1,O36,O5,O37,O21,E30"},                 // T137: non-copy payload bindings on projected fresh temporaries (OWN.0004) in every subject form, copy payloads, views from read calls on projected temporaries
	"r12/c28":   {"R12-delta", "other", "O39,E31,Q35,Y24,S28"},                     // T136 batch 8: view-bearing write parameters (TYPE.0029), possibly present Results (RESULT.0001), wrong-class names (NAME.0001), float/text patterns (SYN.0005)
	"r13/c29":   {"R13", "atomics", "H14,H15,H16,K16,K17,F1,G9,T29,O2,T9,E26,K12"}, // T139 atomics: ordering validity (THREAD.0007), writes/assignment/write-lending of cells (THREAD.0008), cell arrays, equality and copy of cell structs, cells bound from borrowed match subjects (then fenced), conditionals of cell places
	"r13/c30":   {"R13", "split", "O15,O19,O21,O12,O11,O5,O8,S14"},                 // T142 split halves used whole: dangling stores through fill/nested splits reaching the root and views kept past their referent (LOAN.0007), referent writes while split (LOAN.0001), O19 through nested calls and struct-held views, rebinding a half
	"r13/c31":   {"R13", "mixed-arms", "O36,O37,O4,O6,O7,F1,E4,O19,I5"},            // T142 mixed place/owned conditional arms as read arguments: ?, while/if conditions, break/return in arms, nested mixed arguments, moved places (OWN.0002/0003/0005), bindings (OWN.0001), Result places, views kept past the call
	"r13/c32":   {"R13", "constants", "T29,E24,E25,E26,E27,I22,T21,K5,Q32"},        // T140 constant evaluator: structural equality of structs, arrays, Option and payload enums with NaN and signed zero, char equality, checked_enum, traps in checked_add/to_float operands (CONST.0003)
	"r13/c33":   {"R13", "views", "O18,O36,Y23,T12"},                               // whole-array borrow `[..]` of a conditional of two array places (R13 note on TYPE.0009)
	"r13/c34":   {"R13-delta", "function-values", "A12,A13,T25,Y10,C6"},            // T143 obligation function values: @unsafe_call values joined in arrays and if arms, payloads, inside and outside trusted bodies (AUTH.0008 vs TYPE.0021)
	"r13/c35":   {"R13-delta", "noalloc", "C4,C5,C6,C7,T25"},                       // T143 @noalloc function values: conversion evidence from names, bindings, parameters, fields, call results, arms, elements (COST.0003), indirect calls through ordinary types (COST.0002)
	"r13/c36":   {"R13-delta", "results", "E4,E5,E31,O14"},                         // T146 Result obligations after element stores by computed and constant index in arrays of Option<Result>: overwrite, abandonment, loops, nested arrays, struct fields, moves
	"r13/c37":   {"R13-delta", "results", "E30,E31,E4,O5"},                         // a projection of move(x) or a fresh literal as a match subject abandoning the unselected Result parts
	"r13/c38":   {"R13-delta2", "noalloc", "C6,C5,T25"},                            // T148 every source form of a @noalloc function value (binding returned, field, array, Some/Ok, assignment, parens, arms, pattern variable, ?, spawn, for, view element, two hops)
	"r13/c39":   {"R13-delta2", "other", "A36,X30,Q35,S21"},                        // T147 A36 extern names used as values (NAME.0001) and X30 test-function references outside @test bodies
	"r13/c40":   {"R13-delta2", "constants", "T29,E24,E25,E26,E27,E28,Q32"},        // T29 as amended by VOTE9 K1: payload variants and structural equality in constants, ordering on non-ordered types (TYPE.0004), traps, call payload operands (CONST.0002), Result equality (RESULT.0001)
	"r13/c41":   {"R13-delta2", "other", "T29,T21,K5,H9,F1,O12,O19"},               // README unsupported-list probes: layout query and checked_enum of a later enum in a declaration length, enum payload worker argument, view into an inline enum payload kept past its arm
	"r13/c42":   {"R14", "split", "O11,O5,O8,O15,D6"},                              // rebinding a loan binding (split_write half, write/read Slice parameter) to a local name (OWN.0008 vs LOAN.0004); whole-array view of a parameter
	"r13/c43":   {"R14", "mixed-arms", "O36,O37,F1,S14,O12,O21,H2,H9,E31,O5,O18"},  // T153 lifted fences: views escaping from the owned path of a mixed match subject or iteration source (LOAN.0007), payload moves, spawn arguments reading temporaries (THREAD.0006), pending Result in a spawn temporary
	"r13/c44":   {"R14", "other", "T16,A19,A20,D6"},                                // T150 C layout: @repr(C) struct with bool or char fields, nested @repr(C) structs, extern parameters (TYPE.0011, ABI.0001)
	"r13/c45":   {"R14-delta", "views", "O36,O37,F1,O12,O19,O21,O7"},               // T154 escape routes of a view from the owned path of a mixed subject or source: outer arrays, fields, id functions, shared arms, else-if chains, parentheses, projections, inner loops, move arms
	"r13/c46":   {"R14-delta", "views", "S14,O36,O37,O19,O21,F1,D6"},               // iterated or matched conditional whose owned arm has no cleanup: loop-variable views kept or returned (LOAN.0007, LOAN.0006)
	"r13/c47":   {"R14-delta", "other", "H9,O36,O37,O15,T29"},                      // README unsupported-list probes: mixed conditional right of `||` and nested in arms, projected cleanup temporaries in conditional operands, sizeof(Threads), split_write over view elements of a field, enum-payload worker argument
	"r13/c48":   {"R14-delta2", "views", "S14,O36,O37,O21,O19"},                    // T156 no-cleanup owned-arm variants: struct arrays, id, match subject, else-if, parentheses, nested loops, break, places only
	"r13/c49":   {"R14-delta2", "other", "S26,K3,Y21,T28,B4,Y18"},                  // T157 intrinsic arity: wrong argument and type-argument counts in many contexts (TYPE.0007, TYPE.0006)
	"r13/dbg":   {"R13", "other", "T12,O18,O19,O17"},                               // reviewer debug fragments of the c31 prelude: Result-returning allocation, a view of Buffer bytes returned
	"r13/one3d": {"R13-delta", "results", "E4,E30,E31,S14"},                        // early c36 variants with the removed `drain` helper (matching borrowed elements of a moved array)
}

// Probe answers that a later vote, correction, fence decision or review
// changed, or that the probe stated with the wrong count or code; each
// cites its authority. A VOTE answer leaves the cell open (logged only).
var oracleProbeSuperseded = map[string]oracleProbeAnswer{
	"r07/b1/o07_move_in_operand_later_return_read":   {old: "OWN.0002", now: "OWN.0003+OWN.0003", citation: "VOTE10, O4,O6,O41,I5,D6,Q36 (two independent reads: move(p) on the back edge and return p.x after the break path that moved p)"},
	"r07/b2/r11_borrowed_match_does_not_discharge":   {old: "RESULT.0001", now: "accept", citation: "E30, E5 (a named owning place matched without move discharges on the selected arm; probe error since a432d2d)"},
	"r07/b2/r13_equality_no_discharge":               {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E28, E4, D6 (r and the compared Ok(1u8) are two abandoned values; R07 note 7 lookalike)"},
	"r07/b4/i09_for_over_call_result_array_pending":  {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "S28, E4, E5, S14; T129 B-12 (discard of r, plus the temporary array abandoned at loop end)"},
	"r07/b5/u01_unselected_write_view_live_after":    {old: "LOAN.0001", now: "accept", citation: "G30 (VOTE5 E1, isolated reading: no loan-liveness edges from the unselected arm); R07 finding 2, R07-delta V1"},
	"r07/b5/u16_shortcircuit_const_rhs":              {old: "OWN.0002", now: "accept", citation: "G30, I2 (VOTE5 E1: both right operands unselected, checked in isolation; R07-delta s04 reclassification)"},
	"r07/b5/u17_unselected_view_escape":              {old: "LOAN.0006", now: "LOAN.0006+TYPE.0009", citation: "G30, O19, LOAN.0006 for return loc[..]; O18, Y23, TYPE.0009 for a[..] on a Bytes parameter (whole-array form needs an array); probe error"},
	"r07/b6/s04_false_and_chain_double_move":         {old: "OWN.0002", now: "accept", citation: "G30, I2 (VOTE5 E1; R07-delta section 1 agrees s04 stays accepted)"},
	"r07/b6/s07_false_and_pending_operand":           {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "G30, S28, E4, O37 (helper's _ = r on a Result plus the abandoned argument temporary); R07-delta, T105"},
	"r07/b6/s07b_flag_and_pending_operand":           {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "S28, E4, O37 (helper discard plus argument temporary); R07-delta"},
	"r07/b6/s08_false_and_view_write":                {old: "LOAN.0001", now: "accept", citation: "G30 (VOTE5 E1: no loan liveness into the unselected operand); R07-delta V1"},
	"r07/f1/f01_idx_discard_unknown":                 {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E5, O36 (temporary array of possibly pending Results abandoned); T136 B-12"},
	"r07/f1/f02_idx_read_unknown":                    {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, O37; T136"},
	"r07/f1/f03_field_discard_unknown":               {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, O36; T136"},
	"r07/f1/f04_nested_field_read_unknown":           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, O37; T136"},
	"r07/f1/f05_call_result_field_unknown":           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31 (call result with unknown variant), E4, O37; T136"},
	"r07/f1/f05b_call_result_field_discard":          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f1/f06_mixed_arm_discard":                   {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36 (owned arm only; the read place carries no obligation); T136"},
	"r07/f1/f07_mixed_arm_read_nested_if":            {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36, O37; T136"},
	"r07/f1/f08_mixed_arm_match_grouped":             {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36; T136"},
	"r07/f1/f09_mixed_arm_projected_temp":            {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36, O37; T136"},
	"r07/f1/f10_enum_temp_payload_unknown":           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E5; T136"},
	"r07/f1/f11_let_binding_projected_temp":          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, O36; T136"},
	"r07/f1/f12_comparison_projected_temp":           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f1/f15_known_none_ok":                       {old: "accept", now: "RESULT.0001", citation: "E31 (the temporary array also holds mko()); T136 B-12"},
	"r07/f1/f16_call_arg_projected":                  {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f1/f17_for_over_projected_temp":             {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, S14 (temporary L abandoned at loop end); T136"},
	"r07/f1/f18_match_on_projected_temp":             {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f1/f19_if_cond_projected":                   {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f1/f20_return_projected":                    {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f2/g01_struct_init":                         {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, O36; T136"},
	"r07/f2/g02_array_elem":                          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f2/g03_assign_rhs":                          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f2/g04_compound":                            {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, I4; T136"},
	"r07/f2/g06_while_cond":                          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4 (one site); T136"},
	"r07/f2/g07_value_arm":                           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36; T136"},
	"r07/f2/g08_spawn_arg":                           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, H2, O37 (temporary ends after dispatch, T153); T136"},
	"r07/f2/g09_try_then_project":                    {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E2, O36 (Ok payload of ? is a fresh temporary); T136"},
	"r07/f2/g10_unary_binary_operand":                {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f2/g12_match_value_arm_projected":           {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, O36; T136"},
	"r07/f2/g13_slice_of_projected_temp":             {old: "TOOL.0015", now: "RESULT.0001+TYPE.0009", citation: "VOTE10, E31,O18,O40,Y23,D6"},
	"r07/f2/g14_nested_projected_elem_of_field":      {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f2/g15_fn_value_call_projected":             {old: "TOOL.0015", now: "RESULT.0001", citation: "E31 (indirect call result, unknown variant), T25; T136"},
	"r07/f2/g16_assert_arg":                          {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4; T136"},
	"r07/f3/h01_false_and_fence":                     {old: "TOOL.0015", now: "RESULT.0001", citation: "G30, I2, E31, E4; T136 B-12"},
	"r07/f3/h02_true_or_fence":                       {old: "TOOL.0015", now: "RESULT.0001", citation: "G30, I2, E31, E4; T136 B-12"},
	"r07/f3/h03_unselected_if_fence":                 {old: "TOOL.0015", now: "RESULT.0001", citation: "G10, G30, E31, E4; T136"},
	"r07/f3/h07_false_and_thread_handle":             {old: "OWN.0002", now: "accept", citation: "G30, I2 (VOTE5 E1: both right operands unselected; s04 shape after a returning arm)"},
	"r07/k1/k05_const_rotate":                        {old: "accept", now: "TYPE.0001", citation: "E22, K-table rotate_left count is usize, Q3 (3u32 is a contextual type mismatch; probe error, E22 unchanged since a432d2d)"},
	"r07/k1/k08_const_checked":                       {old: "accept", now: "TYPE.0001", citation: "VOTE11 Q1: E20, T4, Q37 (a defined shift with a mismatched right operand: TYPE.0001 at 3u32)"},
	"r07/n1/n07_comparison_left_pending_exit":        {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E28, E4, I5 (mk() and Ok(1u8) are two values; R07 note 7 gives two for this shape)"},
	"r07/p1/p01_payload_loan_write_owner":            {old: "LOAN.0001", now: "LOAN.0010", citation: "F1, O13, Q4 (a payload loan of a struct is not a View, so LOAN.0001 does not apply)"},
	"r07/p1/p02_payload_loan_operand_exit":           {old: "LOAN.0001", now: "LOAN.0010", citation: "F1, I5, O13, Q4"},
	"r07/p1/p03_payload_loan_try_in_operand":         {old: "LOAN.0001", now: "LOAN.0010", citation: "F1, I5, O13, Q4"},
	"r07/p1/p04_payload_loan_loop_break_write":       {old: "LOAN.0001", now: "LOAN.0010", citation: "F1, O13, Q4"},
	"r07/x1/x1_plain_read_pending":                   {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "S28, E4, O37 (helper's _ = r plus the argument temporary); R07-delta correction of note 5"},
	"r09/c1/a04_skip_len_of_const_array":             {old: "CONST.0002", now: "accept", citation: "T35 permits B2 len on constant array operands (VOTE6 F2); T34"},
	"r09/c11/l00_control_param":                      {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l01_unused_struct_field":                {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l02_used_struct_field":                  {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l03_enum_payload":                       {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l04_unused_fn_return":                   {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l05_const_type":                         {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l06_nested_array":                       {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l07_local_annotation":                   {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l08_fn_type_param":                      {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l09_extern":                             {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c11/l10_view_type":                          {old: "CONST.0002", now: "accept", citation: "T29 as amended by VOTE9 K1 (payload variant constructors and exhaustive match over them); T9, Y8; R13 finding 3, R13-delta2 notes"},
	"r09/c2/a17_skip_call_in_discriminant":           {old: "CONST.0002", now: "TYPE.0016+CONST.0002", citation: "T21, Y8, TYPE.0016 (explicit discriminants without @repr; one per enum, the missing repr being one premise under Q2); T34 CONST.0002 for the call in the skipped arm"},
	"r09/c2/a21_discr_unreachable":                   {old: "CONST.0002", now: "TYPE.0016+CONST.0002", citation: "T21, Y8, TYPE.0016 (no @repr); T34 CONST.0002 for unreachable() in the skipped arm (R09 finding 2)"},
	"r09/c3/b01_float_arith_len":                     {old: "TOOL.0015", now: "accept", citation: "T29 built-in scalar operations, I19, T9; TOOL.0015 was a stage-0 gap (R13 B-12, R13-delta2)"},
	"r09/c3/b02_wrapping_len":                        {old: "TOOL.0015", now: "accept", citation: "T29 built-in scalar operations (wrapping_add), I19, T9; R12 note 2 (T133)"},
	"r09/c4/q03_two_distinct_ops":                    {old: "CONST.0003+CONST.0003", now: "TYPE.0001+CONST.0003+CONST.0003", citation: "VOTE10, T9,T37,Q32,D6"},
	"r09/c4/q05_same_op_two_targets_dependent_discr": {old: "CONST.0003", now: "TYPE.0016+CONST.0003", citation: "T21, Y8, TYPE.0016 (explicit discriminants without @repr); Q32 one CONST.0003 for Z"},
	"r09/c4/q11_plain_enum":                          {old: "accept", now: "TYPE.0016", citation: "T21, Y8: an explicit discriminant requires @repr; TYPE.0016 once per enum (Q2)"},
	"r09/c4/q12_const_discr":                         {old: "accept", now: "TYPE.0016", citation: "T21, Y8, TYPE.0016 (explicit discriminants without @repr)"},
	"r09/c5/n13_unknown_value_then_child":            {old: "TOOL.0015", now: "RESULT.0001", citation: "E31, E4, E5: p.h.a overwritten after p.h = mkp() holds a possibly present Result; R12-delta B-12 and note 2, T136"},
	"r09/c8/i01_byvalue_param_return_item_view":      {old: "LOAN.0006", now: "LOAN.0007+LOAN.0007", citation: "VOTE10, O19,O21,Y9,D6"},
	"r09/c8/i02_write_root_inside_loop":              {old: "LOAN.0010", now: "LOAN.0008", citation: "VOTE12, S14,O13,Q4: the write argument overlaps the traversed field"},
	"r09/c8/i04_write_elem_inside_loop":              {old: "LOAN.0010", now: "LOAN.0008", citation: "VOTE12, S14,O13,Q4: the traversal reborrows the entire array"},
	"r09/c8/i11_const_root_noncopy":                  {old: "TOOL.0015", now: "accept", citation: "S14, T35, B1: iteration over a field of a constant struct (static storage); R10 B-12"},
	"r09/c8/i13_nested_loop_inner_over_item":         {old: "LOAN.0010", now: "LOAN.0008", citation: "VOTE12, S14,O13,Q4: the store overlaps the outer traversal reborrow"},
	"r09/c9/m01_char_escape_move_then_use":           {old: "OWN.0003", now: "OWN.0002", citation: "G30, S16, O4: the arm selected by value is the only path to the read; T121, R09-delta2"},
	"r09/c9/m02_char_escape_buffer":                  {old: "OWN.0005", now: "OWN.0002", citation: "G30, S16, O4, O7: T121, R09-delta2"},
	"r10/c12/j04_join_compare":                       {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E28, H5, E4: both the joined Result and the Ok(1u8) temporary are pending when compared; R10 T124 section"},
	"r10/c12/r03_byvalue_param_through":              {old: "LOAN.0006", now: "LOAN.0007", citation: "VOTE10, O19,O21,O37,Y9"},
	"r10/c12/r05_export_read_array_view":             {old: "accept", now: "ABI.0001", citation: "A18-A24 (attribute table), A19, A20: an @export parameter uses the Pert borrow mode read and an array type"},
	"r10/c12/t01_temp_iter_view_escape":              {old: "LOAN.0007", now: "TYPE.0009", citation: "O18, TYPE.0009: [0u8, 0u8][..] borrows a non-place; v's type is unknown so the escape is suppressed under D6; R10 note 4"},
	"r10/c12/t02_temp_iter_return_view":              {old: "LOAN.0007", now: "LOAN.0006+TYPE.0009", citation: "VOTE10, O18,O19,O40,Y23,D6"},
	"r10/c12/t03_temp_iter_buffer_fenced":            {old: "TOOL.0015", now: "accept", citation: "S14, O37, O22: an iterated Buffer-holding temporary is released at loop end; R11 B-12 (T129)"},
	"r10/c12/t04_temp_iter_result_fenced":            {old: "TOOL.0015", now: "RESULT.0001", citation: "VOTE11 Q4: E31, S14, O1 (_ = x reads a borrowed element: the obligation stays with the owner; one RESULT.0001 for the temporary array abandoned at loop exit)"},
	"r11/c16/l03":                                    {old: "LOAN.0007", now: "LOAN.0006", citation: "O19, B1, S14, Q2: one failed premise, the returned view does not derive from the declared static origin; R11 note 1 (\"a view of it returned is LOAN.0006\")"},
	"r11/c17/s03":                                    {old: "LOAN.0007+LOAN.0001", now: "LOAN.0007", citation: "O15, O21, O24, Q2, D6: the single invalidation `tmp = [5u8]` replaces the origin of the view stored through l (LOAN.0007 row names replacement); one premise, one code (Q4 would read LOAN.0001, but never both)"},
	"r11/c17/s08":                                    {old: "LOAN.0001", now: "LOAN.0008", citation: "O13, O15, Q4: `vs[1] = ...` inside the split body touches the array exclusively reborrowed by the halves; R11-delta n15 (access to the split array inside the body is LOAN.0008)"},
	"r11/c17/s11":                                    {old: "TOOL.0015", now: "accept", citation: "O15, S14: a half traversed read-only stores nothing; T142 B-12, R13 (\"want line is stale\")"},
	"r11/c19/w13":                                    {old: "FLOW.0001", now: "TYPE.0001", citation: "VOTE10, S39,T1"},
	"r11/c19/w17":                                    {old: "accept", now: "FLOW.0001", citation: "S11, G31, I19, T29, T34: `c || true` reads a parameter, so it is no constant expression and establishes no controlling value; the loop can complete normally (T128 left the absorption reading open; R11 note 2)"},
	"r11/c20/r01":                                    {old: "CONST.0004", now: "TYPE.0008", citation: "T9, O1, T35, D6: the repeated element [3u8; 1024] is an array, which does not copy implicitly; evaluation is not reached; R11 note 2 (nested repeats are TYPE.0008)"},
	"r11/c20/r02":                                    {old: "CONST.0004", now: "TYPE.0008", citation: "T9, O1, T35, D6: array element of a repeat does not copy implicitly"},
	"r11/c20/r03":                                    {old: "accept", now: "TYPE.0008", citation: "T9, O1, T35: array element of a repeat does not copy implicitly"},
	"r11/c20/r07":                                    {old: "accept", now: "TYPE.0008", citation: "T9, O1, T35: `[Z; 3]` repeats a constant array, which does not copy implicitly"},
	"r11/c20/r09":                                    {old: "CONST.0004", now: "TYPE.0008", citation: "T9, O1, T35, D6: struct element of a repeat does not copy implicitly; R11 note 2"},
	"r11/c21/a07":                                    {old: "TYPE.0028", now: "TYPE.0009", citation: "O18, T11, Q2, D6: `v[..]` on a view is an inadmissible whole-array borrow source; the destination type is then unknown, so S38 is not reached; R11 note 3"},
	"r11/c22/n05":                                    {old: "LOAN.0007", now: "TYPE.0027", citation: "K3, K9, fill row (element must copy implicitly under O1), Q2, D6: Holder does not copy; R11-delta (n05, n17 are TYPE.0027)"},
	"r11/c22/n17":                                    {old: "LOAN.0007", now: "TYPE.0027", citation: "K3, K9, fill row, O1, Q2, D6: an array value does not copy; R11-delta"},
	"r12/c23/g06":                                    {old: "TOOL.0015", now: "OWN.0001", citation: "O1, O4, Q3: named array passed by value without move; the 10000-element size is a stage-0 limit, not a spec rule (R12 note 1)"},
	"r12/c23/g07":                                    {old: "TOOL.0015", now: "OWN.0001", citation: "O1, O4: `let h = g;` assigns a named array by value without move"},
	"r12/c23/g08":                                    {old: "TOOL.0015", now: "OWN.0001", citation: "O1, O4: `g = h;` assigns a named array by value without move"},
	"r12/c23/g09":                                    {old: "TOOL.0015", now: "accept", citation: "E26, E27: structural == on u8 arrays borrows its operands"},
	"r12/c23/g18":                                    {old: "TOOL.0015", now: "OWN.0001", citation: "O1, O4, T35 (\"ordinary typing and ownership rules\"): a named constant array used by value without move (O38 forbids move(K), so copy(K) is the fix); worth a vote if constants are meant to be copied in"},
	"r12/c23/g20":                                    {old: "TOOL.0015", now: "OWN.0001+OWN.0001", citation: "O4, O36, G10, G30, D6, Q6: each value arm names g by value without move; the `_` arm of a non-target-dependent match is checked as ordinary code, and the two arm sites are independent (count open to a D6 reading)"},
	"r12/c23/g21":                                    {old: "OWN.0002", now: "LOAN.0007", citation: "O21, Q2: the view v survives the move of its origin g and is used after it; no read of g itself occurs"},
	"r12/c24/p02":                                    {old: "accept", now: "OWN.0004", citation: "F1, O36, O5: matching a projection of a fresh temporary transfers the non-copy payload out of a still-owned aggregate; T137, R12-delta"},
	"r12/c24/p03":                                    {old: "accept", now: "OWN.0004", citation: "F1, O36, O5; T137, R12-delta"},
	"r12/c24/p04":                                    {old: "LOAN.0007", now: "TYPE.0001", citation: "VOTE10, O18,O40,T12"},
	"r12/c24/p14":                                    {old: "LOAN.0006", now: "TYPE.0001", citation: "VOTE10, O18,O40,T12"},
	"r12/c24/p20":                                    {old: "accept", now: "OWN.0004", citation: "O5, O36: `let o = mt(a).o` moves a non-copy field out of the temporary aggregate; R12 note 6 (\"OWN.0004 is right\"), consistent with T137"},
	"r12/c27/m10":                                    {old: "accept", now: "LOAN.0007", citation: "O37, O36, O21: the read loan of the fresh temporary argument ends at the end of view_of, so its returned view is dead when len uses it; owner answer Q-R (acceptance.md: no derived-use extension); R12-delta"},
	"r12/c28/o05":                                    {old: "TYPE.0029", now: "TYPE.0029+RESULT.0001", citation: "O39; S28, E5: `_ = out` discards a Result, which S28 forbids independently of the parameter-type error (D6); o02/o04 (Option, enum) have no such second error"},
	"r13/c29/a20":                                    {old: "TOOL.0015", now: "accept", citation: "F1, K17, O12; fence lifted by T153; R14 B-12 and notes (want recorded the fence)"},
	"r13/c29/a21":                                    {old: "TOOL.0015", now: "accept", citation: "S14, F1, K17; T153 (fence lifted, native count fixed); R14 notes"},
	"r13/c29/a22":                                    {old: "TOOL.0015", now: "accept", citation: "F1, K17; T153; R14 notes"},
	"r13/c29/a23":                                    {old: "TOOL.0015", now: "accept", citation: "F1, K17; T153; R14 notes"},
	"r13/c29/a24":                                    {old: "TOOL.0015", now: "accept", citation: "F1, K17; T153; R14 notes"},
	"r13/c29/a35":                                    {old: "THREAD.0008", now: "NAME.0001", citation: "S21, B3, NAME.0001 row: `swap` is not a built-in (no row in chapter 09); R13 \"T139 conformance\" (reviewer's own mistake)"},
	"r13/c29/a36":                                    {old: "THREAD.0008", now: "NAME.0001", citation: "S21, B3, D6: `replace` is not a built-in; the later use of `old` has only the failed premise; R13 \"T139 conformance\""},
	"r13/c30/h15":                                    {old: "TOOL.0015", now: "OWN.0008", citation: "O5, O8, O11, D6: binding a split half by value; LOAN.0004 (O11) dropped as cascade per T51 decision 3 (reopen if Q2 is read as favouring LOAN.0004); T153 lead-edited row T142-split-half-rebound; R14 B-12"},
	"r13/c31/m02":                                    {old: "accept", now: "LOAN.0007", citation: "O37 (read loan of the owned arm's temporary ends at the end of the call), acceptance.md Q-R owner answer, O12, O21; R12-delta (m10 reading), R13 notes \"conservative rejections\""},
	"r13/c31/m10":                                    {old: "OWN.0005", now: "OWN.0003+OWN.0005", citation: "O6 (read of `q` not initialized on every path) and O7 (mixed cleanup join after the arm that moves `q`), independent under D6; R13 \"my want errors\" m10. OWN.0002 (O4) is the alternative code for the read (R07 accepted OWN.0003)"},
	"r13/c31/m13":                                    {old: "TOOL.0015", now: "accept", citation: "O36, O37, I5: the mixed conditional is a read argument inside the match subject; `first` returns u8; R13 \"my want errors\" m13"},
	"r13/c32/e22":                                    {old: "accept", now: "CONST.0003", citation: "T29 (VOTE9 K1 structural equality), E26, B10, Q32: in f32 0.1+0.2 rounds to 0x3e99999a == 0.3f32, so the selected arm divides by zero; R13 \"T140 conformance\" and notes (wrong want)"},
	"r13/c33/v01":                                    {old: "accept", now: "TYPE.0009", citation: "Place term (path or parenthesized place with selections), Y23, O18, TYPE.0009 row: a conditional is not a place form, so `(if ...)[..]` is no whole-array borrow; O36 only keeps the arms' place restrictions. R13 notes call this conservative; consistent with T154 (q03, s02) and R14-delta2 (c48 n10)"},
	"r13/c35/g25":                                    {old: "accept", now: "accept", citation: "VOTE10, C5,C6,C7,C32"},
	"r13/c36/r04":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E5, E31: `rs[i] = None` may overwrite the pending rs[0]; rs is then abandoned at the normal exit possibly holding it (E4); two independent sites under D6 (same counting as T129 for R07 b4/i09)"},
	"r13/c36/r05":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E5, E31, E4, D6: computed-index overwrite of possibly pending rs[0], then abandonment at exit"},
	"r13/c36/r06":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E5, E31, E4, D6: `rs[2] = None` may overwrite the Result stored at rs[i]; rs abandoned at exit possibly holding it"},
	"r13/c36/r07":                                    {old: "RESULT.0001", now: "RESULT.0001", citation: "VOTE10, E4,E5,E31,E32"},
	"r13/c36/r13":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001+RESULT.0001", citation: "E5, E31, D6: each of rs[0], rs[1], rs[2] = None may overwrite the Result stored at rs[i] (three independent sites); nothing pending remains at exit"},
	"r13/c36/r15":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E5, E31, E4, D6: `rs[1] = None` may overwrite rs[i] (k path); rs abandoned at exit holding pending Results"},
	"r13/c36/r18":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E5, E31, E4, D6: `rs[0] = Some(mk(3))` may overwrite rs[i % 3]; rs abandoned at exit holding pending Results"},
	"r13/c39/x02":                                    {old: "NAME.0001", now: "NAME.0001+NAME.0001", citation: "A36, Q35, D6: one NAME.0001 at each value use of `ext` (two arms); the call through `g` has only the failed premise; R13-delta2 A36 (\"one NAME.0001 per name\")"},
	"r13/c39/x05":                                    {old: "NAME.0001", now: "accept", citation: "VOTE10, A36,F5"},
	"r13/c39/x09":                                    {old: "NAME.0001", now: "NAME.0001+NAME.0001", citation: "A36, Q35, D6: both operands of `==` are value uses of `ext`; R13-delta2 A36 (\"both operands of ==\")"},
	"r13/c40/k01":                                    {old: "RESULT.0001", now: "RESULT.0001+RESULT.0001", citation: "E28, E4, T29 (VOTE9 K1): `Ok(1u8)` and the use of Result constant `A` are each a Result constructed only to be compared; R13-delta2 (\"once per operand\")"},
	"r13/c41/d04":                                    {old: "TOOL.0015", now: "accept", citation: "F1, O12 (derived loans), O19: the view of the payload place derives from parameter origin `e`; fence lifted by T152; R14 B-12 and notes (R14 notes the F1/O12 wording)"},
	"r13/c42/o01":                                    {old: "LOAN.0004", now: "OWN.0008", citation: "O5, O8, O11, D6: `let m = r` of a split half; LOAN.0004 is the cascade of OWN.0008 by T51 decision 3 (reopen if Q2 is read as favouring LOAN.0004); R14 \"seven edited oracle rows\" and notes"},
	"r13/c42/o02":                                    {old: "LOAN.0004", now: "OWN.0008", citation: "O5, O8, O11, D6; T51 decision 3; R14 (u8 half)"},
	"r13/c42/o03":                                    {old: "LOAN.0004", now: "OWN.0008", citation: "O5, O8, O11, D6; T51 decision 3; R14 (write Slice parameter)"},
	"r13/c42/o04":                                    {old: "LOAN.0004", now: "OWN.0008", citation: "O5, O8, O11, D6; T51 decision 3; R14 (read Slice parameter)"},
	"r13/c43/q03":                                    {old: "LOAN.0007", now: "TYPE.0009", citation: "Place term, Y23, O18, TYPE.0009 row: `(if ...).arr[..]` borrows a non-place; T154 B-12 and R14 notes (probe error, conservative TYPE.0009)"},
	"r13/c43/q07":                                    {old: "OWN.0005", now: "accept", citation: "O36, F1, O37: the place path only borrows `o`, so reusing `o` later is valid; R14 \"Checker\" (q07 wrong want), R14-delta and R14-delta2 want lists, T154"},
	"r13/c43/s02":                                    {old: "THREAD.0006", now: "TYPE.0009", citation: "Place term, Y23, O18, TYPE.0009 row: `mk2(a).arr[..]` borrows a projection of a fresh temporary, not a place; T154 B-12, R14 notes"},
	"r13/c45/e12":                                    {old: "LOAN.0007", now: "LOAN.0007+OWN.0005", citation: "O12, O21, O37 (view of the owned path kept past the match) and O7 (`q` moved on one arm only, mixed cleanup join); R14-delta table and want notes, R14-delta2 want notes"},
	"r13/c48/n10":                                    {old: "LOAN.0007", now: "TYPE.0009", citation: "Place term, Y23, O18, TYPE.0009 row: `(if ...)[..]` as the iteration source is no whole-array borrow of a place; R14-delta2 c48 (n10 TYPE.0009)"},
	"r13/dbg/d3":                                     {old: "accept", now: "TYPE.0001", citation: "VOTE10, O18,O40,T12"},
	"r13/one3d/r02":                                  {old: "accept", now: "RESULT.0001", citation: "E30, E31, S14: the unused helper `drain` iterates `move(rs)` and matches borrowed elements, which discharges no obligation, so the moved array is abandoned at loop exit possibly holding Results; R13-delta notes (drain helper removed as wrong)"},
	"r13/one3d/r08":                                  {old: "accept", now: "RESULT.0001", citation: "E30, E31, S14: same `drain` abandonment; `f` transfers rs to drain correctly; R13-delta notes"},
	"r07/b1/o01_move_in_loop_in_arm":                 {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b1/o02_move_in_loop_in_match_arm":           {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b1/o08_continue_loop_moves_again":           {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b3/t07_spawn_in_loop_moves":                 {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b5/u03_loop_backedge_inside_unselected_own": {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b5/u03b_loop_backedge_inside_shadowed_own":  {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b5/u11_unselected_in_selected_in_loop":      {old: "OWN.0002", now: "OWN.0003+OWN.0003", citation: "VOTE10, O4,O6,O41,D6,Q36"},
	"r07/b6/s04b_flag_and_chain_double_move":         {old: "OWN.0002", now: "OWN.0002", citation: "VOTE10, O4,O41,I2,Q36"},
	"r09/c11/d05_drop_in_loop":                       {old: "OWN.0002", now: "OWN.0003", citation: "VOTE10, O4,O6,O41,Q36"},
	"r07/b1/l05_operand_loop_in_arm_write":           {old: "LOAN.0010", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/b1/l07_operand_nested_call_write_break":     {old: "LOAN.0010", now: "SYN.0001+SYN.0001+SYN.0001+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/b1/l08_struct_init_view_then_write_in_later_field_match": {old: "LOAN.0001", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/b1/l10_compound_assign_rhs_write":                        {old: "LOAN.0009", now: "SYN.0001+SYN.0001+SYN.0001+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/b3/t03_spawn_arg_later_return_write":                     {old: "LOAN.0010", now: "SYN.0001+SYN.0001+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/b4/fv08_indirect_view_return_then_write":                 {old: "LOAN.0001", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/f2/g05_index":                     {old: "TOOL.0015", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r07/f2/g11_cast":                      {old: "TOOL.0015", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c1/a05_skip_static_read":          {old: "CONST.0002", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c1/a17_skip_call_in_discriminant": {old: "CONST.0002", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c1/a20_extern_call_skip":          {old: "CONST.0002", now: "SYN.0001+SYN.0001+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c6/x_1_usize":                     {old: "RESULT.0001", now: "LEX.0006+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c6/y_1_usize":                     {old: "RESULT.0001", now: "LEX.0006+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r09/c9/m04_x_escape":                  {old: "OWN.0003", now: "LEX.0008+SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r11/c17/s16":                          {old: "accept", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r11/c19/w04":                          {old: "FLOW.0001", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r11/c19/w19":                          {old: "FLOW.0001", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r12/c23/g19":                          {old: "TOOL.0015", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r12/c27/m03":                          {old: "OWN.0004", now: "SYN.0004", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r12/c28/e10":                          {old: "accept", now: "SYN.0004+SYN.0004", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r13/c34/f16":                          {old: "AUTH.0008", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r13/c40/k02":                          {old: "RESULT.0001", now: "SYN.0001+SYN.0003", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r13/c43/q10":                          {old: "LOAN.0007", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r13/c45/e13":                          {old: "LOAN.0007", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
	"r13/c49/i14":                          {old: "TYPE.0007", now: "SYN.0001", citation: "02-grammar: the probe does not parse (armValue is one expression, no nested patterns, no casts, one origin); probe error, checked at T158"},
}
