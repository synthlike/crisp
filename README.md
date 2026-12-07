# crisp

Crisp is a toolkit for writing and testing Chialisp puzzles. You compile
a puzzle, check the conditions it outputs, and spend coins against it in
a local Chia simulator, all from tests written in Crisp, a small Lisp
that uses CLVM's data. Puzzle outputs and solutions go straight into
assertions:

```lisp
(test "a spend recreates the counter with the next count"
  (assert-eq (run (counter 1) '(100))
             (ok `((,ASSERT_MY_AMOUNT 100)
                   (,CREATE_COIN ,(tree-hash (counter 2)) 100)))))
```

When the tests pass, crisp can tell you what they miss and what your
puzzles cost. It can also run the same code against testnet or mainnet.

## Install

You need Go 1.27 or newer.

```sh
go install github.com/synthlike/crisp/cmd/crisp@v0.3.0
```

The binary goes in `$(go env GOPATH)/bin` unless `GOBIN` is set. Put
that directory on your `PATH`.

## Start a project

```sh
crisp new counter
cd counter
crisp test
```

```text
Ran 3 tests for test/counter.crisp
[PASS] a spend recreates the counter with the next count (cost: 19849)
[PASS] the coin moves to the next count on chain (cost: 7879846)
[PASS] a spend that lies about the amount is rejected (cost: 0)
Suite result: ok. 3 passed; 0 failed; finished in 40.5ms
```

The project has a puzzle in `puzzles/counter.clsp` and its tests in
`test/counter.crisp`. Each test reports its CLVM cost. `crisp build`
compiles the puzzles to `out/`, and `crisp test -w` reruns the tests
every time you save.

## Write tests

### Check what a puzzle outputs

`run` runs a puzzle with a solution and gives `(ok conditions)`. Build
the expected conditions with a quasiquote, so that opcodes and hashes
are computed for you:

```lisp
(def counter-mod (compile-file "puzzles/counter.clsp"))

(def (counter count)
  (curry counter-mod (tree-hash counter-mod) count))

(test "a spend recreates the counter with the next count"
  (assert-eq (run (counter 1) '(100))
             (ok `((,ASSERT_MY_AMOUNT 100)
                   (,CREATE_COIN ,(tree-hash (counter 2)) 100)))))
```

When an assertion fails, crisp shows both sides:

```text
[FAIL] a spend recreates the counter with the next count
    test/counter.crisp:10:3: assertion failed: (assert-eq (run (counter 1) '(100)) ...)
        actual:   (ok ((73 100) (51 0x5a9d0528fdcf...b54 100)))
        expected: (ok ((73 100) (51 0x7c6cb79a4199...323 100)))
```

### Spend coins in a simulator

`sim/new` makes an empty chain. Mint a coin, spend it, farm a block,
and look at the coins that are left:

```lisp
(test "the coin moves to the next count on chain"
  (let ((s (sim/new))
        (coin (sim/mint s (tree-hash (counter 0)) 1000)))
    (assert-eq (chain/push s (list (coin/spend coin (counter 0) '(1000)))) (ok "SUCCESS"))
    (chain/farm s)
    (assert (chain/spent? s coin))
    (assert-eq (chain/coins s (tree-hash (counter 1)))
               (list (list (coin/id coin) (tree-hash (counter 1)) 1000)))))
```

The simulator validates bundles as a full node does, checking
signatures, cost, time locks and announcements. `(chain/farm s 3600)`
moves time on by an hour, for testing time locks. A coin is the list
`(parent-id puzzle-hash amount)`, and `coin/amount` and its siblings
read its parts.

### Expect failures

Failures are values, so a test can say exactly how something should
fail:

```lisp
(test "a spend that lies about the amount is rejected"
  (let ((s (sim/new))
        (coin (sim/mint s (tree-hash (counter 0)) 1000)))
    (assert-err (chain/push s (list (coin/spend coin (counter 0) '(999))))
                (:mempool "ASSERT_MY_AMOUNT_FAILED"))))
```

`chain/push` gives `(err (:mempool "CODE"))` with chia's error code, and
`run` gives `(err (:raise value))` when a puzzle raises. An `(err ...)`
that a test ignores fails the test, so a rejected spend can't slip past
unnoticed.

### Sign with keys

`(bls/secret-key "alice")` makes a test key from a seed.
`standard/puzzle` gives a key's standard wallet puzzle, and `chain/push`
signs with the keys you give it:

```lisp
(def alice (bls/secret-key "alice"))
(def alice-puzzle (standard/puzzle (bls/public-key alice)))
(def bob-ph (tree-hash (standard/puzzle (bls/public-key (bls/secret-key "bob")))))

(test "alice pays bob"
  (let ((s (sim/new))
        (coin (sim/mint s (tree-hash alice-puzzle) 1000))
        (pay (standard/solution `((,CREATE_COIN ,bob-ph 1000)))))
    (assert-eq (chain/push s (list (coin/spend coin alice-puzzle pay)) (list alice))
               (ok "SUCCESS"))))
