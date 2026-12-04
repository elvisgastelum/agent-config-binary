# JSON output of catalog, status, doctor and config

Each command prints indented JSON with `--json`. The keys and value types match TypeScript agent-config 0.26. The installed planning skill reads them, so do not rename keys.

The examples come from the recorded goldens under `testdata/golden/cli`. Long arrays are shortened. Tokens such as `<HOME>` and `<VERSION>` stay as recorded.

## agi catalog --json

Prints every registered item, and for each item the catalog entries that are saved for it.

| key | type | meaning |
| --- | --- | --- |
| `items` | array | One object per registered item. |
| `items[].id` | string | Item ID, such as `model-ladder`. |
| `items[].title` | string | Short title. |
| `items[].description` | string | One-line description. |
| `items[].entries` | array | Saved catalog entries for this item. Empty when none is installed. |
| `entries[].item` | string | Item ID of the entry. |
| `entries[].project` | string | Project directory. Only present on project-scope entries. |
| `entries[].runtimes` | array of strings | Runtimes the entry is installed on. |
| `entries[].settings` | object | Setting names and values as strings. |
| `entries[].scope` | string | `user` or `project`. |
| `entries[].files` | number | Number of manifest records for this entry. |

Example, with the kaneo entry shortened:

```json
{
  "items": [
    {
      "id": "model-ladder",
      "title": "Model ladder",
      "description": "Route reads and edits to the cheapest capable model (fast → balanced → deep): ladder agents, skill, instructions, read guard, review models.",
      "entries": [
        {
          "item": "model-ladder",
          "runtimes": [
            "claude"
          ],
          "settings": {},
          "scope": "user",
          "files": 27
        }
      ]
    },
    {
      "id": "kaneo",
      "title": "Kaneo work tracking",
      "description": "kaneo-work-tracking skill, always-on rules, the kaneo MCP server and a cheap kaneo-scribe agent that saves tickets",
      "entries": [
        {
          "item": "kaneo",
          "runtimes": [
            "claude"
          ],
          "settings": {
            "url": "https://kaneo.example.com"
          },
          "scope": "user",
          "files": 4
        }
      ]
    }
  ]
}
```

The plain form prints one block per item. Each block has the ID and title, the description on the next line, then `installed:` (`user (claude)` or `no`) and `install:` with the command to run.

## agi status --json

Prints one object per manifest record, followed by the state of that record on disk. With nothing installed, the output is `{"entries": []}`.

Every entry is one manifest record, stored as the manifest stores it. The keys depend on the record kind. Optional keys such as `backup` appear when they apply.

| key | type | meaning |
| --- | --- | --- |
| `kind` | string | `file`, `block`, `json-set` or `json-hook`. |
| `runtime` | string | `claude`, `opencode`, `codex` or `pi`. |
| `component` | string | Component that wrote the record, such as `agents`, `skill` or `read-guard`. |
| `path` | string | File the record touches. |
| `label` | string | Human-readable name of the record. |
| `item` | string | Item and scope, such as `model-ladder@user`. |
| `createdDirs` | array of strings | Directories this install created. |
| `version` | string | agi version that wrote the record. |
| `state` | string | `ok`, `drifted` or `missing`. |

Kind-specific keys:

| kind | keys |
| --- | --- |
| `file` | `sha` (digest of the written content). |
| `block` | `createdFile`, `trailingNewline`, `markers` (optional, pairs of begin and end lines). |
| `json-set` | `pointer` (path into the JSON file), `value`, `prev` (the value before install), `existingDepth`, `createdFile`. |
| `json-hook` | `event`, `command`, `createdFile`, `hookCreated`. Go records may also have `args`, an array for exec-form hooks such as `["hook", "<name>"]`. |

`state` is `ok` when the target still holds what was installed, `drifted` when it was changed since, and `missing` when the target file is gone.

Example, with one record of each common kind:

