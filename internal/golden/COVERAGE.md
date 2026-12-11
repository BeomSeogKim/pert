# Coverage of the golden corpus

The corpus under `testdata/` holds one case per `.pert` file, named after
the provision it exercises, with its expectation in the `.golden` file
beside it (see `corpus_test.go`). `TestCoverage` checks this file: every
provision of [chapter 02](../../spec/02-grammar.md) and
[chapter 18](../../spec/18-formatting.md) and every EBNF production of
chapter 02 has one row; a `covered` row names existing cases; an `n/a` row
gives the reason; every case appears in some `covered` row.

Every case that parses is also checked against M27: its rendering is a
fixed point, reparses to the same tree modulo the erased unit result of M2,
and keeps every comment and documentation line. Every case that does not
parse is also checked to be refused by `fmt` (S5).

## Provisions

| Item | Status | Cases or reason |
|---|---|---|
| Y1 | covered | Y1_longest_token, Y1_reject_bom, Y1_reject_lone_cr, Y1_reject_no_token, Y1_reject_nul, Y1_reject_utf8 |
| Y2 | covered | Y2_comments |
| Y3 | covered | Y3_numerals, Y3_minus_is_a_token, Y3_reject_digit_after_suffix, Y3_reject_ident_after_numeral, Y3_reject_separator, Y3_reject_suffix |
| Y4 | covered | Y4_period_in_numeral, Y4_reject_trailing_period |
| Y5 | n/a | Numeric values and their range are decided by the checker under T2 and T3; `internal/lit` tests the conversion. |
| Y6 | covered | Y6_escapes, Y6_reject_empty_char, Y6_reject_line_continuation, Y6_reject_out_of_range, Y6_reject_raw_control, Y6_reject_surrogate, Y6_reject_two_scalars, Y6_reject_unknown_escape, Y6_reject_unterminated |
| Y7 | n/a | Attribute signatures and placement are checked against S31, C5 and X26 by the checker; the attribute syntax is in S31_attributes. |
| Y8 | n/a | Arity of a parameterized built-in, and T21 and T9, are checker rules; the type syntax is in T9_types. |
| Y9 | covered | Y9_origins, Y9_origin_in_parameter |
| Y10 | covered | Y10_function_types |
| Y11 | covered | Y11_extern_c_function_type |
| Y12 | covered | Y12_statement_heads |
| Y13 | covered | Y13_assignment_places, Y13_reject_call_destination, Y13_reject_literal_destination |
| Y14 | n/a | Binding names, types, modes and payload counts are compared by the checker. |
| Y15 | n/a | The parser accepts any alternative (Y15_literal_alternatives, under `patterns`); `TYPE.0026` for a non-variant alternative, coverage and payload bindings are checker rules, tested in `internal/check`. |
| Y16 | covered | Y16_left_fold, Y16_parenthesized_comparisons, Y16_reject_chained_comparison, Y16_reject_chained_equality |
| Y17 | covered | S36_type_closers, S36_reject_shift_closer |
| B4 | covered | Y18_typed_calls, Y18_reject_qualified_type_arguments |
| Y18 | covered | Y18_typed_calls, Y18_reject_qualified_type_arguments, Y18_reject_user_type_arguments |
| Y19 | covered | Y19_layout_queries, Y19_reject_offsetof_without_field |
| Y20 | covered | Y20_named_fields, Y20_reject_mixed_arguments, Y20_reject_positional_then_named, S31_attributes, Y10_function_types |
| Y21 | n/a | Resolving the callee and initializing every field are checker rules; the construction syntax is in Y20_named_fields. |
| Y22 | covered | Y22_brace_starts_branch, Y22_reject_brace_construction |
| Y23 | covered | Y23_write_and_move, Y23_reject_write_call, O4_reject_move_value |
| Y24 | covered | Y24_literal_patterns, Y24_reject_float_pattern, Y24_reject_text_pattern |
| Y25 | n/a | Policy files are tokenized by `internal/policy`, not by the Pert lexer. |
| M1 | covered | M1_semantically_invalid |
| M2 | covered | M2_unit_result, M2_unit_kept, M2_literal_spellings, M2_comparisons_and_closers, M2_grouping_and_order, M2_empty_attribute_parens |
| M3 | covered | M3_indentation |
| M4 | covered | M4_width_exactly_100, M4_width_101_breaks, M4_width_counts_scalars |
| M5 | covered | M5_suffix_counts, M5_suffix_fits, M5_suffix_breaks |
| M6 | covered | M6_unbreakable_token |
| M7 | covered | M7_line_endings, M7_empty_file, M7_whitespace_only, M7_comment_only_crlf |
| M8 | covered | M8_tight_gaps |
| M9 | covered | M9_no_trailing_space |
| M10 | covered | M10_blank_lines |
| M11 | covered | M11_attributes |
| M12 | covered | M12_braces |
| M13 | covered | M13_result_header |
| M14 | covered | M14_fixed_operands |
| M15 | covered | M15_binary_breaks |
| M16 | covered | M16_chains |
| M17 | covered | M17_call_chunks |
| M18 | covered | M18_expression_arms |
| M19 | covered | M19_scoped_headers |
| M20 | covered | M20_no_implicit_break |
| M21 | covered | M21_comments |
| M22 | covered | M22_erased_comma_comments |
| M23 | covered | M23_documentation, M23_blank_before_first_declaration, M23_blank_lines_between_detached_runs, M23_detached_before_attached, M23_detached_runs_never_merge, M23_detached_runs_later_gap |
| M24 | covered | M24_comment_breaks, M24_forced_by_comment |
| M25 | n/a | Withdrawn; its successor is M30. |
| M26 | covered | M26_malformed_marker |
| M27 | covered | M27_round_trip |
| M28 | n/a | `fmt --check` and the per-file statuses are command behaviour, tested by `internal/driver/fmt_test.go`. |
| M29 | n/a | Selection of the files `fmt` formats is command behaviour, tested by `internal/driver/fmt_test.go`. |
| M30 | covered | M30_marked_valid, M30_marked_unparsable, M30_trailing_marker_is_not_verbatim |

