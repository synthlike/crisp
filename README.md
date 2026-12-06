# crisp

Crisp is a toolkit for building and testing Chialisp puzzles. Compile a puzzle,
check the conditions it emits, and spend coins against it in a local Chia
simulator. Tests are written in Crisp, a small Lisp that uses the same data
as CLVM, so puzzle outputs and solutions can go straight into assertions.

## Quick start

Install Crisp with Go 1.27 or newer.

```sh
go install github.com/synthlike/crisp/cmd/crisp@v0.2.0
```

Make sure your Go binary directory is on your `PATH`. It defaults to
`$(go env GOPATH)/bin` when `GOBIN` is unset.

```sh
crisp new counter
cd counter
crisp build
crisp test
```

The starter project puts a counter puzzle in `puzzles/counter.clsp` and
its tests in `test/counter.crisp`. The tests check the puzzle's output,
spend a coin in the simulator, and verify that the simulator rejects a
spend that claims the wrong amount.

```text
Ran 3 tests for test/counter.crisp
[PASS] a spend recreates the counter with the next count (cost: 19849)
[PASS] the coin moves to the next count on chain (cost: 7879846)
[PASS] a spend that lies about the amount is rejected (cost: 0)
Suite result: ok. 3 passed; 0 failed; finished in 40.5ms

Ran 1 test suite in 40.5ms: 3 tests passed, 0 failed (3 total tests)
```

## Commands

