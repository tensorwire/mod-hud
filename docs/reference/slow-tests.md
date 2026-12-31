# Slow tests: the test budget's allowlist

This file lists each test and package of this repository that may run over the test budget.

## The rule

- A top-level test over 1 s is a breach, unless a row below lists it.
- A package over 10 s is a breach, unless a row below lists it.
- A listed test or package over its own cap is a breach too.
- A subtest counts in its parent's seconds.

## The format

One table row for each entry: `| package | test | cap | reason |`.

- `package` is the full import path, such as `github.com/tensorwire/hud/module`.
- `test` is the top-level test name. `*` caps the whole package.
- `cap` is a number of seconds.
- `reason` is one line of plain text (a vertical bar would end the cell).
- Each line that starts with a vertical bar is a row. The check skips the header row and the separator row.
- The rows below sit in a code fence, so that `stelint` reads the names as code.

## How to use it

- Make a new slow test fast, and keep it out of this list.
- When you make a listed test fast, remove its row in the same change. The check then holds it to 1 s.

## The allowlist

```text
| package | test | cap | reason |
|---|---|---|---|
| github.com/tensorwire/hud/module | TestTheModuleKeepsAisDeadlineAndBoundsOnALargeIndex | 10 | Builds the wasip1 WASM reactor via go build -buildmode=c-shared and executes it in wazero with FunctionListener over a 60-doc dense-edge corpus and a 1,300-doc corpus (measured 3.93 s) |
```
