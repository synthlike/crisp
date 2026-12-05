# {{name}}

A Chia puzzle project made with crisp.

| Path | What it holds |
| --- | --- |
| `puzzles/` | Chialisp puzzles |
| `include/` | Chialisp include files: `condition_codes.clib`, `curry.clib`, `sha256tree.clib` and `utility_macros.clib`, from [chia_puzzles](https://github.com/Chia-Network/chia_puzzles) (Apache License 2.0) |
| `test/` | Tests, in crisp |

Run the tests:

```sh
crisp test
crisp test -match counter   # tests whose names match a regular expression
crisp test -v               # with what passing tests print
```