| Command | Use it to |
| --- | --- |
| `crisp new <dir>` | Create a starter project. Pass `-no-git` to skip Git initialization. |
| `crisp build [path...]` | Compile Chialisp puzzles and write their bytecode and tree hashes to `out/`. |
| `crisp test [path...]` | Run Crisp tests. Use `-match` to filter by name or `-v` to see logs from passing tests. |
| `crisp add -from <source> <puzzle...>` | Copy puzzles and their includes from a local folder or Git repository. [Vendoring guide](#chias-puzzles) |
| `crisp mutate [puzzle...]` | Find small puzzle changes that your tests let through. [Mutation testing](#mutation-testing) |
| `crisp snapshot` | Record test costs in `.crisp-snapshot` or check them in CI with `-check`. [Cost snapshots](#cost-snapshots) |
| `crisp fmt [path...]` | Indent Crisp files, or use `-check` to flag files that need formatting. |
| `crisp eval <code>` | Evaluate a Crisp expression from the command line. |

Run `crisp help` for the command list and `crisp test -h` for test flags.
A failed build or test, or a surviving mutant, gives a nonzero exit status.

## What's new in v0.2.0

- Run tests continuously with `crisp test -w`. Crisp reruns the suite when
  you edit a puzzle, include, test file, or `crisp.toml`. Press Ctrl-C to stop.
- Use [property tests](#property-tests) to generate inputs and shrink
  failures to simpler examples. The runner prints a command to reproduce
  the failure with the same seed.
- Run `crisp snapshot` to save a cost baseline, then `crisp snapshot -check`
  to catch regressions. Use `measure` to track the cost of a single
  operation, such as a spend inside a larger test.
- Run `crisp fmt` to normalize indentation, or `crisp fmt -check` in CI.
- Mutation testing also tries bypassing single-argument helper calls,
  reversing branches, and dropping items from constructed lists.

## Project layout

Run `crisp build` and `crisp test` from anywhere under the directory that
contains `crisp.toml`. Puzzle paths are relative to that directory.

| Path | What goes there |
| --- | --- |
| `puzzles/` | Chialisp source files (`.clsp`). |
| `include/` | Shared Chialisp includes. Crisp also looks beside the puzzle. |
| `test/` | Crisp test files (`.crisp`). |
| `out/` | Compiled puzzles, such as `out/puzzles/counter.clsp.hex`, and their tree hashes in `out/hashes.json`. |

A full build removes stale outputs when source files disappear. If a
puzzle fails to compile, Crisp removes its old output. The starter
project ignores `out/` in Git.

## Chia's puzzles

Puzzles such as the singleton top layer and CATs need to compile to
the same program Chia deploys so their tree hashes match. `crisp add`
can copy them from a local checkout or a Git URL.

```sh
crisp add -from ~/src/chia_puzzles settlement_payments cat_v2
crisp add -from https://github.com/Chia-Network/chia_puzzles@1afa173 settlement_payments cat_v2
```

A URL is cloned once into crisp's cache (`crisp/sources` in the user's
cache directory) and fetched again only when needed: a commit already
in the clone needs no network. `@` names a commit, tag or branch; with
none, crisp takes the default branch's head and records which commit
that was.

```
Adding from /Users/you/src/chia_puzzles at 1afa173e38de
  puzzles/chia/settlement_payments.clsp  copied; matches puzzles/settlement_payments.clsp.hex
  puzzles/chia/cat_v2.clsp               copied; matches puzzles/cat_puzzles/cat_v2.clsp.hex
  include/condition_codes.clib           already here
  include/utility_macros.clib            already here
  include/curry-and-treehash.clib        copied
  include/cat_truths.clib                copied
Recorded in crisp.toml, checked by test/vendored.crisp
```

- A puzzle is named by its file name, found anywhere in the source, or
  by its path there when the name is in more than one place. It goes in
  `puzzles/chia/`, or the directory `-dir` gives.
- The include files it needs are found from its `include`s, and theirs:
  beside the file that includes them, or anywhere in the source if the
  name is there once. They go in `include/`.
- Each puzzle is compiled in the source and compared with the program
  beside it (`name.clsp.hex`, as chia_puzzles keeps them). A puzzle that
  compiles differently is refused. A source without compiled programs is
  recorded with the hash its puzzles compile to.
- Nothing changes unless every puzzle is found and checks, and no file
  in the project would be replaced by a different one.

The files, where they came from, the commit if the source is a git
repository, and each puzzle's tree hash go in `crisp.toml`, in a
`[[vendor]]` section that `crisp add` rewrites; the rest of the file is
left as it was. `test/vendored.crisp` is generated from it, a test per
puzzle that it still compiles to that hash, so a copy that drifts or a
compiler that changes fails a test.

## Write a test

The first test below checks the conditions returned by the puzzle. The
second mints a coin and checks the simulator's rejection of an invalid
spend. Save your own tests under `test/` and run `crisp test`.

```lisp
(def counter-mod (compile-file "puzzles/counter.clsp"))

(def (counter count)
  (curry counter-mod (tree-hash counter-mod) count))

(test "a spend recreates the counter with the next count"
  (assert-eq (run (counter 1) '(100))
             (ok `((,ASSERT_MY_AMOUNT 100)
                   (,CREATE_COIN ,(tree-hash (counter 2)) 100)))))

