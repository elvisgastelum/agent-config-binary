# jsonc differential fixtures

These fixtures pin the behaviour of the Go port of the JSONC editing layer to the real `jsonc-parser` 3.3.1 (Node) as it is used by agent-config 0.26.0. Each case holds an input text, an operation, and the exact output (or the exact error message) that the TypeScript implementation produced. The Go tests replay every case and compare byte for byte, so formatting, comment handling, line endings, trailing commas, number rendering and error messages all count.

## Layout

One directory per case, named `<NNN>-<short-name>`:

- `input.txt`: the input text, exact bytes (CRLF, tabs and so on; never BOM).
- `case.json`: `{"op": ..., ...}`, written as two-space JSON with a trailing newline.
- `other.txt`: the second document, only for `deepEqual`.
- `expected.txt`: the exact output string. Absent when the operation throws.
- `error.txt`: the thrown error message, present instead of `expected.txt` when the operation throws.

`.gitattributes` holds `* -text` so git never converts line endings in the fixtures.

In `value`, numbers are written the way `JSON.stringify` prints them and no object key looks like an integer, because the Go side writes values literally.

## Operations

- `set`: `{"path": [...], "value": <json>}` runs `setJson(input, path, value)`. Path items are strings or integers.
- `remove`: `{"path": [...]}` runs `setJson(input, path, undefined)`.
- `append`: `{"path": [...], "value": <json>}` runs `appendToArray(input, path, value)`.
- `removeIndex`: `{"path": [...], "index": n}` runs `removeFromArray(input, path, index)`.
- `prune`: `{"path": [...strings], "keepDepth": n}` runs `pruneParents(input, path, keepDepth)`.
- `deepEqual`: runs `String(deepEqual(parseJson("a", input), parseJson("b", other)))`.
- `canonical`: runs `JSON.stringify(parseJson("x", input))`.

Errors come from jsonc-parser itself (for example "Can not delete in empty document") or from agent-config ("a is not valid JSON; fix it and re-run.", "expected an array"). The `parseJson` path argument (`a`, `b`, `x`, `json`) is part of the message.

## How they were generated

No Node code is committed in this repository. The generator lives in a scratch directory outside the Go tree:

```sh
mkdir -p /path/to/scratch/oracle && cd /path/to/scratch/oracle
npm init -y
npm i jsonc-parser@3.3.1
```

3.3.1 is the version agent-config 0.26.0 pins through `pnpm-lock.yaml` (`^3.3.1` in `package.json`).

A Node script (`gen.mjs`, an ES module, kept in the scratch directory and not in this repository) reimplements each operation by copying these functions from agent-config 0.26.0 `src/ops.ts`, with the TypeScript types stripped and nothing else changed:

- `formatFor`: lines 155-159
- `parseJson`: lines 246-251
- `getAt`: lines 253-262
- `pruneParents`: lines 271-286
- `setJson`: lines 288-290
- `deepEqual`: lines 292-294
- `lineIndent`, `appendToArray` and `removeFromArray`: lines 422-468

It imports `applyEdits`, `findNodeAtLocation`, `modify`, `parse` and `parseTree` from `jsonc-parser`, holds the list of cases, removes every numbered case directory under `testdata/jsonc`, and rewrites `input.txt`, `case.json`, `other.txt`, `expected.txt` or `error.txt`, and `.gitattributes`.

To regenerate, rerun it from the scratch directory:

```sh
node gen.mjs
git status --short testdata/jsonc
```

A clean diff means the fixtures still match the oracle.
