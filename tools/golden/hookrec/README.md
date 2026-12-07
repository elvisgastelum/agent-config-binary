# hookrec

The Node shim behind `go run ./tools/golden hooks`, which records `testdata/hooks`. It is embedded in the golden recorder and runs only on the recording machine; nothing in the Go CLI or its tests runs Node.

    go run ./tools/golden hooks [--repo URL] [--ts-dir DIR] [--out DIR] [--node PATH] [--pnpm PATH] [--bash PATH]

- `--repo`, `--ts-dir` and `--node` work as for `record`; the checkout is the tag in `tools/golden/TS_REF`.
- `--pnpm`: runs `pnpm install --frozen-lockfile --ignore-scripts` in the checkout when it has no `node_modules`, because the tests import `src/*.ts`. Node must strip TypeScript types and offer `module.registerHooks` (22.18 or later).
- `--bash`: runs the status line; `jq`, `git`, `basename` and `cat` come from PATH.
- `--out`: default `testdata/hooks`. It is wiped and rebuilt, with the same refusals as `record --out`.

For each of read-guard, commit-guard, brief-guard, planning-guard and shell-split, `run.mjs` runs `tests/<name>.test.ts` unmodified with `node`, in a sandbox whose `HOME`, `TMPDIR` and working directory are fresh (`PATH` holds only node and git, plus `NO_COLOR=1`, `TZ=UTC`, `LC_ALL=C`):

- `vitest.mjs` stands in for `vite-plus/test` (describe, test, test.each, beforeAll, afterAll and the matchers these files use). A failing test fails the recording.
- `hooks.mjs` wraps, for imports made by the test file only, every exported function of `assets/*.mjs`, plus `node:fs` (`mkdtempSync` names become `<prefix>000001`, `<prefix>000002`, ... so paths are stable) and `node:child_process` (hook scripts the test spawns are logged).
- Each call logs its arguments, result or error, the sandbox file tree, the asserting test line and statement. Each `decide` call with plain-JSON input is also run as a real hook: the input on stdin, the env the call saw, and stdout, stderr and the exit code captured.

The Go side then writes `{sandbox}` and `{ts}` for the sandbox and checkout paths, keeps only the part of each tree the case names (its paths, everything under them and their parents), reruns every hook run against that pruned tree and keeps the whole tree when the rerun differs. Recording twice gives identical files.
