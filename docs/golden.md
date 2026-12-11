# Golden recorder

`tools/golden` records the parity goldens under `testdata/golden`, in the groups `base`, `seeded`, `cli` and `handoff`.

## Purpose

Goldens recorded from the pinned TypeScript agent-config 0.26.x CLI are the parity test for the Go rewrite (decisions: golden, ts-freeze). The Go CLI must reproduce every recorded command output, exit code, file tree and file content.

## Recording

    go run ./tools/golden record [--repo URL] [--ts-dir DIR] [--out DIR] [--group G] [--node PATH] [--jobs N]
    go run ./tools/golden list
    go run ./tools/golden pin-check [--repo URL]

- `--repo`: git URL of agent-config. Default `git@github.com:elvisgastelum/agent-config.git`.
- `--ts-dir`: an existing checkout instead of cloning. HEAD must equal the pinned tag commit and the tree must be clean.
- `--out`: the golden root. Each group writes to `<out>/<group>`. Default `<repo>/testdata/golden`.
- `--group`: `all` (default), `base`, `seeded`, `cli` or `handoff`. An unknown group is a usage error (exit 2). Only the selected groups are wiped and rebuilt; recording one group never touches another group's directory.
- `--node`: node binary. Default is a PATH lookup.
- `--jobs`: cases recorded in parallel. Default is the CPU count, capped at 8.
- `list` prints `<group>/<name>` for every base scenario and every flow, in recording order. `pin-check` compares `tools/golden/TS_REF` with the tags and version on agent-config.

`record` clones github.com/elvisgastelum/agent-config at the tag in `tools/golden/TS_REF` with `git clone --branch`, as install.sh:153 of the TypeScript repo does. A branch or commit hash is refused: TS_REF must look like `vX.Y.Z`. The cloned HEAD must equal the commit the tag peels to, `package.json` version must equal the tag without `v`, and `dist/cli.mjs` must exist.

Node is needed only on the recording machine. No Node code is committed.

Groups are recorded in the order base, seeded, cli, handoff. The TS checkout and the catalog coverage check happen once. Each group has its own `_blobs` store and its own safety check before the wipe, and logs `recorded N cases, M blobs into DIR`.

Each scenario or flow runs `node dist/cli.mjs` in a fresh temporary HOME and project, never against real config. The environment is exactly:

- `PATH=<sandbox>/bin`, a directory holding only a `node` symlink
- `HOME=<sandbox>/home`
- `NO_COLOR=1`
- `TZ=UTC`
- `LC_ALL=C`

The working directory is `<sandbox>/project`, stdin is closed, and each command has a 60 second timeout.

## Layout of testdata/golden/base

    <scenario>/scenario.json
    <scenario>/<step>/{cmd,stdout,stderr,exit_code}
    <scenario>/<step>/{tree.txt,config.json,manifest.json}
    _blobs/<sha256>

`scenario.json` holds name, item, scope, runtimes, settings and the sorted seed keys. Steps, in order:

| Step | Command | Records tree.txt, config.json, manifest.json |
| --- | --- | --- |
| 00-seed | none (only when the scenario seeds files) | yes |
| 01-apply | `install <item> [--project DIR] --runtime R... <settings> --yes` | yes |
| 02-reapply | same install plus `--json` | yes |
| 03-status | `status` | no |
| 04-status-json | `status --json` | no |
| 05-doctor | `doctor` | no |
| 06-doctor-json | `doctor --json` | no |
| 07-catalog-json | `catalog --json` | no |
| 08-uninstall | `uninstall <item> [--project DIR] --yes` | yes |
| 09-status-after | `status --json` | no |

Each step with a command has `cmd`, `stdout`, `stderr` and `exit_code` (the number plus a newline). `config.json` and `manifest.json` are the sandbox `.config/agent-config/config.json` and `.local/state/agent-config/manifest.json`, written when they exist.

