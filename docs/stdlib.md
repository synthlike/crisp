# The Crisp standard library

Every function Crisp defines, by area. The [language](language.md)
describes the values and forms they work with.

Each heading line is a call: parameters in brackets are optional, and
one ending in `...` takes any number. A function given the wrong thing
is a fault that names the parameter. Functions that can fail in a way a
test may expect give an `(ok ...)` or `(err ...)` [result](language.md#results-and-faults)
instead.

- [Numbers](#numbers)
- [Comparison and logic](#comparison-and-logic)
- [Atoms](#atoms)
- [Lists](#lists)
- [Results](#results)
- [Output](#output)
- [Chialisp and CLVM](#chialisp-and-clvm)
- [Conditions](#conditions)
- [Coins](#coins)
- [Keys and signatures](#keys-and-signatures)
- [Standard wallet](#standard-wallet)
- [Simulator](#simulator)
- [Chain](#chain)
- [Addresses](#addresses)
- [Generators](#generators)
- [Scripts](#scripts)

## Numbers

Numbers are atoms, read as CLVM reads them: signed and big-endian, of
any size.

| Call | Gives |
| --- | --- |
| `(+ numbers...)` | The sum: `(+ 1 2 3)` is 6, `(+)` is 0. |
| `(- number numbers...)` | The first minus the others, or its negation alone: `(- 5)` is -5. |
| `(* numbers...)` | The product. `(*)` is 1. |
| `(/ a b)` | The quotient, rounded toward negative infinity, as CLVM's: `(/ -7 2)` is -4. |
| `(mod a b)` | The remainder that goes with `/`: `(mod -7 2)` is 1. |

## Comparison and logic

| Call | Gives |
| --- | --- |
| `(= a b)` | `#t` if the values are equal. Any values: atoms by their bytes, so `(= 1 0x01)` and `(= 0 ())`. |
| `(< a b)`, `(> a b)`, `(<= a b)`, `(>= a b)` | Numbers compared. |
| `(>s a b)` | Atoms compared as bytes, as CLVM's `>s`: `(>s 0x80 0x7f)` is `#t`. |
| `(not bool)` | The other boolean. `(not 1)` is a fault: `not` takes a boolean. |

`and`, `or`, `if` and the other conditions are
[special forms](language.md#special-forms).

## Atoms

| Call | Gives |
| --- | --- |
| `(concat atoms...)` | The atoms' bytes joined: `(concat "ab" 0xcafe)` is `0x6162cafe`. |
| `(substr atom start [end])` | The bytes from `start` up to `end`, or to the end: `(substr "hello" 1 3)` is `"el"`. |
| `(strlen atom)` | The number of bytes. |
| `(sha256 atoms...)` | The SHA-256 of the atoms' bytes joined. |
| `(int atom)` | The atom, printed as a number: `(int 0xff)` is -1. |
| `(hex atom)` | The atom, printed as hex: `(hex 255)` is `0x00ff`. |
| `(str values...)` | Text of the values, joined: `(str "a" 1 (list 2 3))` is `"a1(2 3)"`. |
| `(parse-number text)` | A number from text, written as Crisp writes numbers: `"500"`, `"1_000"`, `"1.5xch"`. For script arguments. |
| `(parse-bytes text)` | Bytes from hex text, with or without `0x`. For script arguments. |

## Lists

| Call | Gives |
| --- | --- |
| `(list values...)` | A list of the values. |
| `(cons first rest)` | A pair: `(cons 1 (list 2))` is `(1 2)`, `(cons 1 2)` is `(1 . 2)`. |
| `(first pair)`, `(rest pair)` | The halves of a pair. |
| `(nil? value)`, `(pair? value)`, `(atom? value)` | Whether a value is `()`, a pair, or an atom. |
| `(length list)` | The number of items. |
| `(nth list index)` | The item at `index`, from 0. |
| `(append lists...)` | The lists joined. |
| `(reverse list)` | The items in reverse order. |
| `(range [start] end)` | The numbers from `start`, or 0, up to `end`: `(range 3)` is `(0 1 2)`, `(range 2 5)` is `(2 3 4)`. |
| `(map function list)` | The function applied to each item. |
| `(filter function list)` | The items for which the function gives `#t`. |
| `(reduce function initial list)` | The items folded from the left: `(f (f initial a) b)`. `(reduce + 0 (list 1 2 3))` is 6. |
| `(any function list)`, `(all function list)` | Whether the function gives `#t` for some item, or for every one. |
| `(member? value list)` | Whether the list holds a value `=` to it. |
| `(sort list less)` | The items in order, by a function that gives `#t` when its first argument goes first. Stable. `(sort (list 3 1 2) <)` is `(1 2 3)`. |

## Results

| Call | Gives |
| --- | --- |
| `(ok value)`, `(err value)` | A result. |
| `(ok? value)`, `(err? value)` | Whether a value is that kind of result. |
| `(unwrap result)` | The value in an `(ok value)`. An `(err ...)` is a fault. |

`match` and `assert-err` take results apart with
[patterns](language.md#patterns).

## Output

| Call | Does |
| --- | --- |
| `(print values...)` | Prints the values, with spaces between them, and gives `()`. In a test, the output shows under the test with `crisp test -v`, or when it fails. |
| `(fail message values...)` | A fault with the message and values: `(fail "bad amount" 42)`. |

## Chialisp and CLVM

| Call | Gives |
| --- | --- |
| `(compile source)` | The program Chialisp source compiles to: `(compile "(mod (A B) (+ A B))")` is `(16 2 5)`. |
| `(compile-file path)` | The program a Chialisp file compiles to. The path is relative to the project root; includes are found in `include/` and beside the file. |
| `(assemble text)` | The program CLVM text assembles to: `(assemble "(q . 1)")`. |
| `(run program solution)` | `(ok output)`, as the mempool runs puzzles. `(err (:raise value))` if the program raises with `(x value)`, `(err (:clvm "message"))` if it fails otherwise. The cost goes into the test's cost, even when it fails. |
| `(cost program solution)` | The CLVM cost of running the program. A program that fails is a fault. |
| `(curry program arguments...)` | The program with the arguments curried in. |
| `(uncurry program)` | `(program arguments)` of a curried program. A program that isn't curried is a fault. |
| `(tree-hash value)` | The tree hash, as Chia computes puzzle hashes. |
| `(serialize value)` | The CLVM serialization: `(serialize (list 1 2))` is `0xff01ff0280`. |
| `(deserialize bytes)` | The value of a CLVM serialization. |

## Conditions

Each condition opcode is a global number:

| Area | Names |
| --- | --- |
| Coins and fees | `CREATE_COIN` (51), `RESERVE_FEE` (52) |
| Signatures | `AGG_SIG_ME` (50), `AGG_SIG_UNSAFE` (49), `AGG_SIG_PARENT` (43), `AGG_SIG_PUZZLE` (44), `AGG_SIG_AMOUNT` (45), `AGG_SIG_PUZZLE_AMOUNT` (46), `AGG_SIG_PARENT_AMOUNT` (47), `AGG_SIG_PARENT_PUZZLE` (48) |
| Announcements | `CREATE_COIN_ANNOUNCEMENT` (60), `ASSERT_COIN_ANNOUNCEMENT` (61), `CREATE_PUZZLE_ANNOUNCEMENT` (62), `ASSERT_PUZZLE_ANNOUNCEMENT` (63) |
| Messages | `SEND_MESSAGE` (66), `RECEIVE_MESSAGE` (67) |
| Concurrency | `ASSERT_CONCURRENT_SPEND` (64), `ASSERT_CONCURRENT_PUZZLE` (65), `ASSERT_EPHEMERAL` (76) |
| The coin itself | `ASSERT_MY_COIN_ID` (70), `ASSERT_MY_PARENT_ID` (71), `ASSERT_MY_PUZZLEHASH` (72), `ASSERT_MY_AMOUNT` (73), `ASSERT_MY_BIRTH_SECONDS` (74), `ASSERT_MY_BIRTH_HEIGHT` (75) |
| Time locks | `ASSERT_SECONDS_RELATIVE` (80), `ASSERT_SECONDS_ABSOLUTE` (81), `ASSERT_HEIGHT_RELATIVE` (82), `ASSERT_HEIGHT_ABSOLUTE` (83), `ASSERT_BEFORE_SECONDS_RELATIVE` (84), `ASSERT_BEFORE_SECONDS_ABSOLUTE` (85), `ASSERT_BEFORE_HEIGHT_RELATIVE` (86), `ASSERT_BEFORE_HEIGHT_ABSOLUTE` (87) |
| Other | `REMARK` (1), `SOFTFORK` (90) |

```lisp
`((,CREATE_COIN ,puzzle-hash ,amount) (,ASSERT_MY_AMOUNT ,amount))
```

## Coins

A coin is the list `(parent-id puzzle-hash amount)`, and a spend is
`(coin puzzle solution)`.

| Call | Gives |
| --- | --- |
| `(coin/id coin-or-parent-id [puzzle-hash amount])` | A coin's ID, from a coin or from its three parts. |
| `(coin/parent-id coin)`, `(coin/puzzle-hash coin)`, `(coin/amount coin)` | A coin's parts. |
| `(coin/spend coin puzzle solution)` | A spend of a coin, checking its parts. |

## Keys and signatures

Keys made from seeds are for tests: anyone can make them. Scripts take
real keys from the wallet with [`wallet/key`](#scripts).

| Call | Gives |
| --- | --- |
| `(bls/secret-key seed)` | A secret key from a text or number seed. It prints as `#<secret-key "alice">`. |
| `(bls/public-key secret-key)` | Its public key, 48 bytes. |
| `(bls/sign secret-key message)` | A signature of the message (augmented scheme, as Chia's). |
| `(bls/aggregate signatures...)` | The signatures combined into one. |

## Standard wallet

| Call | Gives |
| --- | --- |
| `(standard/puzzle public-key)` | Chia's standard wallet puzzle for a key, whose synthetic key it derives. |
| `(standard/solution conditions)` | A solution that makes a standard puzzle output the conditions. |

```lisp
(let ((key (bls/secret-key "alice"))
      (puzzle (standard/puzzle (bls/public-key key))))
  (chain/push s (list (coin/spend coin puzzle (standard/solution conditions))) (list key)))
```

## Simulator

| Call | Gives |
| --- | --- |
| `(sim/new)` | A new simulator: an empty coin set at block 10,000,000, which validates bundles as a full node's mempool does. |
| `(sim? value)` | Whether a value is a simulator. In a script, `(sim? chain)` tells a rehearsal from a network. |
| `(sim/mint sim puzzle-hash amount)` | A new coin, out of nothing. Fails on a network. |

## Chain

The chain functions take a simulator, or in `crisp run` a network,
first. The same code runs on either.

| Call | Gives |
| --- | --- |
| `(chain/push chain spends [keys])` | Signs what the spends' `AGG_SIG_*` conditions need, with the keys and their synthetic keys, and pushes the bundle. `(ok "SUCCESS")`; `(err (:pending "CODE"))` if the mempool holds it back for a time lock or a conflict; `(err (:mempool "CODE"))` if it's rejected; `(err (:sign "..."))` if a signature is missing. On a network: `(ok "DRY_RUN")` on a dry run, or the node's status. |
| `(chain/sign chain spends keys)` | The signature the keys give for what the spends need: for signing on separate devices. |
| `(chain/push-signed chain spends signature)` | Pushes the spends with a signature, with the results of `chain/push`. |
| `(chain/farm chain [seconds])` | Farms a block, after `seconds` more if given, and gives its height. On a network it waits for the coins sent to be spent in a block, and takes no seconds. |
| `(chain/coins chain puzzle-hash)` | The unspent coins of a puzzle hash. |
| `(chain/coins-by-hint chain hint)` | The unspent coins created with the hint as their first memo. |
| `(chain/spent? chain coin)` | Whether the coin is spent. |
| `(chain/parent-spend chain coin)` | The spend that created the coin, `(parent puzzle solution)`, or `()` for a minted coin. For lineage proofs. |
| `(chain/puzzle-and-solution chain coin)` | The coin's own spend, read back from its block, or `()` if it's unspent. |
| `(chain/height chain)`, `(chain/time chain)` | The latest block's height and timestamp. |
| `(chain/fee-estimate chain cost [seconds])` | The fee, in mojos, for a bundle of this cost to be included within `seconds` (60 by default). 0 in a simulator. |

```lisp
(let ((s (sim/new))
      (coin (sim/mint s (tree-hash puzzle) 1000)))
  (assert-eq (chain/push s (list (coin/spend coin puzzle solution))) (ok "SUCCESS"))
  (chain/farm s)
  (assert (chain/spent? s coin)))
```

## Addresses

| Call | Gives |
| --- | --- |
| `(address/encode chain-or-prefix puzzle-hash)` | The address of a puzzle hash, with the chain's prefix (`xch` for mainnet and a simulator, `txch` for testnet11) or one given: `(address/encode "txch" ph)`. |
| `(address/decode address)` | The puzzle hash of an address. |

## Generators

Generators draw values for `test-property`, and shrink a failing value
toward a simpler one.

| Call | Draws | Shrinks toward |
| --- | --- | --- |
| `(gen/int lo hi)` | integers from `lo` to `hi`; more often `lo`, `hi`, 0, and the neighbours of each | 0, or the end nearer it |
| `(gen/bytes length-or-min [max])` | atoms of a length, or of `min` to `max` bytes; now and then all `0x00` or all `0xff` | fewer bytes, all zero |
| `(gen/list generator [min max])` | lists of what the generator draws, 0 to 10 long by default | fewer items, then simpler ones |
| `(gen/one-of options...)` | one of the values, or a draw from the generators among them | the first |
| `(gen/map function generator)` | what the generator draws, given to the function | as the generator does |
| `(gen/key)` | secret keys from seeds 0 to 2³²-1 | the key of seed 0 |

```lisp
(test-property "a spend keeps the amount" ((amount (gen/int 1 1_000_000)))
  (assert-eq (run (counter 1) (list amount))
             (ok `((,ASSERT_MY_AMOUNT ,amount)
                   (,CREATE_COIN ,(tree-hash (counter 2)) ,amount)))))
```

## Scripts

Only in `crisp run`:

| Call | Gives |
| --- | --- |
| `chain` | The simulator, or the network given with `-network`. |
| `args` | The strings after the script's path. |
| `(wallet/key index)` | The wallet's unhardened key at `index`: `(wallet/key 0)` is the key of the first address Chia's wallet shows. It prints as `#<secret-key wallet 0>`. The mnemonic comes from `CRISP_MNEMONIC` or a prompt; in a simulator without one, a test wallet. |
| `(bundle/write chain path spends)` | Writes the spends as an unsigned bundle file for `crisp sign`, and gives the path. Paths are relative to the current directory. |
| `(bundle/read path)` | A bundle file's `(spends signature)`. |