```

For multisig, `chain/sign` gives each signer's part, and
`bls/aggregate` combines the parts.

### Share helpers

Put helpers in their own file and `use` it:

```lisp
; test/helpers/counter.crisp
(def counter-mod (compile-file "puzzles/counter.clsp"))
(def (counter count) (curry counter-mod (tree-hash counter-mod) count))

; test/counter.crisp
(use "test/helpers/counter.crisp")
```

## Test every input

A property test states a rule for any input, and crisp tries to break
it. Each binding draws values from a generator, and the body runs 100
times:

```lisp
(test-property "any count and amount moves to the next count"
    ((count (gen/int 0 1_000_000))
     (amount (gen/int 1 1xch)))
  (assert-eq (run (counter count) (list amount))
             (ok `((,ASSERT_MY_AMOUNT ,amount)
                   (,CREATE_COIN ,(tree-hash (counter (+ count 1))) ,amount)))))
```

```text
[PASS] any count and amount moves to the next count (runs: 100, μ: 19875, ~: 19879)
```

When a run fails, crisp shrinks the inputs to a simpler case that still
fails, and tells you how to rerun it:

```text
[FAIL] small amounts
    falsified after 1 run, shrunk in 32 steps:
        amount = 1000
    test/counter.crisp:38:3: assertion failed: (< amount 1000)
  Rerun it: crisp test -seed 42 -match '^small amounts$' test/counter.crisp
```

Generators draw more often at the edges, where off-by-one mistakes
are: 0, the bounds, and their neighbours. To test a history, generate a
list of actions with `gen/list` and `gen/one-of`, apply them in order,
and check the rule as you go.

## Find what your tests miss

Passing tests prove little if they would also pass against a broken
puzzle. `crisp mutate` breaks each puzzle in small ways, one change at
a time, and runs your tests against each change. A change that no test
catches **survives**. It points to a check nobody would notice losing:

```text
$ crisp mutate
[KILLED]     puzzles/fee.clsp:3:20  constant  10 → 11
[SURVIVED]   puzzles/fee.clsp:4:7  guard  (> amount FEE) → 1
[SURVIVED]   puzzles/fee.clsp:4:7  boundary  (> amount FEE) → (> (+ amount 1) FEE)
[KILLED]     puzzles/fee.clsp:5:38  arithmetic  (- amount FEE) → (+ amount FEE)
[SURVIVED]   puzzles/fee.clsp:6:7  raise  (x) → ()

Mutated 1 puzzle in 19ms: 7 mutants tested, 4 killed, 3 survived
```

These survivors say that no test tries an amount the puzzle should
refuse. Two tests fix it: one checks that an amount of 10 is refused,
and one checks that 11 is accepted. The second kills the `boundary`
mutant, which turns `>` into `>=`.

`crisp mutate -v` lists which tests caught each mutant. If a mutant
behaves exactly like the original, mark its line with
`; mutate: skip boundary`.

## Keep costs in check

A puzzle's cost is part of every spend's fee. `crisp snapshot` records
each test's cost in `.crisp-snapshot`, which you commit.
`crisp snapshot -check` fails when a cost changes:

```text
$ crisp snapshot -check
Costs that changed against .crisp-snapshot:
  test/counter.crisp:a spend recreates the counter with the next count (cost: 19849 → 20213, +364, +1.834%)
  test/counter.crisp:the coin moves to the next count on chain (cost: 7879846 → 7904210, +24364, +0.309%)
3 changed, 0 new, 0 gone
```

A simulator test's cost includes its setup. To track only the part
that matters, wrap it in `measure`:

```lisp
(assert-eq (measure "trade" (chain/push s spends (list alice))) (ok "SUCCESS"))
```

## Use Chia's puzzles

Puzzles such as CATs and the singleton must compile to exactly the
program Chia deploys. `crisp add` copies them, with their includes,
from a checkout or a Git URL. It refuses any puzzle that doesn't
compile to the program its source ships:

```sh
crisp add -from https://github.com/Chia-Network/chia_puzzles@1afa173 settlement_payments cat_v2
```

```text
  puzzles/chia/settlement_payments.clsp  copied; matches puzzles/settlement_payments.clsp.hex
  puzzles/chia/cat_v2.clsp               copied; matches puzzles/cat_puzzles/cat_v2.clsp.hex
  include/curry-and-treehash.clib        copied
Recorded in crisp.toml, checked by test/vendored.crisp
```

`test/vendored.crisp` checks that each copy still has its tree hash, so
any drift fails a test.

## Run it on a network

`crisp run` runs a script from top to bottom. The script gets two
values, `chain` and `args`. By default `chain` is a fresh simulator.
With `-network`, it is testnet11 or mainnet, so the same script can
rehearse locally first:

```lisp
; send.crisp: send the wallet's first coin, less a fee, to an address
(def wallet (wallet/key 0))
(def puzzle (standard/puzzle (bls/public-key wallet)))
(def from (tree-hash puzzle))
(def to (address/decode (first args)))
(def FEE 1_000_000)

; a simulator starts empty: fund the wallet first
(when (sim? chain) (sim/mint chain from 1_000_000_000))

(def coin (first (chain/coins chain from)))
(def spend (coin/spend coin puzzle
             (standard/solution (list (list CREATE_COIN to (- (coin/amount coin) FEE))))))
(assert (ok? (chain/push chain (list spend) (list wallet))))
(chain/farm chain)
```

A typical session has three steps:

```sh
crisp run send.crisp xch1...                                  # 1. rehearse in a simulator
read -s CRISP_MNEMONIC; export CRISP_MNEMONIC
crisp run -network testnet11 send.crisp txch1...              # 2. dry run against testnet
crisp run -network testnet11 -broadcast send.crisp txch1...   # 3. send it
```

A dry run reads real coins and checks each bundle as the mempool
would. Then it prints what the bundle would do and sends nothing:

```text
bundle e45a4682...1584 on testnet11: dry run, not sent
  spends  0dc49d93...1231  1000000000
  creates 3486bfbe...72c4  999000000  to txch1mfld5lk60md8akn7mfld5lk60md8akn7mfld5lk60md8akn7mflq9h8n2m
  fee 1000000, cost 7710098

Dry run: 1 bundle validated against testnet11; nothing was sent. Add -broadcast to send it.
```

Keys come from `CRISP_MNEMONIC`, or crisp asks for the mnemonic on the
terminal without showing it. It never reads keys from a file.
`(wallet/key 0)` gives the key behind the first address Chia's wallet
shows. Broadcasting on mainnet needs `-mainnet` as well as
`-broadcast`. Scripts read their arguments with `parse-number` (`500`,
`1.5xch`) and `parse-bytes` (`0xcafe`).

### When several people sign

A spend that needs several owners' signatures, such as a multisig
withdrawal, can't be signed on one machine. The script writes the
bundle to a file instead of pushing it:

```lisp
(bundle/write chain "withdraw.json" spends)
```

Each owner then adds their signatures with their own mnemonic, and
anyone sends the result:

```sh
crisp sign withdraw.json            # one owner, on their machine
crisp sign withdraw.json            # another, on theirs
crisp push -broadcast withdraw.json
```

`crisp sign` prints what the bundle spends and creates before it signs,
refuses a bundle that doesn't validate, and says which signatures are
still missing. Here, the first of two signers signs `pay.json`:

```text
bundle 143f1897...bc66 on testnet11: to sign
  spends  a6472c45...5964  1000
  spends  0e16a32d...29d6  1000
  creates 68035e66...931e  1000  to txch1v84qsqlcs56j8dmh6s22eccnpn2d87fdutxhl7rftseh67wzamhqvh0z8j
  creates 66648c4d...1804  1000  to txch1v84qsqlcs56j8dmh6s22eccnpn2d87fdutxhl7rftseh67wzamhqvh0z8j
  fee 0, cost 15288188

Added 1 signature to pay.json.
It still needs 1: 0xb32c751a...8122 (for coin 0e16a32d...29d6)
```

The file records who has signed, so signing twice does no harm, and it
records the network, so a signature can't go to the wrong one.

## In CI

```sh
crisp fmt -check && crisp test && crisp snapshot -check && crisp mutate
```

Each command exits nonzero when it finds a problem: unformatted files,
a failing test, a changed cost, or a surviving mutant.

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

## Learn more

- [The Crisp language](docs/language.md): syntax, values, forms,
  patterns, and failures as values.
- [The standard library](docs/stdlib.md): every function, by area.
- [Commands](docs/commands.md): the rules behind each command and flag.
