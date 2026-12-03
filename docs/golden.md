# Golden recorder

`tools/golden` records the parity goldens under `testdata/golden/base`.

## Purpose

Goldens recorded from the pinned TypeScript agent-config 0.26.x CLI are the parity test for the Go rewrite (decisions: golden, ts-freeze). The Go CLI must reproduce every recorded command output, exit code, file tree and file content.

## Recording

    go run ./tools/golden record [--repo URL] [--ts-dir DIR] [--out DIR] [--node PATH] [--jobs N]
    go run ./tools/golden list
    go run ./tools/golden pin-check [--repo URL]

- `--repo`: git URL of agent-config. Default `git@github.com:elvisgastelum/agent-config.git`.
- `--ts-dir`: an existing checkout instead of cloning. HEAD must equal the pinned tag commit and the tree must be clean.
- `--out`: output directory. Default `<repo>/testdata/golden/base`.
- `--node`: node binary. Default is a PATH lookup.
- `--jobs`: scenarios recorded in parallel. Default is the CPU count, capped at 8.
- `list` prints the scenario names. `pin-check` compares `tools/golden/TS_REF` with the tags and version on agent-config.

`record` clones github.com/elvisgastelum/agent-config at the tag in `tools/golden/TS_REF` with `git clone --branch`, as install.sh:153 of the TypeScript repo does. A branch or commit hash is refused: TS_REF must look like `vX.Y.Z`. The cloned HEAD must equal the commit the tag peels to, `package.json` version must equal the tag without `v`, and `dist/cli.mjs` must exist.

Node is needed only on the recording machine. No Node code is committed.

Each scenario runs `node dist/cli.mjs` in a fresh temporary HOME and project, never against real config. The environment is exactly:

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
| `<STAMP>` | backup directory stamp (YYYY-MM-DDTHH-MM-SS-mmmZ) |
| `<TIMESTAMP>` | ISO 8601 timestamp |
| `<VERSION>` | TypeScript package version in version fields and `at <version>` text |
| `<NODE_VERSION>` | `node --version` string |
| `<sha256>` | raw file digests replaced by digests of normalised content |

Path needles are tried longest first. Each path is matched in its given form and its symlink-resolved form (on macOS this covers the `/private` prefix of temp directories), and also without the leading slash, the form backups use when mirroring an absolute path. A backup path therefore reads `backups/<STAMP><HOME>/...`: the HOME needle that keeps its leading slash matches first, and the slashless form only applies where no slash precedes it, such as tree directory names.

Sha rule: when a file's raw digest differs from the digest of its path-normalised content, the raw digest is rewritten to the normalised one wherever it appears, so manifests stay stable.

Backup-host-ancestor rule: directories inside `backups/<stamp>/` that mirror the host temp directories above the sandbox root (for example `tmp`) are omitted from `tree.txt`, because they differ per machine. See `hostBackupAncestor` in `tools/golden/record.go`. Their descendants are still recorded.

## Determinism

Recording twice on the same TS_REF leaves `git diff` empty. Check with:

    go run ./tools/golden record && git status --porcelain testdata/golden/base

No output means the recording is stable.

## Freeze rule

The TS CLI is frozen at 0.26.x. Each 0.26.x fix release pushes its `v0.26.x` tag to elvisgastelum/agent-config, adds its golden case, and moves `tools/golden/TS_REF` to that tag in the same PR (then re-record). The scheduled CI job `.github/workflows/golden-pin.yml` fails when agent-config has a newer `v0.26.x` tag than TS_REF, or when the `package.json` version on agent-config main has no matching tag.