`tree.txt` has one sorted line per entry under the sandbox home and project, with paths starting `HOME/` or `PROJECT/`:

- directory: `<path>/<TAB>dir`
- symlink: `<path><TAB>symlink<TAB><normalised target>`
- file: `<path><TAB><0644|0755><TAB><sha256>`

The sha256 names a file in `_blobs`, a content-addressed store of normalised file contents. Identical files across steps and scenarios share one blob, which keeps the matrix at about 4 MB and 433 blobs. The whole output directory is wiped and rebuilt on each record.

## The matrix

Scenarios cover every catalog item for each scope (user, and project where the item allows it), each runtime (claude, opencode, codex, pi) and key settings (custom models, components, URLs, figma flags). They also include seeded takeover and refusal scenarios, such as pre-existing Claude files that get backed up. Record fails before writing anything if `catalog --json` lists an item the matrix lacks, or the matrix lists one the catalog lacks. Re-apply (`02-reapply`) must report only `unchanged` or `skip` actions, otherwise record fails.

## Layout of the flow groups

The `seeded`, `cli` and `handoff` groups hold free-form flows instead of the fixed base steps. They are defined in `tools/golden/flows*.go` (`Flows()`), and each writes to `testdata/golden/<group>/<flow>/`:

    <flow>/scenario.json
    <flow>/<NN-slug>/{cmd,stdout,stderr,exit_code}
    <flow>/<NN-slug>/{tree.txt,config.json,manifest.json}
    <flow>/<NN-slug>/edits.json
    _blobs/<sha256>

`scenario.json` is `{"name", "group", "seed": [paths], "steps": [names]}`. `seed` has the same shape as in base: the sorted seed paths as strings, normalised after the `00-seed` step so a seeded backup stamp reads `<STAMP>`; kinds and symlink targets are in `00-seed/tree.txt`. `steps` lists `00-seed` first when the flow seeds anything.

A step with edits also has `edits.json`, a JSON array of `{"path", "content", "append"}` in the order applied, with the path and content normalised, so a replayer can re-apply them before the command; `golden.Replay` does so.

- Step names are `NN-slug` (two digits, then lowercase letters, digits and dashes), unique and in run order. The step files and the `tree.txt`, `config.json` and `manifest.json` rules are the base ones; the tree is recorded for every install, uninstall and edit step and not for read-only commands.
- A non-empty seed is written, then recorded as the `00-seed` step with a tree, exactly like base. Entries are applied in order with parents created as needed. Seed kinds: a file (0644, or 0755 when marked executable), a directory, or a symlink whose target is not checked, so dangling links are possible.
- Seed paths and edit paths start with `HOME/` or `PROJECT/`.
- A step may edit files before its command: overwrite a file, or append to one (the record fails when the file to append to does not exist). A step without a command records only the tree.
- The placeholders `{home}` and `{project}` in command arguments and symlink targets stand for the sandbox HOME and project directories; normalisation then prints `<HOME>` and `<PROJECT>`.
- An idempotent step is a re-apply: the command carries `--json` and the record fails unless every planned action is `unchanged` or `skip`.
- Exit codes are recorded as they come: a failing command is part of the golden, not a record error.

## The flow groups

### seeded

Installs on top of existing user state, plus combinations of items.

| Flow | Covers |
| --- | --- |
| `seeded-jsonc-claude-settings` | commented JSONC (line and block comments, trailing commas) in `~/.claude/settings.json` with a user hook, a user `CLAUDE.md` |
| `seeded-jsonc-project-claude-settings` | the same in the project's `.claude/settings.json` |
| `seeded-jsonc-opencode` | commented `opencode.jsonc` with an existing `mcp` entry and `$schema` |
| `seeded-symlinked-dotfiles` | `~/.claude` files and the skills directory symlinked into a dotfiles directory (relative, absolute and directory links) |
| `seeded-broken-links` | dangling file, directory and parent-directory links where the install writes |
| `seeded-user-edited` | files edited after install: reinstall, uninstall that keeps them (exit 3), then `--force` |
| `seeded-existing-backups` | foreign files backed up on install and restored on uninstall, an older backup directory, a second install and uninstall |
| `combo-t3-composed-user-claude` | composer re-rendering of shared files as items come and go, at user scope |
| `combo-t3-first-project-codex` | `t3-code-integration` installed before the other items, project scope on Codex |
| `combo-figma-on-off` | Figma defaults, all tracks off, one track back on, re-apply with the same flags |
| `combo-shared-files-user` | shared `CLAUDE.md`, `AGENTS.md` and `config.toml` with user content, claude and codex |
| `combo-shared-files-project` | shared project files across claude, opencode, codex and pi |