```json
{
  "entries": [
    {
      "kind": "file",
      "runtime": "claude",
      "component": "agents",
      "path": "<HOME>/.claude/agents/ladder-read-fast.md",
      "label": "ladder-read-fast (claude-haiku-5-5)",
      "item": "model-ladder@user",
      "createdDirs": [
        "<HOME>/.claude/agents",
        "<HOME>/.claude"
      ],
      "sha": "fce4ae4846ce8524c0067c84c93f48145c89d02b9c0fb679de47a00af4bc4531",
      "version": "<VERSION>",
      "state": "ok"
    },
    {
      "kind": "block",
      "runtime": "claude",
      "component": "instructions",
      "path": "<HOME>/.claude/CLAUDE.md",
      "label": "instructions block",
      "item": "model-ladder@user",
      "createdDirs": [],
      "createdFile": true,
      "trailingNewline": true,
      "version": "<VERSION>",
      "state": "ok"
    },
    {
      "kind": "json-hook",
      "runtime": "claude",
      "component": "read-guard",
      "path": "<HOME>/.claude/settings.json",
      "label": "PreToolUse hook (Read|Bash)",
      "item": "model-ladder@user",
      "createdDirs": [],
      "event": "PreToolUse",
      "command": "node \"<HOME>/.claude/hooks/agent-config/read-guard.mjs\"",
      "createdFile": true,
      "hookCreated": "hooks",
      "version": "<VERSION>",
      "state": "ok"
    },
    {
      "kind": "json-set",
      "runtime": "claude",
      "component": "read-guard",
      "path": "<HOME>/.claude/settings.json",
      "label": "env AGENT_CONFIG_MIN_LINES=350",
      "item": "model-ladder@user",
      "createdDirs": [],
      "pointer": [
        "env",
        "AGENT_CONFIG_MIN_LINES"
      ],
      "value": "350",
      "prev": {
        "present": false
      },
      "existingDepth": 0,
      "createdFile": false,
      "version": "<VERSION>",
      "state": "ok"
    }
  ]
}
```

The `json-hook` record above is the TypeScript shape. A Go record uses exec form instead of the node command: `"args": ["hook", "<name>"]`, with `"command"` set to the fixed hook shim path at user scope and to `"agi"` at project scope (see `testdata/differences/hooks.yaml` and `docs/windows.md`).

The plain form prints one line per record: `<state> <runtime> <label>  <path>`, with the path shown relative to HOME as `~/...`.

## agi doctor --json

Prints the checks in order, as `{"checks": [...]}`. Each check has a name, a result and a detail.

| key | type | meaning |
| --- | --- | --- |
| `checks` | array | One object per check, in print order. |
| `checks[].name` | string | Check name. |
| `checks[].ok` | boolean | `true` when the check passes. `false` is a warning, not an error. |
| `checks[].detail` | string | Short result text. |

Check names: `claude`, `opencode`, `codex`, `pi`, `codex multi_agent`, `pi subagents`, `gentle-ai`, `managed files`, `installed version`, and one `project hooks` check per project directory that has a problem. `project hooks` is new in agi (exec-form hooks, see `docs/windows.md`); TypeScript 0.26's `install location` line is reserved for the self-update port and not printed yet.

agi has no `node` check. TypeScript 0.26 printed one first, and agi needs no Node runtime. See `testdata/differences/doctor.yaml`.

`doctor` exits 0 whether a check warns or not, like TypeScript 0.26.

Example, from a machine with nothing installed:

```json
{
  "checks": [
    {
      "name": "claude",
      "ok": false,
      "detail": "not installed"
    },
    {
      "name": "opencode",
      "ok": false,
      "detail": "not installed"
    },
    {
      "name": "gentle-ai",
      "ok": true,
      "detail": "not installed (review-models skips)"
    },
    {
      "name": "managed files",
      "ok": true,
      "detail": "all as installed"
    },
    {
      "name": "installed version",
      "ok": true,
      "detail": "all at <VERSION>"
    }
  ]
}
```

The plain form prints one line per check: `ok  ` or `warn` (padded to the same width), then the name, then the detail.

## agi config --json

Prints the saved config as `{"path", "config"}`. `path` is the config file. `config` is the content of `config.json`.

| key | type | meaning |
| --- | --- | --- |
| `path` | string | Location of `config.json`. |
| `config` | object | Saved configuration. |
| `config.version` | number | Config format version. |
| `config.components` | array of strings | Components agi manages. |
| `config.tiers` | object | Model and effort per runtime and rung (`fast`, `balanced`, `deep`). Each rung has `model` and `effort`. |
| `config.reviewTiers` | object | Rung used by each review agent, such as `review-risk`. |
| `config.minLines` | number | Line threshold for the read guard. |
| `config.catalog` | array | Saved catalog entries with `item`, `runtimes` and `settings`. Empty when nothing is installed. |

Example, with nothing installed. The `tiers` object is shortened to the claude runtime:

```json
{
  "path": "<HOME>/.config/agent-config/config.json",
  "config": {
    "version": 1,
    "components": [
      "agents",
      "skill",
      "instructions",
      "read-guard",
      "review-models"
    ],
    "tiers": {
      "claude": {
        "fast": {
          "model": "claude-haiku-5-5",
          "effort": "low"
        },
        "balanced": {
          "model": "claude-sonnet-5-5",
          "effort": "medium"
        },
        "deep": {
          "model": "claude-opus-5-5",
          "effort": "high"
        }
      }
    },
    "reviewTiers": {
      "review-risk": "balanced",
      "review-resilience": "balanced",
      "review-readability": "fast",
      "review-reliability": "balanced",
      "review-refuter": "balanced"
    },
    "minLines": 350,
    "catalog": []
  }
}
```

The plain form prints the config path on one line, then the same JSON.
