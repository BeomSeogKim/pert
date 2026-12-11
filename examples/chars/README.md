# chars

Classifying and scanning characters.

Shows:

- `char` literals, including `'\t'`, `'\u{10FFFF}'` and non-ASCII `'é'`;
- `match` on a `char` with literal arms and a `_` arm, and an exhaustive
  `match` on an enum whose variant carries a payload (`Class::Digit(u32)`);
- ordering of `char` values by scalar value (`c >= 'a' && c <= 'z'`);
- `for` over a slice of `char`, `checked_mul` and `checked_add` for a
  number that must not overflow.

A `char` has no numeric conversion, so a digit's value comes from a
`match`, not from arithmetic on the character.

Source: [`src/scan.pert`](src/scan.pert), seven `@test` functions.

## Run

After the setup in the [examples README](../README.md#running-an-example):

```sh
cp -R examples/chars "$work/chars"
cd "$work/chars"
pert plan --write-lock
pert check
pert test
```
