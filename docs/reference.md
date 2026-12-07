# crisp reference

The [README](../README.md) shows how to use crisp. This page lists the
details: every form and function, and the exact rules behind each
command.

- [Projects](#projects)
- [The language](#the-language): [values](#values), [forms](#forms),
  [patterns](#patterns), [functions](#functions), [printing](#printing)
- [Pushing and signing](#pushing-and-signing)
- [Property tests](#property-tests)
- [Cost snapshots](#cost-snapshots)
- [Mutation testing](#mutation-testing)
- [Vendoring with crisp add](#vendoring-with-crisp-add)
- [Scripts with crisp run](#scripts-with-crisp-run)
- [Bundle files: crisp sign and crisp push](#bundle-files)
- [Packages](#packages)

## Projects

Run crisp from anywhere under the directory that contains `crisp.toml`.
Paths in tests, such as `(compile-file "puzzles/counter.clsp")`, are
relative to that directory.

| Path | What goes there |
| --- | --- |
| `puzzles/` | Chialisp source files (`.clsp`) |
| `include/` | Shared Chialisp includes. Crisp also looks beside the puzzle. |
| `test/` | Crisp test files (`.crisp`) |
| `out/` | Compiled puzzles, such as `out/puzzles/counter.clsp.hex`, and their tree hashes in `out/hashes.json` |

A full build removes stale outputs when source files disappear. If a
puzzle fails to compile, crisp removes its old output. The starter
project ignores `out/` in Git.

A test passes if its body finishes without a fault, and its value is
neither `#f` nor an `(err ...)`. Each file runs in its own interpreter,
and its tests run in order. A test's reported cost includes direct CLVM
execution and the full cost of bundles the simulator accepts, including
bytes and conditions.

`(use "path")` loads a file's definitions once, however many files use
it. A file that's used can't hold tests. `crisp test` loads every file
under `test/`, but reports only those with tests.

A failed build or test, or a surviving mutant, gives a nonzero exit
status.

## The language

Crisp has immutable
values, conditions that take only booleans, and failures as `(ok ...)`
and `(err ...)` values that must be handled. Its data is CLVM's.

### Values

| Value | Written | Notes |
| --- | --- | --- |
| atom | `42`, `-7`, `1_000`, `1.5xch`, `0xcafe`, `"text"`, `()` | Bytes, as in CLVM. `1.5xch` is 1,500,000,000,000 mojos. Atoms are equal when their bytes are: `0`, `""` and `()` are one atom, and `(= 1 0x01)`. |
| pair, list | `'(1 2 . 3)`, `(list 1 2)`, `(cons 1 2)` | A list ends in `()`. `[ ]` reads as `( )`. |
| boolean | `#t`, `#f` | `if`, `when`, `cond`, `and`, `or`, `assert` and `filter` take only booleans: test an atom with `nil?` or `=`. |
| keyword | `:raise` | Stands for itself. |
| result | `(ok v)`, `(err e)` | An outcome a test may expect. |
| function | `(fn (x) ...)`, `(def (f x) ...)` | |

`'x` quotes data, as Chialisp's `q` does: symbols become the atoms of
their names, so `'(CREATE_COIN)` is the text, not 51. A quasiquote builds
data around values: `` `((,CREATE_COIN ,ph ,amount) ,@more) ``.

When a value goes into CLVM, `#t` becomes `1`, `#f` becomes `()` and a
keyword becomes the atom of its name. A function or a simulator can't
go into CLVM.

### Forms

| Form | Meaning |
| --- | --- |
| `(def name value)`, `(def (name params...) body...)` | A global name or function, at the top level of a file. |
| `(test "name" body...)` | A test, at the top level. |
| `(test-property "name" [:runs n] ((pattern generator) ...) body...)` | A [property test](#property-tests), at the top level. |
| `(use "path")` | The definitions of the file at path, from the project root, at the top level. |
| `(fn (params...) body...)` | A function. `(fn (a . rest) ...)` takes the rest as a list, `(fn args ...)` all of them. |
| `(let ((pattern value) ...) body...)` | Names, bound in order. |
| `(if c then else)` | |
| `(when c body...)` | The body's value if `c` is `#t`, `()` if it is `#f`. |
| `(cond (c body...) ... (else body...))` | The first clause whose condition holds. None holding is a fault. |
| `(and c...)`, `(or c...)`, `(do body...)` | |
| `(match value (pattern body...) ...)` | The first arm whose pattern matches. No match is a fault. |
| `(assert c [message])` | A fault naming the condition if it's `#f`. |
| `(assert-eq actual expected)` | A fault showing both values if they differ. |
| `(assert-err expr [pattern])` | A fault unless `expr` gives an `(err e)` whose `e` matches `pattern`. |
| `(cost-of expr)` | `expr`'s value and what it cost, as `(cost value)`. |
| `(measure "label" expr)` | `expr`'s value. What it cost goes in the [snapshot](#cost-snapshots) as `test::label`. |

A body evaluates its forms in order and gives the last one's value. An
`(err ...)` from any other form is a fault, so a failing push or run
isn't ignored by accident.

A function given the wrong thing is a fault that names the argument,
and the item of a list:

```
test/vault.crisp:3:1: chain/push: argument 2, spends, item 1: its coin: 0x18c6... is not a coin: (parent-id puzzle-hash amount)
```

### Patterns

Patterns appear in `match`, `let`, parameters and `assert-err`.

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

Language, Chialisp and CLVM functions have bare names, as do the
condition opcodes. Functions for Chia's objects have their area as a
prefix. The atom functions have CLVM's operator names.

| Area | Functions |
| --- | --- |
| Numbers | `+ - * / mod` (floored, as CLVM's), `< > <= >=`, `=` (any values), `not` |
| Bytes | `>s` compares atoms as bytes, as CLVM's does: `(>s 0x80 0x7f)` is `#t`, though `0x80` is the number -128 |
| Atoms | `concat`, `substr`, `strlen`, `sha256`, `int` and `hex` (print an atom as a number or as hex), `str` (text of values), `parse-number` (text as a number: `"500"`, `"1_000"`, `"1.5xch"`), `parse-bytes` (hex text as bytes: `"0xcafe"` or `"cafe"`) |
| Lists | `list cons first rest nil? pair? atom? length nth append reverse map filter reduce`; `member?` (by `=`); `any` and `all` (with a function that gives `#t` or `#f`); `range` (`(range 3)` is `(0 1 2)`, `(range 2 5)` is `(2 3 4)`); `sort` (`(sort list less)`, stable) |
| Results | `ok err ok? err? unwrap` |
| Output | `print` (shown under the test's logs), `fail` (a fault) |
| Chialisp | `compile` (source), `compile-file` (path from the project root), `assemble` (CLVM text) |
| CLVM | `run` gives `(ok output)`, `(err (:raise value))` for `(x value)`, or `(err (:clvm "message"))` for other failures, as the mempool runs puzzles; the test's cost counts what it spent, even when it fails. Also `cost`, `curry`, `uncurry` (`(program arguments)` of a curried program), `tree-hash`, `serialize`, `deserialize` |
| Conditions | Each opcode by name: `CREATE_COIN`, `AGG_SIG_ME`, `ASSERT_MY_AMOUNT`, `SEND_MESSAGE`... |
| Coins | A coin is `(parent-id puzzle-hash amount)`. `coin/parent-id`, `coin/puzzle-hash`, `coin/amount`, `coin/id`, `coin/spend` (a spend: `(coin puzzle solution)`) |
| BLS | `bls/secret-key` (a test key from a seed, which prints as `#<secret-key "alice">`), `bls/public-key`, `bls/sign`, `bls/aggregate` (signatures into one) |
| Standard wallet | `standard/puzzle` (the standard wallet puzzle of a public key), `standard/solution` (a solution that outputs the conditions given) |
| Simulator | `sim/new`, `sim?`, `sim/mint` |
| Chain | Take a simulator, or in `crisp run` a network, first: `chain/push`, `chain/sign`, `chain/push-signed`, `chain/farm` (optionally after some seconds), `chain/coins` (unspent, by puzzle hash), `chain/coins-by-hint` (unspent, created with the hint as their first memo), `chain/spent?`, `chain/parent-spend` (the spend that created a coin, or `()` for a minted one), `chain/puzzle-and-solution` (a coin's spend, read back from a block, or `()`), `chain/height`, `chain/time`, `chain/fee-estimate` (mojos for a cost, within 60 seconds or the seconds given; 0 in a simulator) |
| Addresses | `address/encode` (a puzzle hash as an address, with a chain's prefix or one given, such as `"txch"`), `address/decode` (an address's puzzle hash) |
| Generators | `gen/int gen/bytes gen/list gen/one-of gen/map gen/key`, for [property tests](#property-tests) |
| Wallet | `wallet/key`, only in [`crisp run`](#scripts-with-crisp-run) |
| Bundles | `bundle/write` (`(bundle/write chain path spends)` writes an unsigned [bundle file](#bundle-files)), `bundle/read` (a bundle file's `(spends signature)`), only in `crisp run`; paths are relative to the current directory |

### Printing

Atoms print as they were written: `0xcafe` as hex, `51` as a number.
Atoms out of CLVM carry no such hint. They print as CLVM's tools print
them (text if printable, else a number if short), except that numbers
of up to 8 bytes, which hold any amount, print as numbers too. A failed
`assert-eq` prints the actual value the way the expected one is
written, so an amount is a number on both sides. `int` and `hex` choose
how an atom prints.

## Pushing and signing

`(chain/push s spends [keys])` signs what the spends' `AGG_SIG_*`
conditions require, with the keys and their synthetic keys. It gives
one of:

| Result | When |
| --- | --- |
| `(ok "SUCCESS")` | The mempool took the bundle. |
| `(err (:pending "CODE"))` | The mempool holds it back: it waits on a height lock, or spends a coin a bundle in the mempool spends (`MEMPOOL_CONFLICT`). |
| `(err (:mempool "CODE"))` | Rejected, with chia's error code. |
| `(err (:sign "..."))` | A signature no key gives. |

To treat signatures as data, as when each owner of a multisig signs on
their own device, `(chain/sign s spends keys)` signs what the keys can
of what the spends require, and gives the signature.
`(bls/aggregate sig...)` combines signatures, and
`(chain/push-signed s spends signature)` pushes a bundle with a
signature, with the results of `chain/push`. A signature can be pushed
again, on another bundle, to show it replays or doesn't.

## Property tests

Each binding of a `test-property` is a pattern, as `let` takes, and a
generator. The body runs 100 times by default.

| Generator | Draws | Shrinks toward |
| --- | --- | --- |
| `(gen/int lo hi)` | integers from `lo` to `hi`; more often `lo`, `hi` and 0, and the neighbours of each, where off-by-one mistakes are | 0, or the end nearer 0 |
| `(gen/bytes n)`, `(gen/bytes min max)` | atoms of `n` bytes, or `min` to `max`; now and then all `0x00` or `0xff` | fewer bytes, all zero |
| `(gen/list g [min max])` | lists of what `g` draws, 0 to 10 long by default | fewer items, then simpler ones |
| `(gen/one-of x...)` | one of the values, or a draw from the generators among them | the first |
| `(gen/map f g)` | what `g` draws, given to `f` | as `g` does |
| `(gen/key)` | secret keys, as `bls/secret-key` makes them from the numbers 0 to 2³²-1 | the key of seed 0 |

Shrinking tries simpler values one binding at a time, and keeps each
that still fails. So it finds a simple case, not always the simplest:
`(a b) = (61 89)` can fail `(< (+ a b) 150)` with no single step that
keeps it failing.

Each run of `crisp test` draws from a random seed, and each test from
that seed, its file and its name. `-seed` reruns every property test as
it ran, and adding a test doesn't change what the others draw.
`(test-property "name" :runs 20 ...)` asks for fewer runs, for a slow
test. `-runs` overrides `:runs` for every property test.

## Cost snapshots

`.crisp-snapshot` has a line per test, and one per `measure` label:

```
test/counter.crisp:a spend recreates the counter with the next count (cost: 19849)
test/swap.crisp:alice buys tokens with XCH::trade (cost: 83375241)
test/fee.crisp:any count (runs: 100, μ: 19565, ~: 19567)
```

| Command | Does |
| --- | --- |
| `crisp snapshot` | Runs the tests, rewrites the file, and lists what changed. With `-match` or paths, it runs and updates those tests only. |
| `crisp snapshot -check` | Exits 1 if a cost changed, and lists what did. |
| `crisp snapshot -diff` | Lists changes without failing. |
| `-tolerance 2` | Ignores changes of 2% or less. |

A failing test's cost says nothing, so any failure means no snapshot.
Property tests run with seed 1 when snapshotted, so their costs are the
same each time, and are compared by their mean (`μ`). `-seed` and
`-runs` change that.

## Mutation testing

| Kind | The change |
| --- | --- |
| `condition` | A condition `(list OP ...)` becomes `(list 1)`, a `REMARK`. |
| `guard` | A comparison `(> a b)`, `(>s a b)` or `(= a b)` becomes `1`, so it always passes, as does any other check of an `assert`. |
| `boundary` | `(> a b)` becomes `(> (+ a 1) b)`, which is `a >= b`. |
| `arithmetic` | `(+ a b)` becomes `(- a b)`, and `(- a b)` becomes `(+ a b)`. |
| `raise` | `(x ...)` becomes `()`, so what was refused passes. |
| `constant` | `(defconstant NAME n)` gets `n+1`. |
| `call` | A call `(f a)` of a one-parameter function defined in the puzzle becomes `a`, as if `f` did nothing. |
| `branch` | `(if c a b)` becomes `(if c b a)`. |
| `drop` | `(c a rest)` becomes `rest`, so a list, such as the conditions, loses an item. |

How it runs:

- The tests must pass before anything is mutated.
- Mutants are tested in parallel (`-j` sets how many at once) and
  reported in source order.
- Each mutant runs only the test files that compile its puzzle: those
  whose `compile-file` calls, or those of the files they `use`, name
  it. A file that compiles a path it builds, such as
  `(compile-file (str "puzzles/" name))`, runs for every mutant.
- A mutant's tests stop at the first that fails. `-v` runs them all and
  lists the tests that caught each mutant, and the mutants that didn't
  compile or compiled to the same program.
- Property tests draw from one seed for the first run and every mutant,
  so a mutant isn't killed or spared by luck. Mutate prints the seed;
  `-seed` sets it.
- Puzzles `crisp add` copied in are left out unless named, and so is
  `test/vendored.crisp` even when they are named: its hash checks would
  kill every mutant.

Skip comments mark equivalent mutants:

| Comment | Skips |
| --- | --- |
| `; mutate: skip` | every mutant that starts on its line |
| `; mutate: skip boundary guard` | only those kinds on its line |
| `; mutate: skip boundary (> amount 0)` | only that form's mutants, so a line can't hide another that a test can catch |

## Vendoring with crisp add

```sh
crisp add -from ~/src/chia_puzzles settlement_payments cat_v2
crisp add -from https://github.com/Chia-Network/chia_puzzles@1afa173 settlement_payments cat_v2
```

- A URL is cloned once into crisp's cache (`crisp/sources` in the
  user's cache directory). A commit already in the clone needs no
  network. `@` names a commit, tag or branch. With none, crisp takes
  the default branch's head and records which commit that was.
- A puzzle is named by its file name, found anywhere in the source, or
  by its path there when the name is in more than one place. It goes in
  `puzzles/chia/`, or the directory `-dir` gives.
- The include files it needs are found from its `include`s, and theirs:
  beside the file that includes them, or anywhere in the source if the
  name is there once. They go in `include/`.
- Each puzzle is compiled in the source and compared with the program
  beside it (`name.clsp.hex`, as chia_puzzles keeps them). A puzzle
  that compiles differently is refused. A source without compiled
  programs is recorded with the hash its puzzles compile to.
- Nothing changes unless every puzzle is found and checks, and no file
  in the project would be replaced by a different one.
- The files, their source, the commit, and each puzzle's tree hash go
  in a `[[vendor]]` section of `crisp.toml`. `crisp add` rewrites that
  section and leaves the rest of the file alone.
- `test/vendored.crisp` is generated from it: a test per puzzle that it
  still compiles to that hash.

## Scripts with crisp run

A script gets two globals: `chain` and `args` (the strings after the
script's path).

| Flag | Does |
| --- | --- |
| none | `chain` is a new simulator. |
| `-network testnet11`, `-network mainnet` | `chain` is that network, read through coinset.org's public endpoints. A dry run. |
| `-rpc url` | Uses another full node. |
| `-broadcast` | Sends the bundles that validate. |
| `-mainnet` | Needed with `-broadcast` on mainnet. |

Keys:

- `(wallet/key i)` is the wallet's unhardened key at index `i`, so
  `(standard/puzzle (bls/public-key (wallet/key 0)))` is the first
  address Chia's wallet shows.
- On a network, the mnemonic comes from `CRISP_MNEMONIC`. Without it,
  crisp asks for it on the terminal, without showing what's typed.
  Crisp never reads keys from a file.
- In a simulator without a mnemonic, `wallet/key` gives keys of a test
  wallet anyone can make.

On a dry run, `chain/push`:

- checks the bundle's puzzles, signature, cost, conditions and time
  locks, and that its coins exist unspent at the node's peak, using the
  mempool's rules with the forks active at the peak (go-chia knows
  mainnet's and testnet11's fork heights);
- prints what it spends and creates, its fee and cost, and gives
  `(ok "DRY_RUN")`;
- keeps the bundle's coins to itself, so later spends in the same run
  can spend what it creates. `chain/coins`, `chain/spent?` and
  `chain/puzzle-and-solution` see them.

A dry run doesn't wait, so a time lock that needs time to pass fails as
it would at the peak.

Hard fork 2 is among the forks crisp checks: testnet11 has it from
height 5,086,000, and mainnet hasn't scheduled it. Past it, a bundle's
bytes cost what its interned spend list does, so most costs change.
`crisp sign`, which doesn't know the height, checks with the rules of
the network's newest scheduled fork: hard fork 2's on testnet11.

The node can turn a bundle down with `INVALID_SPEND_BUNDLE` when it
times out validating it, as a busy node can. Pushing the same bundle
again is safe, and may go through.

With `-broadcast`, `chain/push` gives the node's status, `(ok "SUCCESS")`
or `(ok "PENDING")`, or `(err (:mempool "CODE"))` when the node rejects
the bundle. `chain/farm` waits until a block spends the coins sent since
it last waited. It asks after a second, then less often, up to every 5
seconds, for up to 10 minutes. On a
network, `sim/mint` fails, and `chain/farm` takes no seconds.

## Bundle files

A spend that several people sign travels as a bundle file. A script
writes one with `bundle/write`; each signer adds to it with
`crisp sign`; anyone sends it with `crisp push`.

```json
{
  "network": "testnet11",
  "spend_bundle": { "coin_spends": [...], "aggregated_signature": "0xc000..." },
  "signatures": [
    { "public_key": "0x8f3a...", "message": "0x...", "signature": "0xa1b2..." }
  ]
}
```

`spend_bundle` is a spend bundle in Chia's RPC form, so other tools can
read it: `jq .spend_bundle withdraw.json`. Its aggregated signature is
the aggregate of `signatures`, one for each key and message signed so
far.

| Command | Does |
| --- | --- |
| `crisp sign <file>` | Checks the bundle's puzzles and conditions, prints what it spends and creates, and adds the signatures the wallet's first 100 keys can give (`-keys n` tries more), unhardened and hardened, with their synthetic keys. It skips signatures the file already has, and lists the ones still missing, with the coin each is for. |
| `crisp push <file>` | Refuses a bundle with missing signatures, then checks it as `crisp run` checks a push on a network: a dry run, unless `-broadcast`. It exits 1 if the bundle is turned down. |

Both take the network from the file. `-network` must agree with it, and
is needed for a spend bundle in Chia's own form, which says no network.
`crisp sign` needs no network access. `crisp push` takes `-rpc`,
`-broadcast` and `-mainnet` as `crisp run` does.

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