The combination flows live in `seeded` and carry the `combo-` prefix.

### cli

| Flow | Covers |
| --- | --- |
| `help` | `--help`, `-h`, `--version`, `-v`, `--version --json` and `<command> --help` for every command and alias |
| `content-empty` | `catalog`, `status`, `doctor` and `config`, plain and `--json`, with nothing installed |
| `content-installed` | the same after installing the ladder and Kaneo |
| `bad-flags` | one step per stateless failing invocation from `tests/cli.test.ts` plus a few more (no arguments without a terminal, missing `--yes`, an unknown flag, misplaced flags); exit codes are recorded and the last step's tree proves nothing was written |
| `uninstall-edited-exit-3` | uninstall keeps an edited ladder file and exits 3, then `--force` |
| `uninstall-runtime-exit-3` | a partial runtime uninstall that keeps an edited file and exits 3, then `--force` |

### handoff

Full TS 0.26 installs with no uninstall, so the whole installed tree is recorded: hook `.mjs` files, `statusline.sh`, agents, skills and commands. The last steps are `status --json` and `catalog --json`.

| Flow | Covers |
| --- | --- |
| `handoff-user-full` | every item at user scope on every runtime it supports, then a re-apply of the ladder |
| `handoff-project-full` | the ladder at user scope, then every project-capable item in the project on all four runtimes, then a re-apply of `commit` |

## Replay against the real agi

`TestReplayRealAgi` (`internal/golden/replay_agi_test.go`) builds `./cmd/agi` once with `go build`, stamping the version as `0.30.0-replay`, which the `<VERSION>` rule normalises. It then replays every scenario of the base, seeded, cli and handoff groups against that binary. Each replay runs in a temp sandbox: a temp HOME and project, a PATH limited to the sandbox bin directory, and no network. The real per-item difference files, every `testdata/differences/*.yaml`, apply to the comparison.

The test runs in `go test ./...` and as its own CI step on the self-hosted homelab runner (`runs-on: [self-hosted, Linux, X64, homelab-lxc]`, see [ci.md](ci.md)). It takes about a second.

Scenarios that cannot replay yet are listed in `replaySkips` in `internal/golden/replay_skips_test.go`, the one place for that list. Each entry has the form `"<group>/<scenario>": "<reason>"`, for example `CLI command not ported: install`. Skipped scenarios still replay, and they are reported with `t.Skip` and their reason. The list is enforced in both directions:

- A listed scenario that now replays with no unlisted difference fails as `stale skip`. Delete its entry.
- An unlisted scenario with an unlisted difference fails.
- A key that names no recorded scenario fails.

A listed scenario whose replay stops because an edit step appends to a file that a stub never wrote (`golden.ErrEditTargetMissing`) also counts as skipped; any other replay error, such as a binary that does not start or a seed that fails, fails even a listed scenario.

RIG-35 and RIG-36 shrink the list as commands land. When a ported scenario still differs from the TypeScript recording, list the difference in that item's `testdata/differences/<item>.yaml` instead of keeping the skip.

`TestReplayRecordedGroups` replays the same recordings through the playback fake, with the empty `testdata/differences/none`. It tests the replayer itself and does not involve a real binary.

## Normalisation

All text is rewritten into environment-independent form with these tokens:

| Token | Replaces |
| --- | --- |
| `<HOME>` | sandbox HOME directory |
| `<PROJECT>` | sandbox project directory |
| `<BIN>` | sandbox PATH directory |
| `<TMP>` | sandbox root directory |
| `<TS>` | TypeScript checkout directory |
| `<NODE>` | real node binary path |
| `<STAMP>` | backup directory stamp (YYYY-MM-DDTHH-MM-SS-mmmZ); the first group of stamps in a sandbox |
| `<STAMP-N>` | second and later groups of backup stamps in one sandbox, numbered in order (`<STAMP-2>`, `<STAMP-3>`, ...); backups taken by one command share one token |
| `<TIMESTAMP>` | ISO 8601 timestamp |
| `<VERSION>` | TypeScript package version in version fields and `at <version>` text |
| `<NODE_VERSION>` | `node --version` string |
| `<GIT_BASH_PATH>` | the Git Bash path the Windows doctor check found, in `found, <path>` (RIG-107) |
| `<SQLITE_RUNNER>` | the sqlite runner the Windows doctor check ran, in `` `<runner>` runs SELECT 1`` (RIG-107) |
| `<sha256>` | raw file digests replaced by digests of normalised content |

Path needles are tried longest first. Each path is matched in its given form and its symlink-resolved form (on macOS this covers the `/private` prefix of temp directories), and also without the leading slash, the form backups use when mirroring an absolute path. A backup path therefore reads `backups/<STAMP><HOME>/...`: the HOME needle that keeps its leading slash matches first, and the slashless form only applies where no slash precedes it, such as tree directory names.

Stamp numbering: within one sandbox the same stamp always maps to the same token. Before a step is normalised, every not-yet-seen stamp in its tree paths, symlink targets, file contents, stdout and stderr is registered under one shared token: the first group stays `<STAMP>`, the next group is `<STAMP-2>`, and so on. A step is one CLI command, and the TS CLI stamps each backed-up file with its own clock reading, so one command can land in one or several stamp directories depending on the millisecond; sharing a token keeps the recording deterministic. A stamp met without registration gets its own next number. A replayer must reproduce this numbering: call `Normalizer.LearnStamps` once per step on that step's stdout, stderr, tree paths, symlink targets and file contents before any `Text` call, and, when materialising seeds, map `<STAMP>` and `<STAMP-N>` back to distinct real stamps in ascending order. `golden.Replay` does this: it calls `LearnStamps` once per step, maps each token back through the stamps it has learned, gives seed tokens that nothing has learned yet synthetic ascending stamps (`2000-01-01T00-00-00-001Z` for `<STAMP>`, `...-002Z` for `<STAMP-2>`, ...), and applies a step's `edits.json` before its command. Because stamp directories of one step then look identical, `tree.txt` lines are deduplicated after sorting.

Sha rule: when a file's raw digest differs from the digest of its path-normalised content, the raw digest is rewritten to the normalised one wherever it appears, so manifests stay stable.

Backup-host-ancestor rule: directories inside `backups/<stamp>/` that mirror the host temp directories above the sandbox root (for example `tmp`) are omitted from `tree.txt`, because they differ per machine. See `hostBackupAncestor` in `tools/golden/record.go`. Their descendants are still recorded.

## Determinism

Recording twice on the same TS_REF leaves `git diff` empty. Check with:

    go run ./tools/golden record && git status --porcelain testdata/golden

No output means the recording is stable.

## Freeze rule

The TS CLI is frozen at 0.26.x. Each 0.26.x fix release pushes its `v0.26.x` tag to elvisgastelum/agent-config, adds its golden case, and moves `tools/golden/TS_REF` to that tag in the same PR (then re-record). The pin check (run locally, no CI workflow runs it: `tools/golden/pincheck.go`) fails when agent-config has a newer `v0.26.x` tag than TS_REF, or when the `package.json` version on agent-config main has no matching tag.
