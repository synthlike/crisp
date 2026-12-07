# Crisp commands

The rules behind each command. The [language](language.md) and the
[standard library](stdlib.md) describe Crisp itself.

- [Commands](#commands)
- [Projects](#projects)
- [Property tests](#property-tests)
- [Cost snapshots](#cost-snapshots)
- [Mutation testing](#mutation-testing)
- [Vendoring with crisp add](#vendoring-with-crisp-add)
- [Scripts with crisp run](#scripts-with-crisp-run)
- [Bundle files](#bundle-files)
- [Packages](#packages)

## Commands

| Command | Does |
| --- | --- |
| `crisp new <dir>` | Creates a starter project (`-no-git` skips `git init`). |
| `crisp build [path...]` | Compiles puzzles to `out/`, with their tree hashes. |
| `crisp test [path...]` | Runs tests. `-match` filters by name, `-v` shows logs, `-w` watches. |
| `crisp mutate [puzzle...]` | Finds puzzle changes your tests let through. |
| `crisp snapshot` | Records test costs. `-check` fails on a change. |
| `crisp add -from <source> <puzzle...>` | Copies puzzles from a folder or Git URL. |
| `crisp run <script> [arg...]` | Runs a script in a simulator, or on a network with `-network`. |
| `crisp sign <bundle.json>` | Adds your wallet's signatures to a bundle file. |
| `crisp push <bundle.json>` | Sends a signed bundle file: a dry run unless `-broadcast`. |
| `crisp fmt [path...]` | Indents Crisp files. `-check` only reports. |
| `crisp eval <code>` | Evaluates one expression: `crisp eval '(run (compile "(mod (X) (* X 2))") (list 21))'` prints `(ok 42)`. |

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

## Property tests

A `test-property` binds each pattern to a value its generator draws
(see the [generators](stdlib.md#generators)), and runs its body 100
times by default.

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