## Productions

| Item | Status | Cases or reason |
|---|---|---|
| dec | covered | Y3_numerals |
| bin | covered | Y3_numerals, Y3_reject_digit_after_suffix |
| oct | covered | Y3_numerals |
| hex | covered | Y3_numerals |
| digits | covered | Y3_numerals, Y3_reject_separator |
| intSuffix | covered | Y3_numerals, Y3_reject_suffix |
| fltSuffix | covered | Y3_numerals |
| int | covered | Y3_numerals, Y3_reject_ident_after_numeral |
| exponent | covered | Y3_numerals, Y3_minus_is_a_token |
| float | covered | Y3_numerals, Y4_period_in_numeral |
| char | covered | Y6_escapes, Y6_reject_empty_char, Y6_reject_two_scalars |
| text | covered | Y6_escapes, Y6_reject_unterminated, Y6_reject_raw_control |
| escape | covered | Y6_escapes, Y6_reject_unknown_escape, Y6_reject_surrogate |
| literal | covered | S29_primary_forms |
| file | covered | S7_declarations, M7_empty_file |
| declaration | covered | S7_declarations, S31_attributes |
| visibility | covered | S22_visibility, S22_reject_import_visibility |
| importDecl | covered | S7_declarations |
| definition | covered | S7_declarations |
| fnDecl | covered | S7_declarations, S2_reject_reserved_name |
| externDecl | covered | S7_declarations |
| params | covered | S7_declarations |
| param | covered | S7_declarations, S2_identifiers |
| mode | covered | S7_declarations |
| structDecl | covered | S7_declarations |
| field | covered | S7_declarations |
| enumDecl | covered | S7_declarations |
| variant | covered | S7_declarations |
| constDecl | covered | S7_declarations |
| attribute | covered | S31_attributes |
| attrArg | covered | S31_attributes, S31_reject_attribute_expression |
| path | covered | S29_primary_forms |
| qualified | covered | S7_declarations, S16_patterns |
| binding | covered | S14_for, S35_scoped_statements |
| type | covered | T9_types, Y9_origins |
| dataType | covered | T9_types |
| functionType | covered | Y10_function_types |
| typeParam | covered | Y10_function_types |
| block | covered | S13_if_while |
| stmt | covered | S9_simple_statements, S9_reject_missing_semicolon |
| local | covered | S9_simple_statements, S2_reject_discard_name, S8_reject_missing_initializer |
| assignOp | covered | S9_simple_statements, S18_reject_assignment_value |
| ifStmt | covered | S13_if_while |
| whileStmt | covered | S13_if_while |
| forStmt | covered | S14_for |
| matchStmt | covered | S12_match_statement |
| stmtArm | covered | S12_match_statement |
| splitStmt | covered | S35_scoped_statements, S35_reject_split_without_else, S35_reject_split_one_binding |
| spawnStmt | covered | S35_scoped_statements, S35_reject_spawn_as_value |
| patterns | covered | S12_match_statement, Y15_literal_alternatives |
| pattern | covered | S16_patterns, S16_reject_bare_name, S16_reject_nested_payload, S16_reject_literal_payload |
| patLiteral | covered | Y24_literal_patterns |
| variantHead | covered | S16_patterns |
| expr | covered | S29_precedence |
| orExpr | covered | S29_precedence |
| andExpr | covered | S29_precedence |
| cmp | covered | S29_precedence |
| bitOr | covered | S29_precedence |
| bitXor | covered | S29_precedence |
| bitAnd | covered | S29_precedence |
| shift | covered | S29_precedence |
| sum | covered | S29_precedence |
| product | covered | S29_precedence |
| prefix | covered | S29_precedence |
| postfix | covered | S29_primary_forms, Y16_left_fold |
| callSuffix | covered | Y20_named_fields, S34_reject_empty_list_comma, S34_reject_double_comma |
| fieldInit | covered | Y20_named_fields |
| arg | covered | Y23_write_and_move |
| primary | covered | S29_primary_forms, S34_reject_tuple |
| typedCall | covered | Y18_typed_calls |
| layout | covered | Y19_layout_queries |
| array | covered | S34_lists |
| place | covered | Y13_assignment_places |
| ifExpr | covered | S33_expression_forms, S33_reject_if_without_else |
| matchExpr | covered | S33_expression_forms |
| valueArm | covered | S33_expression_forms |
| armValue | covered | S33_expression_forms, S33_reject_statement_in_arm |
