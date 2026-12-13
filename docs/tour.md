# A short tour of Pert

Pert in about fifteen minutes, for people and for coding agents. The tour
uses only the packages in [`examples/`](../examples/README.md) and what
[`README.md`](../README.md) says. It shows what the stage-0 compiler does
today, not the whole language: the specification in [`spec/`](../spec/README.md)
is a draft, and stage 0 covers only part of it (see
[What stage 0 does not do yet](../README.md#what-stage-0-does-not-do-yet)).

How to trust it. Every code block is one of two kinds, and says which:

- **Example:** copied from a file under `examples/`.
- **Checked:** a small change to an example, run through `pert check`; the
  diagnostics shown are the output of that run, copied from a diagnostic
  record and shortened only by leaving out the plan and timing records.

## Setup

Build `pert` and prepare a toolchain copy and a work directory, as
[`examples/README.md`](../examples/README.md#running-an-example) describes:

```sh
go build ./cmd/pert
export PATH="$PWD:$PATH"
work=$(mktemp -d)
cp -R internal/driver/testdata/milestone "$work/"
export PERT_TOOLCHAIN_ROOT="$work/milestone/toolchain"
```

Each section below says which example to copy into `$work`. Always work on
a copy. A `cp -R examples/...` line runs from the root of this repository, so
return there (`cd -`, or `cd` to where you built `pert`) before it.

## 1. The plan

A package is a directory with a plan, `build.plan.json`, a lock,
`build.lock.json`, and sources under `src/`. The plan says what the package
is called, what it builds, for which target, and with which toolchain.
Example, `examples/decoder/build.plan.json`:

```json
{
  "schema": "1.0",
  "package": "decoder",
  "source_root": "src",
  "products": [
    { "kind": "static_library", "name": "decoder", "entry": "decoder::frame" }
  ],
  "targets": [{ "id": "aarch64-apple-darwin", "min_os": "13.0" }],
  "toolchain": "milestone"
}
```

The lock pins the digests of the toolchain and the target files on your
machine, so the examples ship without one. `pert plan --write-lock` writes
it, and no other command does:

```sh
cp -R examples/decoder "$work/decoder"
cd "$work/decoder"
pert plan --write-lock | head -1
pert check | head -1
```

```text
result 1.1 plan resolved
result 1.1 check satisfied
```

Every command prints compact text: one tab-separated record per line, the
first being `result <schema> <command> <outcome>`. `--json` prints the same
result as one JSON object. The exit status follows from the outcome, so an
agent can branch on the outcome and the status instead of parsing messages
(README, "Commands").

## 2. A module

A file under `src/` is a module. Its path is the package name followed by
the file's path under `src/`, so `src/frame.pert` in the package `decoder`
is `decoder::frame`. A declaration is private to its module unless it is written `pub` (spec S22). Example,
`examples/decoder/src/frame.pert`:

```pert
pub enum FrameError {
    Truncated,
    TooLarge,
    BadKind
}

pub struct Header {
    size: u32,
    kind: u8
}
```

A module reaches another with `import`. Example,
`examples/policy/src/store/orders.pert`:

```pert
import shop::domain::pricing;
```

The file then calls `pricing::line_total(unit, quantity)`. In the package
`shop`, `src/domain/pricing.pert` is `shop::domain::pricing`.

`pert fmt` writes the canonical layout of every source, and `pert fmt
--check` reports whether the sources are canonical without changing them.
`check` reports the format state in its `plan` record, so run `pert fmt`
first.

## 3. Values and views

Integers carry their type, and a literal may say which: `0u8`, `5usize`.
Structs are built with named fields, and a
function says how it uses each parameter. Example,
`examples/ring/src/ring.pert`:

```pert
const CAPACITY: usize = 4;

pub struct Ring {
    items: [u32; CAPACITY],
    head: usize,
    count: usize
}

pub fn new_ring() -> Ring {
    return Ring(items: [0, 0, 0, 0], head: 0, count: 0);
}

// Appends `value`. Returns true when the oldest value was overwritten.
pub fn push(r: write Ring, value: u32) -> bool {
    let tail = (r.head + r.count) % CAPACITY;
    r.items[tail] = value;
    if r.count == CAPACITY {
        r.head = (r.head + 1) % CAPACITY;
        return true;
    }
    r.count += 1;
    return false;
}
```

- `r: write Ring` borrows the ring exclusively, so the function may assign to
  its fields and elements. A caller writes `push(write r, 10)`.
- `r: read Ring` borrows it for reading. A caller writes nothing extra.
- A plain parameter such as `value: u32` receives a value.

A **view** is an immutable borrow of a sequence. `Bytes` is the built-in
name for `Slice<u8>`, and `View<Bytes> from src` says that the view returned
borrows from the parameter `src`. Example, `examples/decoder/src/frame.pert`:

```pert
@noalloc
pub fn decode(src: read Bytes, limit: u32) -> Result<View<Bytes> from src, FrameError> {
    let n = payload_len(src, limit)?;
    let end = match checked_add(5usize, convert<usize>(n)) {
        Some(v) => v,
        None => return Err(FrameError::Truncated)
    };
    return match checked_slice(src, 5, end) {
        Some(v) => Ok(v),
        None => Err(FrameError::Truncated)
    };
}
```

The payload that `decode` returns is not a copy: it points into `src`. The
compiler keeps track of that, as the next section shows. `@noalloc` asks the
compiler to verify that `decode` never allocates; the query in section 9
shows the verdict.

### Constants in static storage

A constant of array or struct type lives in static storage for the whole
program, so a view of it can be returned (`from static`), and `len` and an
element selection can be used in other constants. A constant that a `match`
tests selects its arm at compile time, so a function whose selected arm
returns needs no return after the `match`. Checked: this block is appended
to the end of `examples/decoder/src/frame.pert` in a copy of the example (it
starts at line 147):

```pert
const KINDS: [u8; 3] = [1, 2, 3];

const KIND_COUNT: usize = len(KINDS);

const LAST_KIND: u8 = KINDS[2];

fn known_kinds() -> View<Bytes> from static {
    return KINDS[..];
}

const MODE: u8 = 2;

fn mode_width() -> u8 {
    match MODE {
        1 => {
            return 8;
        },
        2 => {
            return 16;
        },
        _ => {}
    }
}

@test
fn the_table_lives_in_static_storage() {
    assert_eq(KIND_COUNT, 3usize);
    assert_eq(LAST_KIND, 3u8);
    let v = known_kinds();
    assert_eq(len(v), 3usize);
    assert_eq(v[1], 2u8);
    assert_eq(mode_width(), 16u8);
}
```

`pert fmt --check` accepts it, and `pert check` and `pert test` end with
`satisfied` and `passed`:

```text
result 1.1 check satisfied
result 1.1 test passed
```

The test is `decoder::frame::the_table_lives_in_static_storage`. Change
`MODE` to `3` and no arm of the `match` returns, so `mode_width` has a path
without a return. `pert check` ends with `violated`, and its diagnostic is:

```text
diag	code="FLOW.0001"	targets=["aarch64-apple-darwin"]	at="decoder/src/frame.pert:169:1"	span=["decoder/src/frame.pert",3683,3684]	msg="non-unit function has a path without a return"	id=["occ:sha256:bc8e7987bd5dbd8cd45019f2297e62f84a3777f23ff040e1a4047d8527de20ce"]
```

The constant `target::os` is one of these constants, and the plan can name
several targets. Whether a function can complete normally is decided for
each of them. Checked: this function is appended to the end of
`examples/ring/src/ring.pert` in a copy of the example (it starts at line
111):

```pert
fn page_size() -> u32 {
    if target::os == target::Os::Macos {
        return 16384;
    }
}
```

With the one target of the example plan, `aarch64-apple-darwin`, `pert check`
ends with `satisfied`: on that target the `if` always returns. Now list a
second target in the plan, copied from the first, and write the lock again
with `pert plan --write-lock`:

```json
  "targets": [
    { "id": "aarch64-apple-darwin", "min_os": "13.0" },
    { "id": "x86_64-unknown-linux-gnu", "min_os": "5.15" }
  ],
```

On Linux the condition is false and the function ends without a value. The
diagnostic names the target:

```text
diag	code="FLOW.0001"	targets=["x86_64-unknown-linux-gnu"]	at="ring/src/ring.pert:115:1"	span=["ring/src/ring.pert",2472,2473]	msg="non-unit function has a path without a return"	id=["occ:sha256:a3761d87ef98d23fba570d34a97d4a4394a15ac390261d677945f1e933cf1d2f"]
```

(Stage 0 checks the Linux target and does not build it.)

### A slice is not a place

A slice or a view is read through, not assigned to. Checked: this function
is appended to the end of `examples/ring/src/ring.pert` in a copy of the
example (it starts at line 111):

```pert
fn reset(r: write Ring, zeros: read Slice<u32>) {
    r.items[..] = zeros;
}
```

`pert check` ends with `violated`, and its only diagnostic is:

```text
diag	code="TYPE.0028"	targets=["aarch64-apple-darwin"]	at="ring/src/ring.pert:112:5"	span=["ring/src/ring.pert",2433,2444]	msg="cannot assign to a place of slice type Slice<u32>"	id=["occ:sha256:8e8195c968c21e0790388f287fa641b54c4733865c3fed8e7e9cf6ba86b2ddca"]
```

To write all the elements, call `fill(write r.items[..], 0)` and drop the
`zeros` parameter; then `pert check` ends with `satisfied`. Assigning to one
element, `r.items[i] = v`, is unchanged.

### A write parameter cannot hold a view

A `write` parameter lends the caller's storage, and no rule yet says how
long a view stored into that storage lives. So the type of a `write`
parameter cannot be a view, or contain one in an array, a slice, a struct
field or a variant payload (spec O39). Checked: this function is appended
to the end of `examples/ring/src/ring.pert` in a copy of the example (it
starts at line 111):

```pert
fn keep(out: write [View<Bytes>; 1], v: View<Bytes>) {
    out[0] = v;
}
```

`pert check` ends with `violated`, and its only diagnostic is:

```text
diag	code="TYPE.0029"	targets=["aarch64-apple-darwin"]	at="ring/src/ring.pert:111:20"	span=["ring/src/ring.pert",2398,2414]	msg="a write parameter cannot have a view-bearing type"	id=["occ:sha256:6096e44ba893ae04a3f68ec2e318d6715301445f7fe4acb20d283168068b6f8a"]
```

The diagnostic is at the parameter's type. The same parameter declared
`read` instead of `write` is accepted: `pert check` ends with `satisfied`.

## 4. Ownership and loans

Two rules do most of the work. A value that owns something (a `Buffer`, for
one) has one owner, and handing it on is written `move(x)`. A live view or
a `read` borrow of a place forbids writing to that place until the last use
of the view.

### A loan, and the diagnostic for breaking it

Checked: this function is appended to the end of
`examples/ring/src/ring.pert` in a copy of the example (it starts at line
111). It takes a view of the ring's storage, pushes onto the ring, then uses
the view:

```pert
fn first_after_push(r: write Ring) -> u32 {
    let old = r.items[..];
    _ = push(write r, 1);
    return old[0];
}
```

`pert check` ends with the outcome `violated` and exit status 1. This is its
diagnostic record, verbatim:

```text
diag	code="LOAN.0001"	targets=["aarch64-apple-darwin"]	at="ring/src/ring.pert:113:14"	span=["ring/src/ring.pert",2463,2470]	msg="exclusive access overlaps a live view of r"	related=[["surviving_use",["ring/src/ring.pert",2487,2490]]]	id=["occ:sha256:05ba8e61fd7a4d5b214bf13b51946ce0a3b8e50ce63488dec5f4bf6244358afc"]
```

Read it field by field:

- `code`: `LOAN.0001`, defined in
  [spec chapter 17](../spec/17-diagnostic-registry.md). `pert explain
  LOAN.0001` prints the registry entry: its meaning and the provisions
  behind it.
- `at` and `span`: line 113, column 14 is `write r` in the call to `push`,
  the exclusive access. `span` gives the same place as byte offsets.
- `related`: the `surviving_use`, the span of `old` in `old[0]`: the use
  that keeps the view alive across the write.
- `id`: the identity of this occurrence. `pert explain` accepts it and
  prints the occurrence.

The fix is to end the view before the write: read what is needed from `old`
first, or push first and take the view afterwards.

### A move, and what it costs

Example, `examples/buffer/src/text.pert`. A `Buffer` owns its bytes and is
released at the end of its scope, on every path, with no call to free it:

```pert
fn combined_checksum(a: read Allocator, x: read Bytes, y: read Bytes) -> Result<u32, AllocError> {
    let first = upper_copy(a, x)?;
    let second = upper_copy(a, y)?;
    return Ok(checksum(first) ^ checksum(second));
}
```

If the second `upper_copy` fails and `?` returns early, `first` is still
released. The compiler derived those release sites, and a query lists them
(section 9). Allocation needs authority: `upper_copy` calls `alloc_bytes`
only because it holds `a: read Allocator`.

An owner that handed its value on may not use it afterwards. Checked: this
function is appended to the end of `examples/buffer/src/text.pert` in a copy
of the example (it starts at line 124):

```pert
fn use_after_move(a: read Allocator) -> Result<u32, AllocError> {
    let b = alloc_bytes(a, 4, 7u8)?;
    drop(move(b));
    return Ok(checksum(b));
}
```

`pert check` ends with `violated`, and its only diagnostic is:

```text
diag	code="OWN.0002"	targets=["aarch64-apple-darwin"]	at="buffer/src/text.pert:127:24"	span=["buffer/src/text.pert",3536,3537]	msg="b was moved and has not been reinitialized"	id=["occ:sha256:d9d54dbaeee5372c4ebefa0ad5162b4a4f2731b57bf7536c7981eb513378b995"]
```

### A loop over a temporary

A `for` loop can run over the array that a call returns, also when the
elements own something. Checked: this block is appended to the end of
`examples/buffer/src/text.pert` in a copy of the example (it starts at line
124):

```pert
fn make(a: read Allocator, byte: u8) -> Buffer {
    return match alloc_bytes(a, 1, byte) { Ok(b) => move(b), Err(_) => unreachable() };
}

fn two(a: read Allocator) -> [Buffer; 2] {
    return [make(a, 65), make(a, 66)];
}

fn total(a: read Allocator) -> u32 {
    var sum: u32 = 0;
    for b in two(a) {
        sum += checksum(b);
    }
    return sum;
}

@test
fn the_loop_sums_both_buffers(a: read Allocator) {
    assert_eq(total(a), 131u32);
}
```

`pert check` ends with `satisfied` and `pert test` with `passed`; the new
test is `buffer::text::the_loop_sums_both_buffers`. The array that `two`
returns belongs to the loop, and the compiler releases it once, when the
loop ends, however the loop is left (`break`, `return` and `?` included). The
query from section 9 lists that release:

```sh
pert query releases buffer::text::total | grep ^row | cut -f4,6
```

```text
span=["buffer/src/text.pert",3729,3730]	data={"implicit":true,"type":"[Buffer; 2]"}
span=["buffer/src/text.pert",3616,3748]	data={"evidence_class":"static_estimate","implicit_release_sites":1}
```

The first row is the closing brace of the `for`, the one release site, of a
`[Buffer; 2]`.

The loop may also run over a field of such a temporary. Checked: this block
replaces the one above at the end of `examples/buffer/src/text.pert` (it
starts at line 124):

```pert
fn make(a: read Allocator, byte: u8) -> Buffer {
    return match alloc_bytes(a, 1, byte) { Ok(b) => move(b), Err(_) => unreachable() };
}

struct Pair {
    items: [Buffer; 2],
}

fn pair(a: read Allocator) -> Pair {
    return Pair(items: [make(a, 65), make(a, 66)]);
}

fn total(a: read Allocator) -> u32 {
    var sum: u32 = 0;
    for b in pair(a).items {
        sum += checksum(b);
    }
    return sum;
}

@test
fn the_loop_sums_both_buffers(a: read Allocator) {
    assert_eq(total(a), 131u32);
}
```

`pert check` ends with `satisfied` and `pert test` with `passed`. The
whole `Pair` that `pair` returns is the temporary: the compiler releases it
once, at the end of the loop, and the same query lists one release site, of
a `Pair`:

```text
span=["buffer/src/text.pert",3784,3785]	data={"implicit":true,"type":"Pair"}
span=["buffer/src/text.pert",3664,3803]	data={"evidence_class":"static_estimate","implicit_release_sites":1}
```

## 5. Result and `?`

Errors are values. A function that can fail returns `Result<T, E>`, and `?`
returns the error to the caller at once. Example,
`examples/decoder/src/frame.pert`:

```pert
fn payload_len(src: read Bytes, limit: u32) -> Result<u32, FrameError> {
    let h = read_header(src)?;
    let n = check_header(h, limit)?;
    return Ok(n);
}
```

Arithmetic that can overflow and slicing that can run out of input also
return values (`checked_add`, `checked_slice`, `load_be`), so a short input
is `Err(FrameError::Truncated)` and not a trap.

A `Result` cannot be dropped unseen. Checked: this function is appended to
the end of `examples/decoder/src/frame.pert` in a copy of the example (it
starts at line 147):

```pert
fn forgets(src: read Bytes) {
    let r = payload_len(src, 16);
}
```

`pert check` reports, among other things:

```text
diag	code="RESULT.0001"	targets=["aarch64-apple-darwin"]	at="decoder/src/frame.pert:149:1"	span=["decoder/src/frame.pert",3388,3389]	msg="cleanup would abandon a pending Result"	id=["occ:sha256:a8dfc4f36344dd947d4910783a62a11147a40a78a68b450b4077851459eecac2"]
```

(The same run also reports `NAME.0009`, a `report` that `r` is unused. Match
the result, or discard it on purpose with `_ = ...;`, as `examples/ring`
does with the `bool` that `push` returns.)

### A Result from another thread

`thread::join` returns the worker's result. When that result is a `Result`,
the obligation to look at it travels with the value: it can be bound, passed
on, returned, or matched later, and a path that drops it is `RESULT.0001`.
Checked: this block is appended to the end of `examples/threads/src/split.pert`
in a copy of the example (it starts at line 70):

```pert
fn small_sum(s: read Slice<u32>) -> Result<u32, bool> {
    let total = sum(s);
    if total > 100 {
        return Err(false);
    }
    return Ok(total);
}

@test
fn a_joined_result_is_matched_later(threads: read Threads) {
    let a: [u32; 3] = [4, 5, 6];
    thread::spawn(threads, small_sum(a[..])) as task {
        let r = thread::join(move(task));
        assert_eq(match move(r) { Ok(n) => n, Err(_) => 0u32 }, 15u32);
    } else (_) {
        assert(false);
    }
}
```

`pert check` ends with `satisfied` and `pert test` with `passed`, and the
test list now includes `threads::split::a_joined_result_is_matched_later`.

## 6. Trusted code and the C boundary

Safe code cannot touch raw pointers or call C. A function that has to is
marked `@trusted("...")`, and the text states what the author promises
(spec A11). Example, `examples/callback/src/entry.pert`:

```pert
// C: uint32_t pert_clamp_add(uint32_t a, uint32_t b, uint32_t ceiling)
@export("pert_clamp_add")
fn clamp_add_c(a: u32, b: u32, ceiling: u32) -> u32 {
    return clamp_add(a, b, ceiling);
}

// C: uint32_t pert_fold(uint32_t (*cb)(uint32_t), uint32_t start,
//                       uint32_t rounds)
// A C callback pointer is a type of its own, not a language function
// value, so this loop repeats `fold` over `cb`.
@trusted("cb is a C function of this type")
@export("pert_fold")
fn fold_c(cb: extern(C) fn(u32) -> u32, start: u32, rounds: u32) -> u32 {
    var acc = start;
    for _ in 0u32..rounds {
        acc = cb(acc);
    }
    return acc;
}
```

- `@export("name")` gives a function a C symbol in the static library that
  `pert build` writes.
- A C callback parameter has its own type, `extern(C) fn(u32) -> u32`, which
  is not a Pert function value; only a trusted function may call it.
- Everything not marked stays checked by the compiler. A query lists the
  trusted places so that review can start there (section 9).

To call the exports from C, as the example's README does (arm64 macOS with
the Xcode command line tools):

```sh
cp -R examples/callback "$work/callback"
cd "$work/callback"
pert plan --write-lock
pert build
xcrun clang -target arm64-apple-macosx13.0 \
  harness.c \
  build/aarch64-apple-darwin/debug/libcallback.a -o harness
./harness; echo "exit $?"
```

The last line prints `exit 0` when every call returned the expected value.

## 7. Project rules

A project writes its own rules, and a violation fails `pert check` like a
type error does. Example, `examples/policy/rules/shop.rules`:

```text
schema 1.0;

select domain = Module where under(shop::domain);
select domain_api = Decl where kind == fn and visibility == pub
                             and under(shop::domain);

rule layers every domain must not exists(imports, under(to, shop::store))
    because "The domain stays independent of storage";

rule pure every domain_api must exists(contract,
        declared and status in {verified, trust_dependent})
    because "Domain functions must declare a verified @noalloc contract";
```

Two rules: no module under `shop::domain` imports anything under
`shop::store`, and every public function under `shop::domain` declares a
verified `@noalloc` contract. The plan lists the rule file and, for each
rule, a package that must satisfy it and a package that must break it, with
the marker that expects the violation (`fixtures` in
`examples/policy/build.plan.json`); `pert check` lists one `item` record per
fixture.

To see a rule fail, copy the example, add `import shop::store::orders;` to
`src/domain/pricing.pert` (checked: after the leading comment, before
`pub const MAX_QUANTITY`), write the lock and run `pert check`. The outcome
is `violated`. The rule records show which rule broke:

```text
rule	rule="shop::layers"	target="aarch64-apple-darwin"	outcome="violated"	subjects=1	uncertain=0	violations=1	exempted=0
rule	rule="shop::pure"	target="aarch64-apple-darwin"	outcome="satisfied"	subjects=1	uncertain=0	violations=0	exempted=0
```

and the diagnostic names the rule, the witness and the `because` text:

```text
diag	code="RULE.0001"	targets=["aarch64-apple-darwin"]	at="shop/src/domain/pricing.pert:5:1"	span=["shop/src/domain/pricing.pert",186,213]	msg="The project rule is violated."	rule="shop::layers"	fact=["imports","shop::domain::pricing","shop::store::orders"]	subject="shop::domain::pricing"	witness="import shop::domain::pricing -> shop::store::orders"	rule_span=["shop/rules/shop.rules",182,310]	because="The domain stays independent of storage"	exempt="no"	id=["occ:sha256:a4a4ead6ca3daccdf930de23009fc9ce774ffb91cb0184c7d4575cbc204a7038"]
```

The same run also reports `NAME.0007` (an import cycle, because `store`
imports `domain` in turn) and `NAME.0008` (the new import is unused). An agent
that reads the `RULE.0001` record gets the reason, in the project's own
words, with no hook or test needed to say it.

## 8. Tests

A function marked `@test` is a test. `pert test` builds the package and
runs the tests natively on arm64 macOS; `assert` and `assert_eq` are
built in. Example, `examples/decoder/src/frame.pert`:

```pert
@test
fn limit_is_enforced() {
    let a: [u8; 5] = [0, 0, 1, 0, 1];
    match decode(a[..], 16) {
        Ok(_) => {
            assert(false);
        },
        Err(e) => {
            assert_eq(e, FrameError::TooLarge);
        }
    }
}
```

A test that needs authority asks for it as a parameter, the way
`examples/buffer` takes `a: read Allocator` and `examples/threads` takes
`threads: read Threads`. In the decoder copy from section 1, without the
lines appended in section 5:

```sh
pert test | head -1
pert test | grep ^item | cut -f2,6
```

```text
result 1.1 test passed
id="decoder::frame::decodes_payload"	outcome="pass"
id="decoder::frame::limit_is_enforced"	outcome="pass"
id="decoder::frame::short_header_is_truncated"	outcome="pass"
id="decoder::frame::short_payload_is_truncated"	outcome="pass"
id="decoder::frame::the_limit_is_inclusive"	outcome="pass"
id="decoder::frame::unknown_kind_is_rejected"	outcome="pass"
```

Pass an ID to run one test, as in `pert test decoder::frame::limit_is_enforced`.
All eight examples are also run by `go test ./...` (`TestExamples`), so they
cannot drift from the compiler.

## 9. Asking the compiler: `pert query`

`pert query KIND SELECTOR` answers a question about the package from the
compiler's own facts, in the same record format. Stage 0 answers fourteen of
the seventeen kinds with row evidence (README, "Commands"; `std` only when the
toolchain carries its catalog); the selector is a declaration or module ID,
or a position.

Which cleanups did the compiler put in `combined_checksum`? In an
unmodified copy of `examples/buffer`:

```sh
pert query releases buffer::text::combined_checksum | grep ^row | cut -f4,6
```

```text
span=["buffer/src/text.pert",1179,1196]	data={"binding":"first","implicit":true,"type":"Buffer"}
span=["buffer/src/text.pert",1202,1248]	data={"binding":"second","implicit":true,"type":"Buffer"}
span=["buffer/src/text.pert",1202,1248]	data={"binding":"first","implicit":true,"type":"Buffer"}
span=["buffer/src/text.pert",1028,1250]	data={"evidence_class":"static_estimate","implicit_release_sites":3}
```

Three implicit release sites: `first` at the `?` of the second
`upper_copy`, which is the early return, and `second` and `first` at the
final `return`. Does `decode` really not allocate? In the decoder copy:

```sh
pert query noalloc-witness decoder::frame::decode | grep ^row | cut -f6
```

```text
data={"assumptions":[],"declared":true,"status":"verified","witness":[]}
```

Where is the trusted code? In the callback copy:

```sh
pert query trusted-sites callback::entry | grep ^row | cut -f3,6
```

```text
id="callback::entry::fold_c trusted_fn"	data={"assumptions":"[null,null,null]","kind":"trusted_fn","obligations":[{"attribute":"trusted","provisions":["A11"],"text":"cb is a C function of this type"}],"owner":"callback::entry::fold_c"}
id="callback::entry::fold_c foreign_call #0"	data={"assumptions":"[null,null,null]","callee":"","kind":"foreign_call","obligations":[],"owner":"callback::entry::fold_c"}
id="callback::entry"	data={"unique_sites":2,"unknown_foreign_bodies":1}
```

One trusted function and one foreign call inside it; the promise written in
`@trusted(...)` is listed beside the site. [`docs/site-identity.md`](site-identity.md)
describes these rows. The other kinds with rows are `symbol-at`, `definition`,
`callers`, `callee-at`, `facts` and `parameter-authority`, the four kinds
described below, and `test-ids`, which takes no selector and lists the IDs
`pert test` accepts. In the decoder copy:

```sh
pert query test-ids | grep ^row | cut -f3
```

```text
id="decoder::frame::decodes_payload"
id="decoder::frame::limit_is_enforced"
id="decoder::frame::short_header_is_truncated"
id="decoder::frame::short_payload_is_truncated"
id="decoder::frame::the_limit_is_inclusive"
id="decoder::frame::unknown_kind_is_rejected"
```

Three kinds lack row evidence in stage 0. Two kinds, `references` and
`view-loans`, return incomplete collections for a declaration that exists
and `absent` for an unknown ID:

```sh
pert query references decoder::frame::decode | grep -E '^(result|row|end)'
pert query references decoder::frame::nope | grep -E '^(result|row|end)'
```

```text
result 1.1 query answered
end	complete=false	errors=0	reports=0	omitted=0
result 1.1 query absent
end	complete=false	errors=0	reports=0	omitted=0
```

`type-at` reads the checked type at a position, given as a path, the
digest of that file and a byte offset. Offset 1318 of `src/frame.pert`
lies inside the name `payload_len` in `let n = payload_len(src, limit)?;`.
In the decoder copy:

```sh
digest=sha256:$(shasum -a 256 src/frame.pert | cut -d' ' -f1)
pert query type-at --path decoder/src/frame.pert --digest "$digest" --offset 1318 | grep ^row | cut -f3,6
```

```text
id="decoder::frame::payload_len"	data={"type":"fn(read Bytes, u32) -> Result<u32, FrameError>"}
```

`ir` takes a function ID and shows its typed IR before optimization. The
row carries the whole function as JSON; the operations of the first blocks
of `decode` are:

```sh
pert query ir decoder::frame::decode | grep ^row | cut -f6 | grep -oE '"op":"[a-z_]+"' | head -6
```

```text
"op":"call"
"op":"variant_tag"
"op":"switch"
"op":"variant_payload"
"op":"const"
"op":"intrinsic"
```

`asm` takes a function ID too. It builds a private object for the selected
configuration and disassembles the function from it, on arm64 macOS; the
instructions are in the row, and the row names the stage and the symbol:

```sh
pert query asm decoder::frame::decode | grep ^row | cut -f6 | grep -oE '"(stage|symbol|address_space)":"[^"]*"'
```

```text
"address_space":"object_text"
"stage":"object_disassembly"
"symbol":"_decoder::frame::decode"
```

`std` looks up a qualified name in the pinned standard-library catalog of
the toolchain. The milestone toolchain has none, so the answer is
`unavailable`:

```sh
pert query std decoder::frame::decode | head -1
```

```text
result 1.1 query unavailable
```

`trap-witness` takes the exact declaration ID of an ordinary function
definition, such as `decoder::frame::decode`. Stage 0 returns an unavailable
singleton with reason `not_observable` for a checked function while trap
analysis is pending. An ID with no matching function definition returns
`absent`.

The kinds are defined in [spec chapter 15](../spec/15-diagnostics-and-queries.md).

## 10. Running and measuring: `pert run` and `pert bench`

`examples/wordcount` declares an executable product and a benchmark. Its
plan names the entry module and the benchmark, with its fixture, digest and
expected checksum, as copied from `examples/wordcount/build.plan.json`:

```json
  "products": [
    { "kind": "executable", "name": "wordcount", "entry": "wordcount::count" }
  ],
  "benchmarks": [
    {
      "id": "words",
      "function": "wordcount::count::bench_words",
      "fixture": "fixture.txt",
      "fixture_digest": "sha256:37fd292db97c3d86f9bdac78c79cca3350f71af6c134846a519e5fbb4ef6314f",
      "checksum": "1800",
      "unit": "byte",
      "units": 8800,
      "warmup": 10,
      "samples": 15,
      "batch": 200,
      "margin": 0.1
    }
  ],
```

Copy it and its second implementation, `alt`, which has a plan of its own:

```sh
cp -R examples/wordcount "$work/wordcount"
cd "$work/wordcount"
pert plan --write-lock
(cd alt && pert plan --write-lock)
```

`pert run` links the executable for the host and starts it. The record
carries the exit value and, for each output stream, a digest and a byte
count; `main` prints `4` and a newline, two bytes, and the digest is that
of `4\n`:

```sh
pert run | grep -E '^(result|run)' | cut -f1-4,8
printf '4\n' | shasum -a 256
```

```text
result 1.1 run exited_zero
run	attempted=true	launched=true	exit=0	stdout={"digest":"sha256:7de1555df0c2700329e815b93b32c571c3ea54dc967b89e81ab73b9972b72d1d","bytes":2}
7de1555df0c2700329e815b93b32c571c3ea54dc967b89e81ab73b9972b72d1d  -
```

Arguments for the child go after `--`: `pert run -- a b`. Stage 0 has no
operation on the `Args` grant, so this example does not read them.

`pert bench` runs the declared benchmarks under the protocol of the plan:
10 unmeasured calls, then 15 timed batches of 200 calls, each returning a
checksum that the tool checks against `1800`. The record also lists the
raw samples, which are left out here:

```sh
pert bench | head -1
pert bench | grep ^bench | cut -f2,5-9,11
```

```text
result 1.1 bench measured
id="words"	unit="byte"	units=8800	batch=200	warmup=10	checksum="1800"	stats={"min":2572000,"median":2972000,"max":3697000}
```

The times are nanoseconds per batch of one run on an Apple M4 in the debug
configuration; another machine or another run gives other numbers. With
`--against`, the tool measures a second package in the same pairs and
compares the two under the plan's margin (0.1). Package `alt` counts the
same words with an index loop:

```sh
pert bench --against alt | head -1
pert bench --against alt | grep ^bench | cut -f13 | grep -oE '"(ratio|resamples|margin|verdict)":[^,}]*'
```

```text
result 1.1 bench compared
"ratio":0.7234848484848485
"resamples":1000
"margin":0.1
"verdict":"b_loses"
```

The ratio is the median of the paired times of the current package (A)
over those of `alt` (B); here `alt` took about 1.4 times as long. The verdict `b_loses` says that the 95% bootstrap interval of the
ratio lies wholly below `1/(1+0.1)`; an interval that touches the band gives
`inconclusive`. The verdict depends on the machine: reproduce it with the
commands above and `--seed N` (default 1) for the order of each pair.

## Where to go next

- [`examples/`](../examples/README.md): the eight packages. This tour used
  `decoder`, `ring`, `buffer`, `callback`, `policy` and `wordcount`;
  `threads` (scoped threads over two halves of one array, with
  `split_write`) and `chars` (a scanner over `char`) are the two it did
  not.
- [`docs/stage0.md`](stage0.md): a longer walkthrough of the stage-0
  toolchain.
- [`README.md`](../README.md): the commands, what stage 0 supports and what
  it does not.
- [`spec/`](../spec/README.md): the draft rules, with the provision
  identifiers (`O13`, `A11`, ...) that diagnostics cite.
