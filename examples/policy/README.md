# policy

A project rule file with two rules and a fixture pair for each.

The package `shop` has a pure `domain` layer and a `store` layer that
calls it. [`rules/shop.rules`](rules/shop.rules) states two rules:

- `layers`: no module under `shop::domain` imports anything under
  `shop::store`;
- `pure`: every public function under `shop::domain` has a declared
  contract with status `verified` or `trust_dependent`.

Shows:

- selectors (`select domain = Module where under(...)`), rules with
  `every`, `must` and `because`, and the `exists(imports, ...)` and
  `exists(contract, ...)` predicates;
- the `policy` and `fixtures` entries of the plan: each rule has a `pass`
  package that must satisfy it and a `fail` package that must break it,
  and the `witness` names the marker that expects the violation;
- the `//~` marker in a `fail` fixture, which names the diagnostic code,
  the rule, the witness label and the source text it points at;
- that a broken rule fails `pert check` with `RULE.0001` and the rule's
  `because` text.

Sources: [`src/domain/pricing.pert`](src/domain/pricing.pert),
[`src/store/orders.pert`](src/store/orders.pert) and
[`fixtures/`](fixtures); five `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/policy "$work/policy"
cd "$work/policy"
pert plan --write-lock
pert check
pert test
```

`pert check` lists one `rule` record per rule and one `item` record per
fixture. To see a rule fail, add `import shop::store::orders;` to
`src/domain/pricing.pert` in your copy and run `pert check` again: the
outcome is `violated` with a `RULE.0001` diagnostic for `shop::layers`,
`NAME.0007` for the import cycle and `NAME.0008` for the unused import.
