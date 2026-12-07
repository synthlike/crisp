# The Crisp language

Crisp is a small Lisp for testing and scripting Chialisp. Its data is
CLVM's data: atoms are bytes, and lists are pairs, so a puzzle's output
can be compared with a quasiquoted list and no conversion. On top of
that it adds what tests need:

- **Failures are values.** Operations that can fail give `(ok value)`
  or `(err reason)`, and an `err` that the code ignores is a fault.
- **Conditions take booleans.** `if`, `when`, `cond`, `and`, `or` and
  `assert` take `#t` or `#f`, never an atom that happens to be empty.
- **Values don't change,** and a name can't be defined twice.

The functions are in the [standard library](stdlib.md); the commands
that run Crisp files are in [commands](commands.md).

- [Files](#files)
- [Syntax](#syntax)
- [Values](#values)
- [Special forms](#special-forms)
- [Patterns](#patterns)
- [Results and faults](#results-and-faults)
- [Equality and printing](#equality-and-printing)
- [Values in CLVM](#values-in-clvm)

## Files

A Crisp file is a list of forms. At its top level, and only there:

| Form | Does |
| --- | --- |
| `(def name value)` | Defines a global. |
| `(def (name params...) body...)` | Defines a function. |
| `(use "path")` | Loads another file's definitions, once however many files use it. The path is relative to the project root. A file that's used can't hold tests. |
| `(test "name" body...)` | A test. |
| `(test-property "name" [:runs n] ((pattern generator) ...) body...)` | A property test: the body runs for many drawn values. |

```lisp
(use "test/helpers/chia.crisp")

(def counter-mod (compile-file "puzzles/counter.clsp"))

(def (counter count)
  (curry counter-mod (tree-hash counter-mod) count))

(test "a spend recreates the counter with the next count"
  (assert-eq (run (counter 1) '(100))
             (ok `((,ASSERT_MY_AMOUNT 100)
                   (,CREATE_COIN ,(tree-hash (counter 2)) 100)))))
```

A test passes when its body finishes without a fault and its value is
neither `#f` nor an `(err ...)`. Each test file runs in its own
interpreter, its tests in order.

A script, run by `crisp run`, is the same kind of file. Its top-level
expressions run in order, with two more globals: `chain`, a simulator
or a network, and `args`, the strings given after the script's path.

## Syntax

| Written | Reads as |
| --- | --- |
| `; text` | A comment, to the end of the line. |
| `42`, `-7`, `1_000_000` | A number. Underscores are ignored. |
| `1.5xch`, `0.000000000001xch` | A number of mojos: 1,500,000,000,000 and 1. |
| `0xcafe`, `0XCAFE` | Bytes, in hex. |
| `"text"` | Bytes, from text. `\"`, `\\`, `\n` and `\t` are escapes. |
| `#t`, `#f` | The booleans. |
| `:name` | A keyword. |
| `(a b c)`, `[a b c]` | A list. Brackets are another way to write parentheses. |
| `'x` | `(quote x)`: data, not evaluated. |
| `` `x ``, `,x`, `,@x` | Quasiquote, unquote and unquote-splicing. |

A name is any other run of characters up to a space, a bracket, a quote
mark, a comma or a semicolon: `tree-hash`, `chain/spent?`, `>s`. By
convention a function's area is its prefix: `coin/id`, `chain/push`.

## Values

| Value | Example | Notes |
| --- | --- | --- |
| atom | `42`, `0xcafe`, `"hi"`, `()` | Bytes, as in CLVM. Numbers are signed and big-endian, as CLVM's. `()` is the empty atom, and ends lists. |
| pair, list | `(cons 1 2)`, `(list 1 2)`, `'(1 2 . 3)` | A list is pairs ending in `()`. |
| boolean | `#t`, `#f` | Not atoms: what conditions take. |
| keyword | `:raise` | Stands for itself. Used to tag the reason of an error. |
| result | `(ok 5)`, `(err (:raise 7))` | The outcome of something that can fail. |
| function | `(fn (x) (* x 2))` | Also a built-in, such as `+`. |
| others | `#<sim>`, `#<secret-key "alice">`, `#<generator (gen/int 0 5)>` | Simulators, networks, secret keys and generators. They print but can't go into CLVM. |

`'x` quotes data as Chialisp's `q` does: a symbol becomes the atom of
its name, so `'(CREATE_COIN)` is the text `"CREATE_COIN"`, not 51. To put
values into data, quasiquote it:

```lisp
`((,CREATE_COIN ,puzzle-hash ,amount) ,@more-conditions)
```

## Special forms

| Form | Does |
| --- | --- |
| `(fn (params...) body...)` | A function. `(fn (a . rest) ...)` gets the arguments after the first as a list; `(fn args ...)` gets them all. |
| `(let ((pattern value) ...) body...)` | Binds names, in order, so each value can use the names before it. A pattern can take a value apart: `(let (((a b) (list 1 2))) (+ a b))` is 3. |
| `(if c then else)` | `then` if `c` is `#t`, `else` if it is `#f`. The else is required. |
| `(when c body...)` | The body's value if `c` is `#t`, `()` if it is `#f`. |
| `(cond (c body...) ... (else body...))` | The first clause whose condition is `#t`. No clause holding is a fault. |
| `(and c...)`, `(or c...)` | Booleans, short-circuiting. `(and)` is `#t`, `(or)` is `#f`. |
| `(do body...)` | Evaluates the forms in order and gives the last one's value. |
| `(match value (pattern body...) ...)` | The first arm whose [pattern](#patterns) matches. No match is a fault: add a `_` arm. |
| `(assert c [message])` | A fault naming the condition unless `c` is `#t`. |
| `(assert-eq actual expected)` | A fault showing both values unless they are equal. |
| `(assert-err expr [pattern])` | A fault unless `expr` gives an `(err e)`, and `e` matches the pattern if one is given. |
| `(cost-of expr)` | `(cost value)`: `expr`'s value and the CLVM cost of evaluating it. |
| `(measure "label" expr)` | `expr`'s value. Its cost goes in the cost snapshot as `test::label`. |
| `(quote x)`, `(quasiquote x)` | What `'x` and `` `x `` read as. |

```lisp
(def (classify n)
  (cond ((< n 0) "negative")
        ((= n 0) "zero")
        (else "positive")))

(match (run puzzle solution)
  ((ok conditions) (length conditions))
  ((err (:raise reason)) (fail "the puzzle raised" reason)))
```

## Patterns

Patterns are used by `match`, `let`, function parameters and
`assert-err`.

| Pattern | Matches |
| --- | --- |
| `_` | anything |
| `name` | anything, and binds it to `name` |
| `42`, `"s"`, `0xab`, `#t`, `:key`, `()` | an equal value |
| `(p q)` | a list of exactly two, matching `p` and `q` |
| `(p q . rest)` | a list of at least two; `rest` gets the others |
| `(ok p)`, `(err p)` | a result |
| `,expr` | a value equal to what `expr` gives: `(,CREATE_COIN ph amount)` |
| `'datum` | the quoted data |

```lisp
(assert-err (chain/push s spends) (:mempool "ASSERT_MY_AMOUNT_FAILED"))
(assert-err (run puzzle solution) (:raise _))
```

## Results and faults

A **result** is a value: `(ok v)` or `(err e)`. Built-ins that can fail
give results, with a keyword that says what kind of failure it was:

| Result | From |
| --- | --- |
| `(err (:raise value))` | `run`, when the puzzle raises with `(x value)` |
| `(err (:clvm "message"))` | `run`, when CLVM fails otherwise |
| `(err (:mempool "CODE"))` | `chain/push`, with Chia's error code |
| `(err (:pending "CODE"))` | `chain/push`, when the mempool holds the bundle back |
| `(err (:sign "message"))` | `chain/push` and `chain/sign`, when no key gives a signature |

A result must be used: matched, checked with `assert-err`, unwrapped
with `unwrap`, or returned. A body that evaluates an `(err ...)` and goes
on is a fault, so a failed push can't slip past a test:

```lisp
(do (err 1) 2)
; fault: (err 1) returned (err 1), which was dropped: check it with assert-err, match or unwrap
```

A **fault** stops the test or script, with the file, line and column. A
failed assertion, `fail`, `unwrap` of an `err`, a type error or a
missing `match` arm are faults. A built-in given the wrong thing names
the argument, and the item of a list:

```text
test/vault.crisp:3:1: chain/push: argument 2, spends, item 1: its coin: 0x18c6... is not a coin: (parent-id puzzle-hash amount)
```

A condition that isn't a boolean is a fault too, with a hint:

```text
if needs #t or #f, and 1 is 1: compare it with = or test it with nil?
```

## Equality and printing

`=` compares any two values. Atoms are equal when their bytes are, so
`0`, `""` and `()` are the same atom, and so are `1` and `0x01`. `>s`
compares atoms as bytes, as CLVM's does: `(>s 0x80 0x7f)` is `#t`,
though `0x80` is the number -128.

Atoms print as they were written: `0xcafe` as hex, `51` as a number.
Atoms that come out of CLVM have no such hint. They print as CLVM's
tools print them, text if it's printable and a number if it's short,
except that atoms of up to 8 bytes print as numbers, so amounts read as
amounts. A failed `assert-eq` prints the actual value the way the
expected one is written. `int` and `hex` choose how an atom prints:
`(hex 255)` is `0x00ff`.

## Values in CLVM

When a value goes into CLVM, as a solution or a curried argument, `#t`
becomes `1`, `#f` becomes `()`, and a keyword becomes the atom of its
name without the colon: `:abc` is `"abc"`. Functions, simulators,
networks, secret keys and generators can't go into CLVM.
