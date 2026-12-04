# JSON output of install and uninstall

`agi install` and `agi uninstall` print one JSON document to stdout when they get `--json`. Without `--yes` on a terminal, as in TS, the text plan and the `Apply N change(s)?` (or `Undo N change(s)?`) prompt, and any setting prompt, are written to stdout before the JSON.

The output matches the TypeScript 0.26 CLI: `JSON.stringify(data, null, 2)` plus a newline. Key order and shapes are part of the contract. The goldens under `testdata/golden/base/*/02-reapply/stdout` are the reference.

`agi install` also answers to the aliases `apply` and `i`, with the same output.

## install

`install` prints `plan` and `applied`. Whether `notes` and `errors` appear depends on the run.

### Applied run

| Key | Type | When present | Meaning |
| --- | --- | --- | --- |
| `plan` | array | always | Plan entries, see below. Hidden shim entries are removed. |
| `applied` | boolean | always | `true` when the plan was applied. |
| `notes` | array of strings | always on an applied run | Notes from the apply step. Empty when there are none. |
| `errors` | array of objects | always on an applied run | One object per failed change, with `label`, `path` and `error`. Empty when nothing failed. |

Keys appear in this order: `plan`, `applied`, `notes`, `errors`.

Example, with one applied change:

```json
{
  "plan": [
    {
      "runtime": "claude",
      "component": "catalog",
      "item": "commit@user",
      "label": "commit skill commit",
      "path": "/home/dev/.claude/skills/commit/SKILL.md",
      "action": "create"
    }
  ],
  "applied": true,
  "notes": [],
  "errors": []
}
```


When `errors` is not empty, the process exits with code 1. The JSON is still printed.

### Dry run or nothing to change

A dry run (`--dry-run`) and a run with no changes both print only `plan` and `applied`. The keys `notes` and `errors` are not present. `applied` is `false`.

On a run with no changes, the saved configuration is still written.

Example, trimmed from `testdata/golden/base/commit-user-claude/02-reapply/stdout`:

```json
{
  "plan": [
    {
      "runtime": "claude",
      "component": "catalog",
      "item": "commit@user",
      "label": "commit skill commit",
      "path": "<HOME>/.claude/skills/commit/SKILL.md",
      "action": "unchanged"
    }
  ],
  "applied": false
}
```

### Plan entries

Each entry in `plan` has these keys, in this order.

| Key | Type | When present | Meaning |
| --- | --- | --- | --- |
| `runtime` | string | always | Runtime name, such as `claude`, `opencode`, `codex` or `pi`. |
| `component` | string | always | Component name, such as `catalog`. |
| `item` | string | when the change belongs to an item | Entry key. A user-scope entry is `<item>@user`, such as `commit@user`. A project entry is `<item>@<absolute project path>`, such as `commit@/abs/project`. The hook shim uses `agi-hook-shim`. |
| `label` | string | always | Human label for the change. |
| `path` | string | always | Absolute path of the file that changes. |
| `action` | string | always | One of `create`, `update`, `unchanged`, `skip` or `remove`. |
| `reason` | string | only when not empty | Why the action was chosen, such as `not installed` or `edited since install; your copy will be backed up`. |

The hook shim entry (`item` set to `agi-hook-shim`) is hidden when it is `unchanged` and the plan has no hook entry. A shim entry that is `create`, `update` or `remove` is always shown. An `unchanged` shim is also shown when the plan has a hook entry, since it stands in for that hook's script line.

## uninstall

`uninstall` prints `results`, one object per manifest record it acted on.

| Key | Type | When present | Meaning |
| --- | --- | --- | --- |
| `results` | array | always | One object per record. Empty when there was nothing to uninstall. |
| `results[].path` | string | always | Absolute path of the record. |
| `results[].label` | string | always | Label stored in the manifest record. |
| `results[].outcome` | string | always | `removed`, `restored`, `kept-modified` or `already-gone`. |
| `results[].note` | string | only when set | Detail, such as `value changed since install; left as is`. |

Keys in each result appear in this order: `path`, `label`, `outcome`, `note`.

Outcomes:

- `removed`: the file or change was removed.
- `restored`: a backup taken at install time was put back.
- `kept-modified`: the file was edited after install, so it was left in place. The process exits with code 3.
- `already-gone`: nothing was left to remove.

Example:

```json
{
  "results": [
    {
      "path": "/home/dev/.claude/skills/commit/SKILL.md",
      "label": "commit skill commit",
      "outcome": "removed"
    }
  ]
}
```

### Nothing to do

When no record matches, the output is `{"results": []}`.

### Dry run

With `--dry-run`, the output is `{"entries": [...]}` and has no `results` key. The entries are the manifest records a real run would remove, in the form `manifest.json` stores them: `kind`, `runtime`, `component`, `path`, `label`, `version`, and the optional fields that kind uses, such as `item`, `sha` and `createdDirs`. `internal/manifest/record.go` has the full list.

## Exit codes with --json

| Code | Meaning | stdout |
| --- | --- | --- |
| 0 | Success. | JSON document. |
| 1 | Failure. For install, a change failed and `errors` lists it. For uninstall, a file could not be restored; the JSON is printed and the failures go to stderr. | JSON document. |
| 2 | Usage error or refusal, such as an unknown runtime, a misplaced flag, or no `--yes` outside a terminal. | Empty. The message is text on stderr. |
| 3 | Uninstall finished, but edited files were kept. Re-run with `--force` to remove them. | JSON document. |
| 130 | Cancelled at a prompt. | No JSON. stdout may hold the plan and prompt text written before the cancel. |
