# crisp

A toolkit for developing Chia puzzles, in the spirit of Foundry's forge:
`crisp new` starts a project, `crisp add` copies in chia's puzzles,
`crisp build` compiles its puzzles, `crisp test` runs its tests, and
`crisp mutate` checks that the tests would notice a broken puzzle. Tests are
written in crisp, a small lisp whose data is CLVM's, so puzzle outputs,
solutions and curried arguments are ordinary values. Tests compile
Chialisp with go-clsp, run it on go-clvm, and spend coins in go-chia's
simulator, which validates bundles as a node's mempool does.

## Get started

go-clvm, go-clsp and go-chia are not published yet: check them out next
to this repository, then install the command:

```sh
go install ./cmd/crisp
crisp new counter
cd counter
crisp test
```

```
Ran 3 tests for test/counter.crisp
[PASS] a spend recreates the counter with the next count (cost: 19849)
[PASS] the coin moves to the next count on chain (cost: 7879846)
[PASS] a spend that lies about the amount is rejected (cost: 0)
Suite result: ok. 3 passed; 0 failed; finished in 43ms
```

A test's cost is the CLVM cost of the puzzles it runs, plus the full cost
(bytes, execution and conditions) of the bundles the simulator accepts.

| Command | What it does |
| --- | --- |
| `crisp new [-no-git] <dir>` | Start a project: `crisp.toml`, a counter puzzle in `puzzles/`, its tests in `test/`, and chia_puzzles' include files in `include/`; `git init` unless `-no-git` or the directory is already in a repository |
| `crisp add -from <folder\|url[@commit]> [-dir d] <puzzle...>` | Copy puzzles from another project, such as chia_puzzles, with the include files they need, check each compiles to the program the source keeps, and record them in `crisp.toml` ([Chia's puzzles](#chias-puzzles)) |
| `crisp build [path...]` | Compile the puzzles in `puzzles/`, or the `.clsp` files and directories given, to `out/`. It exits 1 if a puzzle fails to compile |
| `crisp test [-match re] [-v] [path...]` | Run the tests in `test/`, or in the files and directories given. `-match` selects tests by name; `-v` shows what passing tests print, as failing tests always do. It exits 1 if a test fails |
| `crisp mutate [-test path] [-match re] [-j n] [-v] [puzzle...]` | Change the puzzles in `puzzles/` (less those `crisp add` copied in), or those given, in small ways, run the tests against each change, and report the changes no test notices ([Mutation testing](#mutation-testing)). It exits 1 if one survives |
| `crisp eval <code>` | Evaluate crisp and print the value |

`crisp.toml` marks the project root, and `crisp build` and `crisp test`
work from any directory in the project. Puzzle paths are relative to the root, and
Chialisp `include`s are found next to the puzzle and in `include/`.

`crisp build` writes each puzzle to `out/` at its path in the project,
as chia_puzzles keeps compiled puzzles: `puzzles/counter.clsp` becomes
`out/puzzles/counter.clsp.hex`, the hex of the program's serialization.
`out/hashes.json` maps each puzzle to its tree hash, the hash of the
uncurried module:

```
Compiling 1 puzzle
[OK] puzzles/counter.clsp  399 bytes  0x8b444d9e23794971853f986cc0c86b15bfcd050c0c0eb5bb1b31273617aa5bb7
Compiled 1 puzzle in 39ms: out/
```

A puzzle that fails to compile loses its old output, and building every
puzzle removes the outputs of puzzles that are gone. Projects ignore
`out/` in git.

## Chia's puzzles

A project that uses chia's puzzles, such as the singleton top layer or
CATs, needs them compiled exactly as chia deploys them, or every puzzle
hash is wrong. `crisp add` copies them from chia_puzzles, or any
project laid out like it, given as a folder or a git URL:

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

## A test file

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

A puzzle that pays an amount less a fee of 10, refusing amounts not
above the fee, tested only on the happy path:

```
$ crisp mutate
Mutating 1 puzzle: 6 mutants, each tested against 1 test

[KILLED]     puzzles/fee.clsp:3:20  constant  10 → 11  (1 test)
[SURVIVED]   puzzles/fee.clsp:4:7  guard  (> amount FEE) → 1
[SURVIVED]   puzzles/fee.clsp:4:7  boundary  (> amount FEE) → (> (+ amount 1) FEE)
[KILLED]     puzzles/fee.clsp:5:13  condition  (list CREATE_COIN 0xcafe (- amount FEE)) → (list 1)  (1 test)
[KILLED]     puzzles/fee.clsp:5:38  arithmetic  (- amount FEE) → (+ amount FEE)  (1 test)
[SURVIVED]   puzzles/fee.clsp:6:7  raise  (x) → ()

Mutated 1 puzzle in 28ms: 6 mutants tested, 3 killed, 3 survived
```

No test tries an amount the puzzle should refuse. Two tests fix that:
one that 10 is refused, and one that 11 is taken. The second is what
catches the boundary: a refusal test needs an acceptance just inside
the line, or it can't tell `>` from `>=`. Then every mutant is killed,
and `-v` lists the tests that caught each:

```
[KILLED]     puzzles/fee.clsp:4:7  boundary  (> amount FEE) → (> (+ amount 1) FEE)  (1 test)
    caught by test/fee.crisp: refuses an amount that only pays the fee
```

The tests must pass before anything is mutated. Mutants are tested in
parallel (`-j` sets how many at once) and reported in source order.
A mutant that doesn't compile, or compiles to the same program (an
unused constant, say), isn't tested; `-v` lists those too.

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
`; mutate: skip boundary guard` only those kinds. Give the equivalent
comparison a line of its own: had `(> payout 0)` shared the line, the
comment would skip its boundary mutant too, which a test can catch.

Every mutant runs the whole suite, so mutating a large project takes a
while. Name the puzzles you're working on (`crisp mutate
puzzles/fee.clsp`).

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
| `(use "path")` | the definitions of the file at path, from the project root, at the top level |
| `(fn (params...) body...)` | a function; `(fn (a . rest) ...)` takes the rest as a list, `(fn args ...)` all of them |
| `(let ((pattern value) ...) body...)` | names, bound in order |
| `(if c then else)`, `(cond (c body...) ... (else body...))` | |
| `(and c...)`, `(or c...)`, `(do body...)` | |
| `(match value (pattern body...) ...)` | the first arm whose pattern matches; no match is a fault |
| `(assert c [message])` | a fault naming the condition if it's `#f` |
| `(assert-eq actual expected)` | a fault showing both values if they differ |
| `(assert-err expr [pattern])` | a fault unless `expr` gives an `(err e)`, whose `e` matches `pattern` |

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
| BLS | `bls/secret-key` (a test key from a seed), `bls/public-key`, `bls/sign`, `bls/aggregate` (signatures into one) |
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
| `project` | Creates projects and finds their root |
| `vendoring` | Copies puzzles from another project into one, as `crisp add` does |
| `cmd/crisp` | The command |