(test "a spend that lies about the amount is rejected"
  (let ((s (sim/new))
        (coin (sim/mint s (tree-hash (counter 0)) 1000)))
    (assert-err (sim/push s (list (coin/spend coin (counter 0) '(999))))
                (:mempool "ASSERT_MY_AMOUNT_FAILED"))))
```

The reported cost includes direct CLVM execution and the full cost of
bundles the simulator accepts, including bytes and conditions.

A test passes if its body finishes without a fault, and its value is
neither `#f` nor an `(err ...)`. Each file runs in its own interpreter,
and its tests run in order.

Test files share helpers with `use`, which loads a file's definitions
from its path in the project:

```lisp
; test/helpers/counter.crisp
(def counter-mod (compile-file "puzzles/counter.clsp"))
(def (counter count) (curry counter-mod (tree-hash counter-mod) count))

; test/counter.crisp
(use "test/helpers/counter.crisp")
(test "..." ...)
```

A file is loaded once however many files use it, and a file that's used
can't hold tests. Helpers can live in `test/`: `crisp test` loads every
file there, but reports only those with tests.

## Property tests

A test checks the inputs it was written with. A **property test** states
a rule for every input in a range, and crisp looks for one that breaks
it: it runs the body 100 times, each time with new values that
**generators** draw.

```lisp
(test-property "a claim needs the secret, whatever is guessed"
    ((guess (gen/one-of SECRET () (gen/bytes 32) (gen/bytes 0 40)))
     (amount (gen/int 1 1xch)))
  (let ((pays `((,CREATE_COIN ,(wallet-ph bob) ,amount))))
    (cond ((= guess SECRET)
           (assert (ok? (run puzzle (list guess pays)))))
          ; no secret at all isn't a guess: it's the sender's refund
          ((nil? guess)
           (assert-eq (run puzzle (list guess pays))
                      (ok `((,ASSERT_SECONDS_ABSOLUTE ,TIMEOUT)
                            (,AGG_SIG_ME ,(bls/public-key alice) ,(tree-hash pays))
                            ,@pays))))
          (else
           (assert-err (run puzzle (list guess pays)) (:raise _))))))
```

Each binding is a pattern, as `let` takes, and a generator. A passing
property test reports its runs and their mean and median cost:

```
[PASS] a claim needs the secret, whatever is guessed (runs: 100, μ: 10132, ~: 15499)
```

The `nil?` arm wasn't in the first version, which said every guess
but the secret is refused. Its 88th run drew `()`, which shrank to
`guess = (), amount = 1`: the solution of a refund.

When a run fails, crisp **shrinks** its inputs: it tries simpler values,
one binding at a time, and keeps each that still fails, until none
does. It reports the inputs it ends with, runs the test once more with
them to show what it prints, and gives the command that reruns it:

```
[FAIL] small amounts
    falsified after 1 run, shrunk in 34 steps:
        amount = 1000
    test/fee.crisp:2:3: assertion failed: (< amount 1000)
  Rerun it: crisp test -seed 42 -match '^small amounts$' test/fee.crisp
```

What it shrinks to is the simplest case it finds, not always the
simplest there is: it changes one value at a time, so `(a b) = (61 89)`
can fail `(< (+ a b) 150)` with no single step that keeps it failing.

| Generator | Draws | Shrinks toward |
| --- | --- | --- |
| `(gen/int lo hi)` | integers from `lo` to `hi`, more often `lo`, `hi` and 0, and the neighbours of each, where off-by-one mistakes are | 0, or the end nearer 0 |
| `(gen/bytes n)`, `(gen/bytes min max)` | atoms of `n` bytes, or `min` to `max`, now and then all `0x00` or `0xff` | fewer bytes, all zero |
| `(gen/list g [min max])` | lists of what `g` draws, 0 to 10 long by default | fewer items, then simpler ones |
| `(gen/one-of x...)` | one of the values, or a draw from the generators among them | the first |
| `(gen/map f g)` | what `g` draws, given to `f` | as `g` does |
| `(gen/key)` | secret keys, as `bls/secret-key` makes them from the numbers 0 to 2³²-1 | the key of seed 0 |

A sequence of actions is a list too, so one property can check a rule
across histories: draw a list of actions with `gen/list` and `gen/one-of`,
apply them in order, and check the rule after each. A failing history
shrinks to fewer actions first.

Each run of `crisp test` draws from a random seed, and each test from
that seed, its file and its name, so `-seed` reruns every property test
as it ran, and adding a test doesn't change what the others draw.
A test that is slow to run, as one that drives a simulator through a
history, can ask for fewer runs: `(test-property "name" :runs 20
(bindings...) body...)`. `-runs` sets how many times every property test
runs, overriding `:runs`, for a quick check or a long search. A passing
property test is
evidence, not proof: the inputs it didn't draw may still break the rule.

## Cost snapshots

A puzzle's cost is part of its fee, and a change that makes it cost
more should be noticed. `crisp snapshot` runs the tests and writes each
one's cost to `.crisp-snapshot`, a line per test, to commit with the
project:

```
test/counter.crisp:a spend recreates the counter with the next count (cost: 19849)
test/counter.crisp:the coin moves to the next count on chain (cost: 7879846)
test/fee.crisp:any count (runs: 100, μ: 19565, ~: 19567)
```

`crisp snapshot -check` runs them again and exits 1 if a cost changed,
listing what did:

```
$ crisp snapshot -check
...
Costs that changed against .crisp-snapshot:
  test/counter.crisp:a spend recreates the counter with the next count (cost: 19849 → 20625, +776, +3.910%)
  test/counter.crisp:the coin moves to the next count on chain (cost: 7879846 → 7976622, +96776, +1.228%)
  test/fee.crisp:any count (μ: 19565 → 20352, +787, +4.022%)
3 changed, 0 new, 0 gone
```

`-diff` shows the same without failing, and `-tolerance 2` ignores
changes of 2% or less. Plain `crisp snapshot` rewrites the file, and
lists what changed since the last one. With `-match` or paths, it runs
and updates those tests only. A failing test's cost says nothing, so
any failure means no snapshot.

Property tests run with seed 1 when snapshotted, so their costs are the
same each time, and are compared by their mean (`μ`). `-seed` and
`-runs` change that.

A simulator test's cost includes its setup: making a pool, launching a
singleton. To snapshot the part that matters, wrap it in `measure`:

```lisp
(test "alice buys tokens with XCH"
  (let (((s pool _ coin) (setup))
        ((spends next) (sell-xch pool coin alice-wallet 100_000_000)))
    (assert-eq (measure "trade" (sim/push s spends (list alice))) (ok "SUCCESS"))
    ...))
```

The snapshot then has a line for the test, and one for the trade alone,
keyed `test::label`:

```
test/swap.crisp:alice buys tokens with XCH (cost: 154382057)
test/swap.crisp:alice buys tokens with XCH::trade (cost: 83375241)
```

`(cost-of expr)` gives what `expr` cost, with its value, as `(cost
value)`, for a test that holds a puzzle to a budget:

```lisp
(match (cost-of (run puzzle solution))
  ((cost (ok _)) (assert (< cost 50_000))))
```

## Mutation testing

Passing tests prove little if they would also pass against a broken
puzzle. `crisp mutate` breaks the puzzles on purpose, one small change
(a **mutant**) at a time, runs the tests against each, and reports the
mutants no test fails. Each survivor is a guard whose removal nobody
would notice:

| Kind | The change |
| --- | --- |
| `condition` | a condition `(list OP ...)` becomes `(list 1)`, a `REMARK` |
| `guard` | a comparison `(> a b)`, `(>s a b)` or `(= a b)` becomes `1`, so it always passes, as does any other check of an `assert` |
| `boundary` | `(> a b)` becomes `(> (+ a 1) b)`, which is `a >= b` |
| `arithmetic` | `(+ a b)` becomes `(- a b)`, and `(- a b)` becomes `(+ a b)` |
| `raise` | `(x ...)` becomes `()`, so what was refused passes |
| `constant` | `(defconstant NAME n)` has `n+1` |
| `call` | a call `(f a)` of a function of one parameter, defined in the puzzle, becomes `a`, as if `f` did nothing: `(even n)` becomes `n` |
| `branch` | `(if c a b)` becomes `(if c b a)` |
| `drop` | `(c a rest)` becomes `rest`, so a list, such as the conditions, loses an item |

A puzzle that pays an amount less a fee of 10, refusing amounts not
above the fee, tested only on the happy path:

```
$ crisp mutate
Mutating 1 puzzle: 7 mutants, each tested against 1 test

[KILLED]     puzzles/fee.clsp:3:20  constant  10 → 11
[KILLED]     puzzles/fee.clsp:4:3  branch  (if (> amount FEE) (list (list CREATE_COIN 0xcafe (- amount… → (if (> amount FEE) (x) (list (list CREATE_COIN 0xcafe (- am…
[SURVIVED]   puzzles/fee.clsp:4:7  guard  (> amount FEE) → 1
[SURVIVED]   puzzles/fee.clsp:4:7  boundary  (> amount FEE) → (> (+ amount 1) FEE)
[KILLED]     puzzles/fee.clsp:5:13  condition  (list CREATE_COIN 0xcafe (- amount FEE)) → (list 1)
[KILLED]     puzzles/fee.clsp:5:38  arithmetic  (- amount FEE) → (+ amount FEE)
[SURVIVED]   puzzles/fee.clsp:6:7  raise  (x) → ()

Mutated 1 puzzle in 19ms: 7 mutants tested, 4 killed, 3 survived
```

No test tries an amount the puzzle should refuse. Two tests fix that:
one that 10 is refused, and one that 11 is taken. The second is what
catches the boundary: a refusal test needs an acceptance just inside
the line, or it can't tell `>` from `>=`. Then every mutant is killed.
A mutant's tests stop at the first that fails, so a plain run doesn't
say how many catch it. `-v` runs them all, and lists the tests that
caught each:

```
[KILLED]     puzzles/fee.clsp:4:7  boundary  (> amount FEE) → (> (+ amount 1) FEE)  (1 test)
    caught by test/fee.crisp: refuses an amount that only pays the fee
```

The tests must pass before anything is mutated. Mutants are tested in
parallel (`-j` sets how many at once) and reported in source order.
Each runs only the test files that compile its puzzle: those whose
`compile-file` calls, or those of the files they `use`, name it. A file
that compiles a path it builds, such as `(compile-file (str "puzzles/"
name))`, runs for every mutant.
A mutant that doesn't compile, or compiles to the same program (an
unused constant, say), isn't tested; `-v` lists those too.
Property tests draw from one seed, random unless `-seed` gives it, for
the tests' first run and every mutant, so a mutant isn't killed or
spared by what happened to be drawn for it; mutate prints the seed.

Some mutants can't be caught, because they behave just as the puzzle
does: an **equivalent mutant**. If `(> amount 0)` is followed by a
check that refuses a payout of 0, and an amount of 0 always pays 0,
then `>=` and `>` refuse the same spends. A comment marks it, so
`crisp mutate` can gate CI:

```lisp
(assert (> amount 0) ; mutate: skip boundary
        (> payout 0)
  ...)
```

`; mutate: skip` skips every mutant that starts on its line, and
`; mutate: skip boundary guard` only those kinds. A comment that ends
with a form skips only that form's mutants, so a line can't hide
another that a test can catch: `; mutate: skip boundary (> amount 0)`
on a line that also holds `(> payout 0)` leaves the second alone.

Mutating a large project takes a while. Name the puzzles you're working
on (`crisp mutate puzzles/fee.clsp`).

Puzzles `crisp add` copied in are left out unless named, and so is
`test/vendored.crisp`, even when they are: its hash checks fail for any
change to a vendored puzzle, so they would kill every mutant and say
nothing about the other tests. To mutate chia's NFT layers against your
tests, name them: `crisp mutate puzzles/chia/nft_state_layer.clsp`.

## The language

crisp has immutable
values, conditions that take only booleans, and failures as `(ok ...)` and
`(err ...)` values that must be handled. Its data is CLVM's.

### Values

| Value | Written | Notes |
| --- | --- | --- |
| atom | `42`, `-7`, `1_000`, `1.5xch`, `0xcafe`, `"text"`, `()` | bytes, as in CLVM. `1.5xch` is 1,500,000,000,000 mojos. An atom remembers how it was written, to print the same way, but atoms are equal when their bytes are: `0`, `""` and `()` are one atom, and `(= 1 0x01)` |
| pair, list | `'(1 2 . 3)`, `(list 1 2)`, `(cons 1 2)` | a list ends in `()`. `[ ]` read as `( )` |
| boolean | `#t`, `#f` | `if`, `cond`, `and`, `or`, `assert` and `filter` take only booleans: test an atom with `nil?` or `=` |
| keyword | `:raise` | stands for itself |
| result | `(ok v)`, `(err e)` | an outcome a test may expect |
| function | `(fn (x) ...)`, `(def (f x) ...)` | |

Atoms print as they were written: `0xcafe` as hex, `51` as a number.
Atoms out of CLVM, which carry no such hint, print as CLVM's tools print
them (text if printable, else a number if short), except that numbers of
up to 8 bytes, which hold any amount, print as numbers too, not only
those of up to 2. A failed `assert-eq` prints the actual value the way
the expected one is written, so an amount is a number on both sides.
`int` and `hex` choose how an atom prints. When a
value goes into CLVM, `#t` becomes `1`, `#f` becomes `()` and a keyword
the atom of its name; a function or a simulator can't.

`'x` quotes data, as Chialisp's `q` does: symbols become the atoms of
their names, so `'(CREATE_COIN)` is the text, not 51. A quasiquote builds
data around values: `` `((,CREATE_COIN ,ph ,amount) ,@more) ``.

### Forms

| Form | Meaning |
| --- | --- |
| `(def name value)`, `(def (name params...) body...)` | a global name or function, at the top level of a file |
| `(test "name" body...)` | a test, at the top level |
| `(test-property "name" [:runs n] ((pattern generator) ...) body...)` | a [property test](#property-tests), at the top level |
| `(use "path")` | the definitions of the file at path, from the project root, at the top level |
| `(fn (params...) body...)` | a function; `(fn (a . rest) ...)` takes the rest as a list, `(fn args ...)` all of them |
| `(let ((pattern value) ...) body...)` | names, bound in order |
| `(if c then else)`, `(cond (c body...) ... (else body...))` | |
| `(and c...)`, `(or c...)`, `(do body...)` | |
| `(match value (pattern body...) ...)` | the first arm whose pattern matches; no match is a fault |
| `(assert c [message])` | a fault naming the condition if it's `#f` |
| `(assert-eq actual expected)` | a fault showing both values if they differ |
| `(assert-err expr [pattern])` | a fault unless `expr` gives an `(err e)`, whose `e` matches `pattern` |
| `(cost-of expr)` | `expr`'s value and what it cost, as `(cost value)` |
| `(measure "label" expr)` | `expr`'s value; what it cost goes in the [snapshot](#cost-snapshots) as `test::label` |

A body evaluates its forms in order and gives the last one's value. An
`(err ...)` from any other form is a fault, so a failing push or run
isn't ignored by accident.

A function given the wrong thing is a fault that names the argument,
and the item of a list:

```
test/vault.crisp:3:1: sim/push: argument 2, spends, item 1: its coin: 0x18c6... is not a coin: (parent-id puzzle-hash amount)
```

Patterns, in `match`, `let`, parameters and `assert-err`:

| Pattern | Matches |
| --- | --- |
| `_` | anything |
| `name` | anything, bound to `name` |
| `42`, `"s"`, `0xab`, `#t`, `:key`, `()` | an equal value |
| `(p q)`, `(p q . rest)` | a list of two, or of at least two with the others bound to `rest` |
| `(ok p)`, `(err p)` | a result |
| `,expr` | a value equal to `expr`'s, such as `(,CREATE_COIN ph amount)` |
| `'datum` | the quoted data |

### Functions

The language, Chialisp and CLVM functions have bare names, as do the
condition opcodes; those for Chia's objects have their area as a prefix:
`coin/`, `bls/` (keys and signatures), `standard/` (the standard wallet
puzzle) and `sim/` (functions of a simulator, its first argument). The
atom functions have CLVM's operator names.

| Area | Functions |
| --- | --- |
| Numbers | `+ - * / mod` (floored, as CLVM's), `< > <= >=`, `=` (any values), `not` |
| Bytes | `>s` (compares atoms as bytes, as CLVM's does: `(>s 0x80 0x7f)` is `#t`, though `0x80` is the number -128) |
| Atoms | `concat`, `substr`, `strlen`, `sha256`, `int`, `hex` (print an atom as a number or as hex), `str` (text of values) |
| Lists | `list cons first rest nil? pair? atom? length nth append reverse map filter reduce`, `member?` (by `=`), `any` and `all` (with a function that gives `#t` or `#f`), `range` (`(range 3)` is `(0 1 2)`, `(range 2 5)` is `(2 3 4)`), `sort` (`(sort list less)`, stable: `(sort ids (fn (a b) (>s b a)))` sorts by bytes) |
| Results | `ok err ok? err? unwrap` |
| Output | `print` (shown under the test's logs), `fail` (a fault) |
| Chialisp | `compile` (source), `compile-file` (path from the project root), `assemble` (CLVM text) |
| CLVM | `run` (`(ok output)`, `(err (:raise value))` for `(x value)`, `(err (:clvm "message"))` for other failures, as the mempool runs puzzles; the test's cost counts what it spent, even when it fails), `cost`, `curry`, `uncurry` (`(program arguments)` of a curried program), `tree-hash`, `serialize`, `deserialize` |
| Conditions | each opcode by name: `CREATE_COIN`, `AGG_SIG_ME`, `ASSERT_MY_AMOUNT`, `SEND_MESSAGE`... |
| Coins | a coin is `(parent-id puzzle-hash amount)`; `coin/id`, `coin/spend` (a spend: `(coin puzzle solution)`) |
| Generators | `gen/int gen/bytes gen/list gen/one-of gen/map gen/key`, for [property tests](#property-tests) |
| BLS | `bls/secret-key` (a test key from a seed, which prints as `#<secret-key "alice">`), `bls/public-key`, `bls/sign`, `bls/aggregate` (signatures into one) |
| Standard wallet | `standard/puzzle` (the standard wallet puzzle of a public key), `standard/solution` (a solution that outputs the conditions given) |
| Simulator | `sim/new`, `sim/mint`, `sim/push`, `sim/sign`, `sim/push-signed`, `sim/farm` (optionally after some seconds), `sim/coins` (unspent, by puzzle hash), `sim/spent?`, `sim/puzzle-and-solution` (a coin's spend, read back from a block, or `()`), `sim/height`, `sim/time` |

`(sim/push s spends [keys])` signs what the spends' `AGG_SIG_*`
conditions require with the keys and their synthetic keys, then gives
`(ok "SUCCESS")`, `(err (:pending "CODE"))` for a bundle the mempool
holds back, as one waiting on a height lock or spending a coin a bundle
in the mempool spends (`MEMPOOL_CONFLICT`), `(err (:mempool "CODE"))` for
one rejected with chia's error code, or `(err (:sign "..."))` for a
signature no key gives.

To treat signatures as data, as when each owner of a multisig signs on
their own device, `(sim/sign s spends keys)` signs what the keys can of
what the spends' `AGG_SIG_*` conditions require, and gives the
signature. `(bls/aggregate sig...)` combines signatures, and
`(sim/push-signed s spends signature)` pushes a bundle with a signature,
with the results of `sim/push`. A signature can then be pushed again, on
another bundle, to show it replays or doesn't.

## Packages

| Package | What it does |
| --- | --- |
| `lang` | The reader, values, printer, evaluator and core functions |
| `lib` | The Chia functions |
| `build` | Compiles a project's puzzles to `out/` |
| `runner` | Runs test files and reports them |
| `mutate` | Mutation testing: mutates puzzles and runs the tests against each |
| `snapshot` | Cost snapshots: writes, reads and compares `.crisp-snapshot` |
| `format` | Indents crisp source, as `crisp fmt` does |
| `project` | Creates projects and finds their root |
| `vendoring` | Copies puzzles from another project into one, as `crisp add` does |
| `cmd/crisp` | The command |
